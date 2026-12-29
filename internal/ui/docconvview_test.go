package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Markdown to a web page from the Files menu: written next to it, the
// cursor on it; on a picture it says what it works on.
func TestMarkdownToHTML(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "plan.md"), []byte("# Plan\n\n- one\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "x.jpg"), []byte("x"), 0o644)
	a := duApp(t, dir)
	p := a.panels[0]
	cursorOn(t, p, "x.jpg")
	uiDoWait(func() { a.runAction("md_html") })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "Markdown file (.md)") })
	tapButton(t, a, "OK")
	cursorOn(t, p, "plan.md")
	uiDoWait(func() { a.runAction("md_html") })
	waitFor(t, func() bool {
		var name string
		uiDoWait(func() {
			if e, ok := p.tab().current(); ok {
				name = e.Name
			}
		})
		return name == "plan.html"
	})
	if b, _ := os.ReadFile(filepath.Join(dir, "plan.html")); !strings.Contains(string(b), "<li>one</li>") {
		t.Fatal(string(b))
	}
}
