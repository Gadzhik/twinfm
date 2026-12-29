// Package pdftools joins, splits, takes pages from, rotates, makes smaller
// and locks or unlocks PDF files, in Go (pdfcpu): nothing to install.
// Each result is a new file next to the first one; an original is never
// written over.
package pdftools

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func init() {
	// pdfcpu would otherwise write its settings to the user's config folder
	model.ConfigPath = "disable"
}

func conf() *model.Configuration {
	c := model.NewDefaultConfiguration()
	c.ValidationMode = model.ValidationRelaxed // PDFs from the wild
	return c
}

// ErrPassword: the PDF is locked and the password is missing or wrong.
var ErrPassword = errors.New("the PDF is locked: the password is missing or wrong")

func wrap(err error) error {
	if err == nil {
		return nil
	}
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "password") || strings.Contains(s, "encrypt") && strings.Contains(s, "authent") {
		return ErrPassword
	}
	return err
}

// Free gives a path like want that does not exist yet: "a (2).pdf".
func Free(want string) string {
	if _, err := os.Lstat(want); errors.Is(err, os.ErrNotExist) {
		return want
	}
	ext := filepath.Ext(want)
	base := strings.TrimSuffix(want, ext)
	for i := 2; ; i++ {
		p := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
	}
}

// write runs f into a temporary file in out's folder and gives it the
// free name for out only when it worked: no half-written PDF is left.
func write(out string, f func(tmp string) error) (string, error) {
	dir := filepath.Dir(out)
	// a name only: pdfcpu adds to a file that is there (pictures to PDF)
	rnd := make([]byte, 8)
	if _, err := rand.Read(rnd); err != nil {
		return "", err
	}
	tmp := filepath.Join(dir, ".twinfm-pdf-"+hex.EncodeToString(rnd)+".pdf")
	if err := f(tmp); err != nil {
		os.Remove(tmp)
		return "", wrap(err)
	}
	final := Free(out)
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return final, nil
}

func stem(p string) string { return strings.TrimSuffix(p, filepath.Ext(p)) }

// Pages counts a PDF's pages.
func Pages(ctx context.Context, file string) (int, error) {
	n, err := api.PageCountFile(ctx, file)
	return n, wrap(err)
}

// Selection checks a page list as people write it: "1-3,5,8-", "even",
// "!2" (not page 2); "" is every page.
func Selection(s string) ([]string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	return api.ParsePageSelection(strings.ReplaceAll(s, " ", ""))
}

// Join puts the files one after another into "<first> and N more.pdf".
func Join(ctx context.Context, files []string, out string) (string, error) {
	if len(files) < 2 {
		return "", errors.New("join needs two PDFs or more")
	}
	return write(out, func(tmp string) error {
		return api.MergeCreateFile(ctx, files, tmp, false, conf())
	})
}

// Split writes each page as a PDF of its own into a new folder next to
// file, "<name> pages"; it gives the folder.
func Split(ctx context.Context, file string) (string, error) {
	dir := Free(stem(file) + " pages")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", err
	}
	if err := api.SplitFile(ctx, file, dir, 1, conf()); err != nil {
		os.RemoveAll(dir)
		return "", wrap(err)
	}
	return dir, nil
}

// Keep writes the chosen pages, in the order written ("3,1,2" too).
func Keep(ctx context.Context, file, pages, out string) (string, error) {
	sel, err := Selection(pages)
	if err != nil || len(sel) == 0 {
		return "", fmt.Errorf("which pages? %w", errOr(err))
	}
	return write(out, func(tmp string) error { return api.CollectFile(ctx, file, tmp, sel, conf()) })
}

// Remove writes the PDF without the chosen pages.
func Remove(ctx context.Context, file, pages, out string) (string, error) {
	sel, err := Selection(pages)
	if err != nil || len(sel) == 0 {
		return "", fmt.Errorf("which pages? %w", errOr(err))
	}
	return write(out, func(tmp string) error { return api.RemovePagesFile(ctx, file, tmp, sel, conf()) })
}

// Rotate turns the chosen pages (all with "") by 90, 180 or 270 degrees
// clockwise.
func Rotate(ctx context.Context, file string, deg int, pages, out string) (string, error) {
	if deg%90 != 0 || deg == 0 {
		return "", errors.New("turn by 90, 180 or 270 degrees")
	}
	sel, err := Selection(pages)
	if err != nil {
		return "", err
	}
	return write(out, func(tmp string) error { return api.RotateFile(ctx, file, tmp, deg, sel, conf()) })
}

// Smaller writes the PDF with repeated pictures, fonts and objects kept
// once; it gives the new file and both sizes. Pictures are not
// recompressed: nothing gets blurred.
func Smaller(ctx context.Context, file, out string) (string, int64, int64, error) {
	o, err := write(out, func(tmp string) error { return api.OptimizeFile(ctx, file, tmp, conf(), nil) })
	if err != nil {
		return "", 0, 0, err
	}
	a, _ := os.Stat(file)
	b, _ := os.Stat(o)
	return o, a.Size(), b.Size(), nil
}

// Lock writes the PDF encrypted with AES-256: it opens only with the
// password.
func Lock(ctx context.Context, file, password, out string) (string, error) {
	if password == "" {
		return "", errors.New("no password")
	}
	return write(out, func(tmp string) error {
		return api.EncryptFile(ctx, file, tmp, model.NewAESConfiguration(password, password, 256))
	})
}

// Unlock writes the PDF without its password.
func Unlock(ctx context.Context, file, password, out string) (string, error) {
	return write(out, func(tmp string) error {
		c := conf()
		c.UserPW, c.OwnerPW = password, password
		return api.DecryptFile(ctx, file, tmp, c)
	})
}

// FromPictures makes one PDF of pictures (JPEG, PNG, TIFF, WebP), a page
// each, the page the picture's size.
func FromPictures(ctx context.Context, pics []string, out string) (string, error) {
	return write(out, func(tmp string) error {
		return api.ImportImagesFile(ctx, pics, tmp, pdfcpu.DefaultImportConfig(), conf())
	})
}

func errOr(err error) error {
	if err != nil {
		return err
	}
	return errors.New("none given")
}

// Stamp puts a picture (PNG bytes) on every page, as pdfcpu's description
// desc places it ("pos:c, rot:30, scale:0.8 rel, opacity:0.3").
func Stamp(ctx context.Context, file string, png []byte, desc, out string) (string, error) {
	return write(out, func(tmp string) error {
		return api.AddImageWatermarksForReaderFile(ctx, file, tmp, nil, true, bytes.NewReader(png), desc, conf())
	})
}
