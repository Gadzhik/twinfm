// Package docconv turns documents into PDF: office files through
// LibreOffice run without a window (with a profile of its own, so a
// LibreOffice the user has open is not disturbed), Markdown through the
// same page the guide is printed from. Results go next to the file, never
// over one.
package docconv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"twinfm/internal/guide"
	"twinfm/internal/platform"
)

// Tr translates the error texts; the UI sets it.
var Tr = func(s string) string { return s }

// Office lists what LibreOffice makes a PDF of.
var Office = map[string]bool{
	".doc": true, ".docx": true, ".odt": true, ".rtf": true, ".fodt": true, ".wpd": true,
	".xls": true, ".xlsx": true, ".ods": true, ".csv": true, ".fods": true,
	".ppt": true, ".pptx": true, ".odp": true, ".fodp": true,
	".odg": true, ".vsd": true, ".vsdx": true,
	".html": true, ".htm": true,
}

// Markdown says whether a name is Markdown.
func Markdown(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

// CanPDF says whether a file can be made into a PDF here.
func CanPDF(name string) bool { return Office[strings.ToLower(filepath.Ext(name))] || Markdown(name) }

// FindOffice finds LibreOffice's soffice: on PATH, else where it installs
// on Windows and macOS. "" when there is none.
func FindOffice() string {
	for _, n := range []string{"soffice", "libreoffice"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	var cands []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if d := os.Getenv(env); d != "" {
				cands = append(cands, filepath.Join(d, `LibreOffice\program\soffice.exe`))
			}
		}
	case "darwin":
		cands = []string{"/Applications/LibreOffice.app/Contents/MacOS/soffice"}
	}
	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// Free is want, or "name (2).ext"… when want is taken.
func Free(want string) string {
	if _, err := os.Lstat(want); errors.Is(err, os.ErrNotExist) {
		return want
	}
	ext := filepath.Ext(want)
	b := strings.TrimSuffix(want, ext)
	for i := 2; ; i++ {
		p := fmt.Sprintf("%s (%d)%s", b, i, ext)
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
	}
}

func outName(in, ext string) string {
	return Free(strings.TrimSuffix(in, filepath.Ext(in)) + ext)
}

// ToPDF makes a PDF next to in and says its path.
func ToPDF(ctx context.Context, in string) (string, error) {
	if Markdown(in) {
		return markdownPDF(ctx, in)
	}
	if !Office[strings.ToLower(filepath.Ext(in))] {
		return "", fmt.Errorf(Tr("%s is not a document TwinFM can make a PDF of"), filepath.Base(in))
	}
	return officePDF(ctx, in, outName(in, ".pdf"))
}

var errNoOffice = errors.New("LibreOffice is not installed: install it (pacman -S libreoffice-fresh, apt install libreoffice, winget install TheDocumentFoundation.LibreOffice) and try again")

// officePDF makes a PDF of in with LibreOffice and puts it at dst.
func officePDF(ctx context.Context, in, dst string) (string, error) {
	soffice := FindOffice()
	if soffice == "" {
		return "", errors.New(Tr(errNoOffice.Error()))
	}
	work, err := os.MkdirTemp("", "twinfm-pdf-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	profile := filepath.Join(work, "profile")
	outDir := filepath.Join(work, "out")
	// the first run of a new profile takes LibreOffice some seconds
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, soffice, "-env:UserInstallation="+fileURL(profile),
		"--headless", "--norestore", "--nolockcheck", "--convert-to", "pdf", "--outdir", outDir, in)
	platform.HideWindow(c)
	out, err := c.CombinedOutput()
	made := filepath.Join(outDir, strings.TrimSuffix(filepath.Base(in), filepath.Ext(in))+".pdf")
	if st, serr := os.Stat(made); serr != nil || st.Size() == 0 {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		msg := strings.TrimSpace(string(out))
		if err != nil && msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf(Tr("LibreOffice made no PDF of %s: %s"), filepath.Base(in), msg)
	}
	if err := moveIn(made, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// MarkdownHTML writes a page of in next to it (its pictures, relative
// to it, keep working); HTML written in the Markdown is left out.
func MarkdownHTML(in string) (string, error) {
	page, err := page(in)
	if err != nil {
		return "", err
	}
	dst := outName(in, ".html")
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(page); err != nil {
		f.Close()
		os.Remove(dst)
		return "", err
	}
	return dst, f.Close()
}

func page(in string) (string, error) {
	b, err := os.ReadFile(in)
	if err != nil {
		return "", err
	}
	title := strings.TrimSuffix(filepath.Base(in), filepath.Ext(in))
	for _, l := range strings.Split(string(b), "\n") {
		if t, ok := strings.CutPrefix(strings.TrimSpace(l), "# "); ok {
			title = strings.TrimSpace(t)
			break
		}
	}
	return guide.SafeHTML(title, string(b), "")
}

// markdownPDF prints the page with the browser; with none, or one the
// system keeps from its sandbox (Ubuntu 23.10+), with LibreOffice.
func markdownPDF(ctx context.Context, in string) (string, error) {
	pg, err := page(in)
	if err != nil {
		return "", err
	}
	browser := guide.FindBrowser()
	if browser == "" {
		return markdownOffice(ctx, in, pg, errors.New(Tr("Making a PDF of Markdown needs Edge, Chrome or Chromium, or LibreOffice: none was found")))
	}
	work, err := os.MkdirTemp("", "twinfm-md-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	tmp := filepath.Join(work, "out.pdf")
	if err := guide.PrintPage(ctx, browser, filepath.Dir(in), pg, "", len(pg), tmp); err != nil {
		if strings.Contains(err.Error(), "No usable sandbox") {
			// Ubuntu 23.10+ keeps a browser not from a snap from making its sandbox
			return markdownOffice(ctx, in, pg, fmt.Errorf(Tr("%s cannot run here with its sandbox (the system does not allow it), and LibreOffice is not installed to make the PDF instead"), filepath.Base(browser)))
		}
		return "", err
	}
	dst := outName(in, ".pdf")
	if err := moveIn(tmp, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// markdownOffice makes the PDF of a Markdown page with LibreOffice: the
// page is written next to the .md for a moment (its pictures are relative
// to it) and taken away after. noOffice is the error when there is none.
func markdownOffice(ctx context.Context, in, pg string, noOffice error) (string, error) {
	if FindOffice() == "" {
		return "", noOffice
	}
	tmp := filepath.Join(filepath.Dir(in), fmt.Sprintf(".twinfm-md-%d.html", time.Now().UnixNano()))
	if err := os.WriteFile(tmp, []byte(pg), 0o644); err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	return officePDF(ctx, tmp, outName(in, ".pdf"))
}

// moveIn puts a finished file at dst, which must not be there (a file
// made meanwhile is not written over).
func moveIn(from, dst string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}

func fileURL(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/… on Windows
	}
	return "file://" + strings.ReplaceAll(p, " ", "%20")
}
