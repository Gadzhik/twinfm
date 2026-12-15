package geo

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// GeoNamesBase is where GeoNames keeps its dump files.
const GeoNamesBase = "https://download.geonames.org/export/dump"

const userAgent = "TwinFM file manager (+https://github.com/Gadzhik/twinfm)"

// Countries are the ISO codes and English names of the countries.
func Countries() [][2]string {
	once.Do(load)
	var out [][2]string
	for k, v := range countries {
		out = append(out, [2]string{k, v})
	}
	sortPairs(out)
	return out
}

func sortPairs(ps [][2]string) {
	for i := 1; i < len(ps); i++ {
		for j := i; j > 0 && ps[j][1] < ps[j-1][1]; j-- {
			ps[j], ps[j-1] = ps[j-1], ps[j]
		}
	}
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// InstallDetail downloads GeoNames' dump of a country (its ISO code,
// "RU") or of the world ("all": allCountries.zip, 423 MB) from base (""
// GeoNames' own) into the detail folder and makes its detailed list;
// the zip is removed after. progress, when not nil, hears the bytes
// downloaded and the total (-1 unknown), then -1, -1 while the list is
// made. It gives the number of places.
func InstallDetail(ctx context.Context, base, name string, progress func(done, total int64)) (int, error) {
	dir := DetailDir()
	if dir == "" {
		return 0, fmt.Errorf("no folder for the lists")
	}
	if base == "" {
		base = GeoNamesBase
	}
	name = strings.TrimSpace(name)
	file := strings.ToUpper(name)
	if name == "all" {
		file = "allCountries"
	} else if _, ok := countryName(file); !ok {
		return 0, fmt.Errorf("%q is not a country code", name)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	admin1, err := get(ctx, base+"/admin1CodesASCII.txt", nil)
	if err != nil {
		return 0, err
	}
	zipPath := filepath.Join(dir, file+".zip.part")
	defer os.Remove(zipPath)
	if err := download(ctx, base+"/"+file+".zip", zipPath, progress); err != nil {
		return 0, err
	}
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, fmt.Errorf("the download is not a zip: %w", err)
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name != file+".txt" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return 0, err
		}
		defer r.Close()
		if progress != nil {
			progress(-1, -1)
		}
		out := name
		if out != "all" {
			out = file
		}
		return BuildDetail(ctxReader{ctx, r}, bytes.NewReader(admin1), DetailPath(out))
	}
	return 0, fmt.Errorf("no %s.txt in the download", file)
}

func countryName(code string) (string, bool) {
	once.Do(load)
	n, ok := countries[code]
	return n, ok
}

func get(ctx context.Context, u string, progress func(done, total int64)) ([]byte, error) {
	var buf bytes.Buffer
	if err := fetch(ctx, u, &buf, progress); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func download(ctx context.Context, u, path string, progress func(done, total int64)) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := fetch(ctx, u, f, progress); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

type counter struct {
	w           io.Writer
	done, total int64
	progress    func(done, total int64)
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.done += int64(n)
	if c.progress != nil {
		c.progress(c.done, c.total)
	}
	return n, err
}

func fetch(ctx context.Context, u string, w io.Writer, progress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: %s", u, resp.Status)
	}
	_, err = io.Copy(&counter{w: w, total: resp.ContentLength, progress: progress}, resp.Body)
	return err
}
