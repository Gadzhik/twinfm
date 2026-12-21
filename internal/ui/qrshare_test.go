package ui

import (
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/share"
)

// The file under the cursor is served at the address in the window; Stop
// ends it.
func TestSendToPhone(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "photo.jpg"), []byte("not really a photo"))
	app := duApp(t, dir)
	old, oldDlg := shareAddresses, shareDialog
	defer func() { shareAddresses, shareDialog = old, oldDlg }()
	shareAddresses = func() []string { return []string{"127.0.0.1", "10.0.0.5"} }
	got := make(chan *share.Server, 1)
	shareDialog = func(s *share.Server) { got <- s }
	cursorOn(t, app.panels[0], "photo.jpg")
	uiDoWait(func() { app.runAction("phone") })
	var s *share.Server
	select {
	case s = <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("no window")
	}
	var url string
	uiDoWait(func() {
		for _, e := range overlayPlainEntries(app) {
			url = e.Text
		}
	})
	if url != s.URL("127.0.0.1") {
		t.Fatalf("link %q, want %q", url, s.URL("127.0.0.1"))
	}
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if string(b) != "not really a photo" {
		t.Errorf("%q", b)
	}
	waitFor(t, func() bool { return s.Downloads() == 1 })
	tapButton(t, app, "Stop")
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("still serving after Stop")
	}
}

// overlayPlainEntries lists the plain entries of the open dialogs; call
// on the UI thread.
func overlayPlainEntries(a *App) []*widget.Entry {
	var out []*widget.Entry
	for _, o := range a.win.Canvas().Overlays().List() {
		for _, c := range test.LaidOutObjects(o) {
			if e, ok := c.(*widget.Entry); ok {
				out = append(out, e)
			}
		}
	}
	return out
}
