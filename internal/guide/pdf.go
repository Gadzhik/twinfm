package guide

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"

	"twinfm/internal/platform"
)

// FindBrowser looks for a Chromium-based browser to print PDF with: Edge
// on Windows, Chromium or Chrome elsewhere. "" when there is none.
func FindBrowser() string {
	var cands []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
			if d := os.Getenv(env); d != "" {
				cands = append(cands,
					filepath.Join(d, `Microsoft\Edge\Application\msedge.exe`),
					filepath.Join(d, `Google\Chrome\Application\chrome.exe`),
					filepath.Join(d, `Chromium\Application\chrome.exe`))
			}
		}
	case "darwin":
		cands = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium"}
	default:
		for _, n := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "microsoft-edge", "microsoft-edge-stable", "brave-browser"} {
			if p, err := exec.LookPath(n); err == nil {
				cands = append(cands, p)
			}
		}
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// HTML renders a guide's Markdown as a page ready to print.
func HTML(title, md, lang string) (string, error) {
	return render(title, md, lang, true)
}

// SafeHTML renders anyone's Markdown as a page: HTML written in it is left
// out, so a file from elsewhere cannot run a script when it is opened or
// printed.
func SafeHTML(title, md, lang string) (string, error) {
	return render(title, md, lang, false)
}

func render(title, md, lang string, unsafe bool) (string, error) {
	opts := []goldmark.Option{
		goldmark.WithExtensions(extension.GFM, extension.Footnote, extension.DefinitionList),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	}
	if unsafe {
		opts = append(opts, goldmark.WithRendererOptions(gmhtml.WithUnsafe())) // the guide's own anchors (<a id>) and the sources' HTML
	}
	var body bytes.Buffer
	if err := goldmark.New(opts...).Convert([]byte(md), &body); err != nil {
		return "", err
	}
	return `<!DOCTYPE html>
<html lang="` + lang + `"><head><meta charset="utf-8"><title>` + html.EscapeString(title) + `</title>
<style>
@page { size: A4; margin: 18mm 16mm 20mm 16mm; }
body { font-family: "Segoe UI", "Noto Sans", "DejaVu Sans", Arial, sans-serif; font-size: 10.5pt; line-height: 1.5; color: #111; }
h1 { font-size: 22pt; margin: 0 0 12pt; }
h2 { font-size: 15pt; margin: 22pt 0 8pt; border-bottom: 1px solid #ccc; padding-bottom: 3pt; }
a[id^="ch-"] + h2 { page-break-before: always; }
h3 { font-size: 12.5pt; margin: 16pt 0 6pt; } h4, h5, h6 { font-size: 11pt; margin: 12pt 0 4pt; }
h1, h2, h3, h4 { page-break-after: avoid; }
pre, code { font-family: "Cascadia Mono", Consolas, "DejaVu Sans Mono", monospace; font-size: 9pt; }
pre { background: #f5f5f5; border: 1px solid #ddd; padding: 6pt 8pt; white-space: pre-wrap; word-wrap: break-word; page-break-inside: avoid; }
code { background: #f2f2f2; padding: 0 2pt; } pre code { background: none; padding: 0; }
table { border-collapse: collapse; margin: 8pt 0; } th, td { border: 1px solid #bbb; padding: 3pt 6pt; vertical-align: top; } th { background: #eee; }
blockquote { margin: 8pt 0; padding: 2pt 10pt; border-left: 3px solid #bbb; color: #444; }
img { max-width: 100%; } a { color: #1a4fb5; text-decoration: none; }
</style></head><body>
` + body.String() + `</body></html>`, nil
}

// PrintPDF renders md (whose pictures are relative to dir) and prints it to
// out with a headless browser. The browser runs with its own empty profile,
// so it does not touch a browser the user has open.
func PrintPDF(ctx context.Context, browser, dir, title, md, lang, out string) error {
	page, err := HTML(title, md, lang)
	if err != nil {
		return err
	}
	return PrintPage(ctx, browser, dir, page, lang, len(md), out)
}

