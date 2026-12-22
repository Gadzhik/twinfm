// Package ocr reads the text in pictures and scanned PDF pages with
// tesseract, when it is installed. Pictures are turned the right way up
// by their EXIF orientation first (tesseract does not look at it); TIFF
// scans, which may hold many pages, are given to tesseract as they are; a
// PDF page that has its text already is taken from the PDF, and only the
// pages without text are read from their picture.
package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"twinfm/internal/media"
	"twinfm/internal/pics"
	"twinfm/internal/platform"
)

// ErrNoTesseract: tesseract is not installed.
var ErrNoTesseract = errors.New("tesseract is not installed")

// Find gives the tesseract program: on the PATH, or on Windows where its
// usual installer puts it.
func Find() string {
	if p, err := exec.LookPath("tesseract"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if d := os.Getenv(env); d != "" {
				for _, sub := range []string{`Tesseract-OCR`, `Programs\Tesseract-OCR`} {
					p := filepath.Join(d, sub, "tesseract.exe")
					if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
						return p
					}
				}
			}
		}
	}
	return ""
}

// UserData is a folder of the user's own for tesseract's languages
// (*.traineddata), for one who cannot write into the program's folder
// (Windows' Program Files needs an administrator). When it holds any, it
// is used instead of the program's own: eng and osd go there too.
var UserData = func() string {
	if d, err := os.UserCacheDir(); err == nil && runtime.GOOS == "windows" {
		return filepath.Join(d, "twinfm", "tessdata") // %LOCALAPPDATA%
	}
	if d, err := os.UserHomeDir(); err == nil {
		return filepath.Join(d, ".local", "share", "twinfm", "tessdata")
	}
	return ""
}

// userData gives UserData when it holds languages.
func userData() string {
	d := UserData()
	if d == "" {
		return ""
	}
	if m, _ := filepath.Glob(filepath.Join(d, "*.traineddata")); len(m) > 0 {
		return d
	}
	return ""
}

func command(ctx context.Context, bin string, args ...string) *exec.Cmd {
	if d := userData(); d != "" {
		args = append([]string{"--tessdata-dir", d}, args...)
	}
	c := exec.CommandContext(ctx, bin, args...)
	platform.HideWindow(c)
	return c
}

// Langs lists the languages installed for tesseract ("osd", which finds
// the orientation of a page, is left out).
func Langs(ctx context.Context, bin string) ([]string, error) {
	out, err := command(ctx, bin, "--list-langs").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%s --list-langs: %w", filepath.Base(bin), err)
	}
	return parseLangs(platform.DecodeOutput(out)), nil
}

func parseLangs(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l == "osd" || strings.Contains(l, " ") || strings.HasSuffix(l, ":") {
			continue // the heading: List of available languages in "…" (n):
		}
		out = append(out, l)
	}
	return out
}

// Pick keeps of the languages asked ("eng+rus") those installed, in the
// order asked; with none of them installed, all installed ones. missing
// lists the ones asked for that are not installed.
func Pick(want string, installed []string) (langs string, missing []string) {
	has := map[string]bool{}
	for _, l := range installed {
		has[l] = true
	}
	var keep []string
	for _, l := range strings.FieldsFunc(want, func(r rune) bool { return r == '+' || r == ',' || r == ' ' }) {
		if has[l] {
			keep = append(keep, l)
		} else {
			missing = append(missing, l)
		}
	}
	if len(keep) == 0 {
		keep = installed
	}
	return strings.Join(keep, "+"), missing
}

// Kind tells how a part of the text was found.
type Kind int

const (
	Read    Kind = iota // read from the picture by tesseract
	FromPDF             // the PDF page has its text: taken as it is
	Nothing             // nothing found
	Cut                 // the PDF has more pages than MaxPages: Page is how many
)

// Part is the text of a picture or of one page.
type Part struct {
	Page int // 1-based for PDF pages; 0 for a picture
	Kind Kind
	Text string
}

// File reads the text of a picture, a TIFF or a PDF. progress, when set,
// hears each PDF page as it is done.
func File(ctx context.Context, bin, langs, path string, progress func(page, pages int)) ([]Part, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".pdf":
		return pdf(ctx, bin, langs, path, progress)
	case ".tif", ".tiff":
		t, err := run(ctx, bin, langs, path)
		return []Part{part(0, t, err)}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	res, err := pics.Convert(bytes.NewReader(data), pics.Options{Format: "png", AutoOrient: true})
	if err != nil {
		return nil, err
	}
	t, err := runPNG(ctx, bin, langs, res.Data)
	return []Part{part(0, t, err)}, err
}

func part(page int, text string, err error) Part {
	k := Read
	if err == nil && strings.TrimSpace(text) == "" {
		k = Nothing
	}
	return Part{Page: page, Kind: k, Text: text}
}

// MaxPages is the most PDF pages read.
const MaxPages = 300

// a PDF page with fewer letters than this is taken for a scan
const pageTextMin = 20

func pdf(ctx context.Context, bin, langs, path string, progress func(page, pages int)) ([]Part, error) {
	doc, err := media.OpenPDF(path)
	if err != nil {
		return nil, err
	}
	defer doc.Close()
	total := doc.Pages()
	n := min(total, MaxPages)
	var out []Part
	for i := range n {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if t, err := doc.Text(i); err == nil && letters(t) >= pageTextMin {
			out = append(out, Part{Page: i + 1, Kind: FromPDF, Text: t})
		} else {
			w, _ := doc.PageSize(i)
			img, err := doc.Render(i, int(w/72*300)) // 300 dpi, as tesseract likes
			if err != nil {
				return out, err
			}
			t, err := runImage(ctx, bin, langs, img)
			if err != nil {
				return out, err
			}
			out = append(out, part(i+1, t, nil))
		}
		if progress != nil {
			progress(i+1, n)
		}
	}
	if total > n {
		out = append(out, Part{Page: total, Kind: Cut})
	}
	return out, nil
}

func letters(s string) int {
	n := 0
	for _, r := range s {
		if r > ' ' {
			n++
		}
	}
	return n
}

func runImage(ctx context.Context, bin, langs string, img image.Image) (string, error) {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return "", err
	}
	return runPNG(ctx, bin, langs, b.Bytes())
}

// runPNG gives tesseract a picture through a file of our own, readable
// only by us
func runPNG(ctx context.Context, bin, langs string, data []byte) (string, error) {
	f, err := os.CreateTemp("", "twinfm-ocr-*.png")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	return run(ctx, bin, langs, f.Name())
}

func run(ctx context.Context, bin, langs, path string) (string, error) {
	args := []string{path, "stdout"}
	if langs != "" {
		args = append(args, "-l", langs)
	}
	var out, errb bytes.Buffer
	c := command(ctx, bin, args...)
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return Clean(out.String()), nil
}

var manyBlank = regexp.MustCompile(`\n{3,}`)

// Clean drops the spaces at the ends of lines, the form feed tesseract
// ends a page with and more than one empty line in a row.
func Clean(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\f", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.TrimSpace(manyBlank.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// Supported tells whether File reads a file by its name.
func Supported(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf", ".tif", ".tiff":
		return true
	}
	return pics.IsPicture(name)
}
