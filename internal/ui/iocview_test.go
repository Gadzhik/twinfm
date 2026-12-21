package ui

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestIOCView(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "report.txt"), []byte("C2 at hxxp://bad[.]example[.]com/x and 198.51.100.4, CVE-2024-3094.\n"))
	put(t, filepath.Join(dir, "prog.bin"), append([]byte{0x7f, 'E', 'L', 'F', 0, 0, 1}, []byte("\x00\x01connect 192.0.2.10\x00ab\x00")...))
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "report.txt")
	uiDoWait(func() { app.runAction("iocs") })
	var v *iocView
	uiDoWait(func() { v, _ = app.panels[1].doc.owner.(*iocView) })
	if v == nil {
		t.Fatal("no view")
	}
	var got []string
	uiDoWait(func() {
		for _, i := range v.items {
			got = append(got, i.Type+" "+i.Value)
		}
		v.copyAll()
	})
	if strings.Join(got, "|") != "URL http://bad.example.com/x|Domain bad.example.com|IPv4 198.51.100.4|CVE CVE-2024-3094" {
		t.Errorf("%q", got)
	}
	if c := app.fa.Clipboard().Content(); !strings.HasPrefix(c, "URL\thttp://bad.example.com/x\n") {
		t.Errorf("clipboard %q", c)
	}
	// a binary file: its strings
	uiDoWait(func() { app.panels[1].doc.Close() })
	cursorOn(t, app.panels[0], "prog.bin")
	uiDoWait(func() { app.runAction("iocs") })
	uiDoWait(func() { v, _ = app.panels[1].doc.owner.(*iocView) })
	uiDoWait(func() {
		if len(v.items) != 1 || v.items[0].Value != "192.0.2.10" || !strings.Contains(v.summary.Text, "A binary file") {
			t.Errorf("%+v %q", v.items, v.summary.Text)
		}
	})
}
