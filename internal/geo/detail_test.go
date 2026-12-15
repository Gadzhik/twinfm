package geo

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dumpLine is a line of a GeoNames dump: the 19 tab-separated fields.
func dumpLine(name, class, code, cc, admin1 string, lat, lon string, people string) string {
	f := make([]string, 19)
	f[0], f[1], f[2] = "1", name, name
	f[4], f[5], f[6], f[7], f[8], f[10], f[14], f[17] = lat, lon, class, code, cc, admin1, people, "Europe/Moscow"
	return strings.Join(f, "\t")
}

func TestDetail(t *testing.T) {
	dir := t.TempDir()
	SetDetailDir(dir)
	defer SetDetailDir("")
	// made-up places by Sochi's position (in the list at 43.5970, 39.7248)
	dump := strings.Join([]string{
		dumpLine("Testovka", "P", "PPL", "RU", "38", "43.6200", "39.7600", "40"),
		dumpLine("Old Testovka", "P", "PPLH", "RU", "38", "43.6201", "39.7601", "0"), // gone
		dumpLine("Test Peak", "T", "MT", "RU", "38", "43.6202", "39.7602", "0"),      // not a place
		dumpLine("Far Hamlet", "P", "PPL", "RU", "38", "44.9000", "41.5000", "0"),
		dumpLine("Dateline", "P", "PPL", "FJ", "", "-16.5000", "179.9900", "10"),
	}, "\n")
	admin1 := "RU.38\tKrasnodar Krai\tKrasnodar Krai\t542415\n"
	n, err := BuildDetail(strings.NewReader(dump), strings.NewReader(admin1), DetailPath("RU"))
	if err != nil || n != 3 {
		t.Fatalf("%d places, %v", n, err)
	}
	if ds := Details(); len(ds) != 1 || ds[0].Name != "RU" || ds[0].Size == 0 {
		t.Fatalf("%+v", ds)
	}
	// 1 km from Testovka, 3.6 km from Sochi's point: the hamlet is named
	nr, _ := Nearest(43.6110, 39.7600)
	if nr.Town.Name != "Testovka" || nr.Town.Region != "Krasnodar Krai" || nr.Town.Country != "Russia" || nr.Town.Code != "RU" || nr.Town.Zone != "Europe/Moscow" || nr.Km > 1.1 {
		t.Errorf("%+v", nr)
	}
	// on Sochi's own point the built-in town stays
	if nr, _ = Nearest(43.5970, 39.7248); nr.Town.Name != "Sochi" {
		t.Errorf("%+v", nr.Town)
	}
	// across the date line: a cell on the other side
	if p, km, ok := nearestDetail(-16.5, -179.99); !ok || p.Name != "Dateline" || km > 3 {
		t.Errorf("%v %v %v", p, km, ok)
	}
	// a damaged file is left out, the others still work
	os.WriteFile(filepath.Join(dir, "XX"+detailExt), []byte("not a list"), 0o600)
	if nr, _ = Nearest(43.6110, 39.7600); nr.Town.Name != "Testovka" {
		t.Errorf("with a damaged file: %+v", nr.Town)
	}
	// removed: gone from the answers
	os.Remove(DetailPath("RU"))
	if nr, _ = Nearest(43.6110, 39.7600); nr.Town.Name == "Testovka" {
		t.Error("a removed list is still used")
	}
	if _, err := BuildDetail(strings.NewReader("nothing"), nil, DetailPath("YY")); err == nil {
		t.Error("an empty list was written")
	}
}

// A made-up GeoNames: a country's zip and admin1, served here.
func TestInstallDetail(t *testing.T) {
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	w, _ := zw.Create("RU.txt")
	io.WriteString(w, dumpLine("Testovka", "P", "PPL", "RU", "38", "43.6200", "39.7600", "40")+"\n")
	w, _ = zw.Create("readme.txt")
	io.WriteString(w, "readme")
	zw.Close()
	asked := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		asked[r.URL.Path] = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/admin1CodesASCII.txt":
			io.WriteString(rw, "RU.38\tKrasnodar Krai\tKrasnodar Krai\t542415\n")
		case "/RU.zip":
			rw.Write(zb.Bytes())
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	SetDetailDir(dir)
	defer SetDetailDir("")
	var last int64
	made := false
	n, err := InstallDetail(context.Background(), srv.URL, "ru", func(done, total int64) {
		if done < 0 {
			made = true
		} else {
			last = done
		}
	})
	if err != nil || n != 1 || last != int64(zb.Len()) || !made {
		t.Fatalf("%d %v, %d of %d bytes, made %v", n, err, last, zb.Len(), made)
	}
	if !strings.Contains(asked["/RU.zip"], "TwinFM") {
		t.Errorf("asked %v", asked)
	}
	if nr, _ := Nearest(43.6110, 39.7600); nr.Town.Name != "Testovka" {
		t.Errorf("%+v", nr.Town)
	}
	es, _ := os.ReadDir(dir)
	if len(es) != 1 || es[0].Name() != "RU"+detailExt {
		t.Errorf("left in the folder: %v", es)
	}
	if _, err := InstallDetail(context.Background(), srv.URL, "ZZ", nil); err == nil {
		t.Error("ZZ is no country")
	}
	if _, err := InstallDetail(context.Background(), srv.URL, "all", nil); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("all: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := InstallDetail(ctx, srv.URL, "RU", nil); err == nil {
		t.Error("cancelled, yet made")
	}
}
