package ui

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/osint"
)

// A user name is looked up on the sites that answer yes or no themselves.
func TestOSINTAccounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api.github.com/users/real_dev") {
			w.Write([]byte(`{"login":"real_dev"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	old := osint.AccountsBase
	osint.AccountsBase = srv.URL
	defer func() { osint.AccountsBase = old }()
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() { v.input.SetText("@real_dev"); v.lookup() })
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.text })
		return strings.Contains(s, "Lichess: ")
	})
	uiDoWait(func() {
		for _, want := range []string{"## Accounts with this name (each site's own answer)", "- GitHub: an account exists: https://github.com/real_dev", "- Lichess: no account with this name", "- Keybase: not checked (404 Not Found)", "may belong to another person"} {
			if !strings.Contains(v.text, want) {
				t.Errorf("no %q in\n%s", want, v.text)
			}
		}
		v.frame.Close()
	})
}

// A document opened in the panel gets its active content listed.
func TestOSINTDocRisks(t *testing.T) {
	dir := t.TempDir()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, s := range map[string]string{"word/document.xml": "<w:document/>", "word/vbaProject.bin": "x", "docProps/core.xml": "<cp:coreProperties/>"} {
		f, _ := w.Create(n)
		f.Write([]byte(s))
	}
	w.Close()
	os.WriteFile(filepath.Join(dir, "invoice.docm"), b.Bytes(), 0o644)
	os.WriteFile(filepath.Join(dir, "old.rtf"), []byte(`{\rtf1 {\object\objupdate{\*\objdata 01}}}`), 0o644)
	a := duApp(t, dir)
	for name, want := range map[string]string{"invoice.docm": "VBA macros (word/vbaProject.bin)", "old.rtf": "embedded OLE objects"} {
		cursorOn(t, a.panels[0], name)
		uiDoWait(func() { a.runAction("osint") })
		var v *osintView
		waitFor(t, func() bool { v = osintOf(a); return v != nil })
		waitFor(t, func() bool {
			var s string
			uiDoWait(func() { s = v.text })
			return strings.Contains(s, "## Active content")
		})
		uiDoWait(func() {
			if !strings.Contains(v.text, want) || !strings.Contains(v.text, "does not make a document malicious") {
				t.Errorf("%s:\n%s", name, v.text)
			}
			v.frame.Close()
		})
	}
}

// Every report adds to the case's graph; it shows, saves and goes into
// the evidence page.
func TestOSINTGraph(t *testing.T) {
	dir := t.TempDir()
	a := duApp(t, dir)
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.showGraph()
		if !strings.Contains(v.status.Text, "Nothing to draw yet") {
			t.Errorf("empty: %q", v.status.Text)
		}
		v.kind, v.target = osint.KindDomain, "example.com"
		v.setReport("# example.com (domain)\n\n## DNS\n- A: 203.0.113.10\n\n## Hosting\n- 203.0.113.10: AS64500 Example Hosting\n")
		v.kind, v.target = osint.KindIP, "203.0.113.10"
		v.setReport("# 203.0.113.10 (ip)\n\n## Reverse DNS\n- host-10.example.net\n")
		// example.com → the IP twice (DNS, Hosting), the IP → AS64500 and → its name
		if n := len(v.graph.Edges()); n != 4 {
			t.Errorf("%d links", n)
		}
		v.showGraph()
		if a.win.Canvas().Overlays().Top() == nil {
			t.Error("no graph dialog")
		}
		a.win.Canvas().Overlays().Top().Hide()
		v.saveEvidence()
		v.frame.Close()
	})
	ms, _ := filepath.Glob(filepath.Join(dir, "osint-*-evidence.html"))
	if len(ms) != 1 {
		t.Fatalf("evidence: %v", ms)
	}
	b, _ := os.ReadFile(ms[0])
	if !strings.Contains(string(b), "<h2>Links of the case</h2>") || !strings.Contains(string(b), `src="data:image/png;base64,iVBOR`) {
		t.Errorf("no graph in the evidence page")
	}
}
