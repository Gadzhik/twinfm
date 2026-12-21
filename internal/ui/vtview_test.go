package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
	"github.com/zalando/go-keyring"
)

// Nothing is sent before the question is answered; then only the hash.
func TestVirusTotalView(t *testing.T) {
	keyring.MockInit() // tests never touch the system keyring
	data := []byte("pretend sample")
	s := sha256.Sum256(data)
	sum := hex.EncodeToString(s[:])
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+" "+r.Header.Get("x-apikey"))
		w.Write([]byte(`{"data": {"id": "` + sum + `", "type": "file", "attributes": {"meaningful_name": "s.exe",
			"last_analysis_stats": {"malicious": 2, "suspicious": 0, "undetected": 60, "harmless": 0, "timeout": 1},
			"last_analysis_results": {"E1": {"category": "malicious", "engine_name": "E1", "result": "Trojan.Test"},
			"E2": {"category": "malicious", "engine_name": "E2", "result": null}}}}}`))
	}))
	defer srv.Close()
	old := vtBase
	vtBase = srv.URL
	defer func() { vtBase = old }()
	keyring.Set(keyringService, keyringVT, "test-key")

	dir := t.TempDir()
	put(t, filepath.Join(dir, "s.exe"), data)
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "s.exe")
	uiDoWait(func() { app.runAction("virustotal") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), sum) })
	if len(asked) != 0 {
		t.Fatal("asked before the answer")
	}
	tapButton(t, app, "Ask VirusTotal")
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
		return strings.Contains(text, "engines call it malicious")
	})
	if len(asked) != 1 || asked[0] != "/files/"+sum+" test-key" {
		t.Errorf("%q", asked)
	}
	for _, want := range []string{"✗ 2 of 62 engines call it malicious, 0 suspicious.", "Known as: s.exe", "E1: Trojan.Test", "\nE2\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
}
