package ui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

func TestOSVView(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/v1/querybatch" {
			w.Write([]byte(`{"results": [{"vulns": [{"id": "GHSA-test-1"}]}]}`))
			return
		}
		w.Write([]byte(`{"id": "GHSA-test-1", "summary": "A test hole", "aliases": ["CVE-2000-0001"], "affected": [{"package": {"name": "lodash", "ecosystem": "npm"}, "ranges": [{"events": [{"introduced": "0"}, {"fixed": "4.17.21"}]}]}], "database_specific": {"severity": "HIGH"}}`))
	}))
	defer srv.Close()
	old := osvBase
	osvBase = srv.URL
	defer func() { osvBase = old }()
	dir := t.TempDir()
	put(t, filepath.Join(dir, "web", "package-lock.json"), []byte(`{"lockfileVersion": 3, "packages": {"node_modules/lodash": {"version": "4.17.20"}}}`))
	app := duApp(t, dir)
	uiDoWait(func() { app.runAction("osv") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "1 packages (from 1 files)") })
	if calls.Load() != 0 {
		t.Fatal("asked before the answer")
	}
	tapButton(t, app, "Check")
	var text string
	waitFor(t, func() bool {
		uiDoWait(func() {
			text = ""
			if d := app.panels[1].doc; d != nil {
				if box, ok := d.owner.(*fyne.Container); ok {
					for _, o := range box.Objects {
						text += o.(*widget.Label).Text + "\n"
					}
				}
			}
		})
		return strings.Contains(text, "GHSA-test-1")
	})
	for _, want := range []string{"1 known vulnerabilities in 1 of 1 packages", "npm lodash@4.17.20 — GHSA-test-1 (CVE-2000-0001)", "severity: HIGH", "fixed in 4.17.21", filepath.Join("web", "package-lock.json")} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
}
