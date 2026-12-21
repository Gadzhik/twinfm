package ui

import (
	"strings"
	"testing"
)

func TestCodecView(t *testing.T) {
	app := duApp(t, t.TempDir())
	uiDoWait(func() { app.runAction("codec") })
	var v *codecView
	uiDoWait(func() { v, _ = app.panels[1].doc.owner.(*codecView) })
	if v == nil {
		t.Fatal("no view")
	}
	uiDoWait(func() {
		v.in.SetText("ZmxhZ3t4fQ==") // Base64 → text is first
		if v.out.Text != "flag{x}" {
			t.Errorf("%q %q", v.out.Text, v.status.Text)
		}
		v.op.SetSelectedIndex(len(v.op.Options) - 4) // XOR
		if v.status.Text == "" || v.out.Text != "" {
			t.Errorf("no key: %q %q", v.out.Text, v.status.Text)
		}
		v.in.SetText("6c66676d")
		v.guess()
		if !strings.Contains(v.out.Text, "hex → text\nlfgm") {
			t.Errorf("%q", v.out.Text)
		}
	})
}
