package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2/widget"
)

func verifyText(ls []verifyLine) string {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(l.text + "\n")
	}
	return b.String()
}

func TestVerifyFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "app.tar")
	os.WriteFile(f, []byte("release bytes"), 0o644)
	h := sha256.Sum256([]byte("release bytes"))
	sum := hex.EncodeToString(h[:])
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sum+"  app.tar\n"), 0o644)
	ctx := context.Background()
	s := verifyText(verifyFile(ctx, f, "", ""))
	for _, want := range []string{"SHA-256: " + sum, "✓ Matches SHA256SUMS (SHA-256)", "No signature beside it"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in\n%s", want, s)
		}
	}
	s = verifyText(verifyFile(ctx, f, "1"+sum[1:], ""))
	if !strings.Contains(s, "✗ Does NOT match the SHA-256 you gave") {
		t.Errorf("%s", s)
	}
	// minisign, with the test key of internal/verify
	data, _ := os.ReadFile("../verify/testdata/release.tar")
	sig, _ := os.ReadFile("../verify/testdata/release.tar.minisig")
	pub, _ := os.ReadFile("../verify/testdata/test.pub")
	r := filepath.Join(dir, "release.tar")
	os.WriteFile(r, data, 0o644)
	os.WriteFile(r+".minisig", sig, 0o644)
	if s := verifyText(verifyFile(ctx, r, "", "")); !strings.Contains(s, "Paste the publisher's public key") {
		t.Errorf("%s", s)
	}
	if s := verifyText(verifyFile(ctx, r, "", string(pub))); !strings.Contains(s, "✓ release.tar.minisig: signed by the key D2C3DA1DF9F63886. Signed comment: TwinFM test release") {
		t.Errorf("%s", s)
	}
	os.WriteFile(r, append(data, 'x'), 0o644)
	if s := verifyText(verifyFile(ctx, r, "", string(pub))); !strings.Contains(s, "✗ release.tar.minisig: the signature does not match") {
		t.Errorf("%s", s)
	}
}

// The window opens on the file under the cursor.
func TestVerifyWindow(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.bin"), []byte("x"))
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "a.bin")
	uiDoWait(func() { app.runAction("verify") })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if d := app.panels[1].doc; d != nil {
				if v, is := d.owner.(*verifyView); is && len(v.lines.Objects) > 2 {
					l, _ := v.lines.Objects[1].(*widget.Label)
					ok = l != nil && strings.HasPrefix(l.Text, "SHA-256: 2d711642")
				}
			}
		})
		return ok
	})
}
