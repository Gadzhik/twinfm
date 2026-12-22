package ui

import (
	"encoding/base64"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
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
		v.op.SetSelected("XOR with the key")
		if v.status.Text == "" || v.out.Text != "" {
			t.Errorf("no key: %q %q", v.out.Text, v.status.Text)
		}
		v.in.SetText("6c66676d")
		v.guess()
		if !strings.Contains(v.out.Text, "hex → text\nlfgm") {
			t.Errorf("%q", v.out.Text)
		}
		b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
		v.op.SetSelected("JWT: read and check (key: the secret or public key)")
		v.key.SetText("")
		v.in.SetText(b64(`{"alg":"none"}`) + "." + b64(`{"sub":"tester"}`) + ".")
		if !strings.Contains(v.out.Text, `"sub": "tester"`) || !strings.Contains(v.out.Text, "alg none") {
			t.Errorf("%q %q", v.out.Text, v.status.Text)
		}
		v.op.SetSelected("What kind of hash is this?")
		v.in.SetText("$2b$05$JbVhN9JGv8hx3TgHTgb2DepyV3egDiqhYtr.C/HP.VawUpz0mwV6W")
		if !strings.Contains(v.out.Text, "bcrypt — hashcat -m 3200") {
			t.Errorf("%q %q", v.out.Text, v.status.Text)
		}
	})
	// Escape typed in the text closes the view
	uiDoWait(func() { v.in.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape}) })
	waitFor(t, func() bool { return app.panels[1].doc == nil })
}