// PrintPage prints a page made by HTML or SafeHTML, whose pictures are
// relative to dir, to out (written over); size is the text's length, for
// the time it may take.
func PrintPage(ctx context.Context, browser, dir, page, lang string, size int, out string) error {
	if browser == "" {
		return errors.New("no Edge, Chrome or Chromium found to print PDF")
	}
	var err error
	// a snap browser reads and writes only the user's own folders: the
	// page, its pictures, the profile and the PDF go through one of them
	work, pageDir, outAbs := "", dir, out
	if stage := snapStage(browser); stage != "" {
		_ = os.MkdirAll(stage, 0o755)
		if work, err = os.MkdirTemp(stage, "twinfm-print-"); err != nil {
			return err
		}
		defer os.RemoveAll(work)
		if !snapReadable(dir) {
			pageDir = filepath.Join(work, "page")
			if err := copyTree(dir, pageDir); err != nil {
				return err
			}
		}
		outAbs = filepath.Join(work, "out.pdf")
	}
	tmp := filepath.Join(pageDir, ".print-"+lang+".html")
	if err := os.WriteFile(tmp, []byte(page), 0o644); err != nil {
		return err
	}
	defer os.Remove(tmp)
	profile, err := os.MkdirTemp(work, "twinfm-print-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(profile)
	abs, _ := filepath.Abs(tmp)
	outAbs, _ = filepath.Abs(outAbs)
	final, _ := filepath.Abs(out)
	_ = os.Remove(final)
	if outAbs != final {
		defer func() {
			if st, serr := os.Stat(outAbs); serr == nil && st.Size() > 0 {
				if os.Rename(outAbs, final) != nil {
					_ = copyFile(outAbs, final)
				}
			}
		}()
	}
	// a book of thousands of pages takes the browser a while: three
	// minutes and two more per megabyte of text
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute+time.Duration(size>>20)*2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser,
		"--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
		"--disable-extensions", "--allow-file-access-from-files",
		"--user-data-dir="+profile, "--no-pdf-header-footer",
		"--print-to-pdf="+outAbs, fileURL(abs))
	platform.HideWindow(cmd)
	outb, err := cmd.CombinedOutput()
	if st, serr := os.Stat(outAbs); serr == nil && st.Size() > 0 {
		return nil // moved to out by the deferred function when staged
	}
	if err == nil {
		err = errors.New("no file came out")
	}
	return fmt.Errorf("printing PDF with %s: %v %s", filepath.Base(browser), err, strings.TrimSpace(string(outb)))
}

func fileURL(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "file://" + strings.ReplaceAll(strings.ReplaceAll(p, " ", "%20"), "#", "%23")
}

// snapStage is, for a browser installed as a snap, a folder it may read
// and write (~/snap/<name>/common); "" for any other browser.
func snapStage(browser string) string {
	if runtime.GOOS != "linux" || browser == "" {
		return ""
	}
	r, err := filepath.EvalSymlinks(browser)
	if err != nil {
		r = browser
	}
	if !strings.HasPrefix(browser, "/snap/") && filepath.Base(r) != "snap" && !strings.HasPrefix(r, "/snap/") {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "snap", filepath.Base(browser), "common")
}

// snapReadable tells whether a snap can read dir: one in the home folder
// that is not under a hidden folder.
func snapReadable(dir string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	abs, _ := filepath.Abs(dir)
	rel, err := filepath.Rel(home, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if strings.HasPrefix(part, ".") && part != "." {
			return false
		}
	}
	return true
}

// copyTree copies the files of src into dst, leaving out PDFs printed
// before (the pictures and the page are what the browser needs).
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		t := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(t, 0o755)
		}
		if strings.EqualFold(filepath.Ext(p), ".pdf") || !d.Type().IsRegular() {
			return nil
		}
		return copyFile(p, t)
	})
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}
