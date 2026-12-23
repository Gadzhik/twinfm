package ui

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.org/x/crypto/ssh"
)

func overlayRadio(a *App) *widget.RadioGroup {
	var r *widget.RadioGroup
	uiDoWait(func() {
		for _, o := range a.win.Canvas().Overlays().List() {
			for _, c := range test.LaidOutObjects(o) {
				if x, ok := c.(*widget.RadioGroup); ok {
					r = x
				}
			}
		}
	})
	return r
}

// cursorWhenListed waits until the panel lists name (a refresh runs in
// the background), then puts the cursor on it.
func cursorWhenListed(t *testing.T, p *Panel, name string) {
	t.Helper()
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			for _, e := range p.tab().items {
				ok = ok || e.Name == name
			}
		})
		return ok
	})
	cursorOn(t, p, name)
}

// overlayText is the text of the labels in the open dialogs.
func overlayText(a *App) string {
	var b strings.Builder
	for _, o := range a.win.Canvas().Overlays().List() {
		for _, c := range test.LaidOutObjects(o) {
			switch x := c.(type) {
			case *widget.Label:
				b.WriteString(x.Text + "\n")
			case *widget.RichText:
				b.WriteString(x.String() + "\n")
			}
		}
	}
	return b.String()
}

// A password: encrypted to name.age, shown with F3 in memory only, and
// decrypted to the file again; a wrong password opens nothing.
func TestAgePassword(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "notes.txt"), []byte("my private notes\n"))
	a := duApp(t, dir)
	a.cfg.UseTrash = false
	cursorOn(t, a.panels[0], "notes.txt")
	uiDoWait(func() { a.setActive(a.panels[0]); a.runAction("age") })
	es := overlayEntries(a) // password, repeat, keys
	if len(es) != 3 || overlayRadio(a) == nil {
		t.Fatalf("encrypt dialog: %d entries", len(es))
	}
	uiDoWait(func() {
		es[0].SetText("correct horse battery")
		es[1].SetText("correct horse battery")
	})
	tapButton(t, a, "Encrypt")
	enc := filepath.Join(dir, "notes.txt.age")
	waitFor(t, func() bool { st, err := os.Stat(enc); return err == nil && st.Size() > 100 })
	waitFor(t, func() bool { return len(overlayEntries(a)) == 0 })
	raw, _ := os.ReadFile(enc)
	if !strings.HasPrefix(string(raw), "age-encryption.org/v1\n-> scrypt ") || strings.Contains(string(raw), "private notes") {
		t.Fatalf("not an age password file: %q", raw[:40])
	}

	// F3: asks the password, shows the text; no plain file is written
	os.Remove(filepath.Join(dir, "notes.txt"))
	uiDoWait(func() { a.refreshBoth() })
	cursorWhenListed(t, a.panels[0], "notes.txt.age")
	uiDoWait(func() { a.runAction("view") })
	waitFor(t, func() bool { return len(overlayEntries(a)) == 1 })
	uiDoWait(func() { overlayEntries(a)[0].SetText("wrong horse battery") })
	tapButton(t, a, "Decrypt")
	waitFor(t, func() bool { return len(overlayEntries(a)) == 0 })
	var shown string
	waitFor(t, func() bool {
		uiDoWait(func() { shown = overlayText(a) })
		return strings.Contains(shown, "does not open")
	})
	uiDoWait(func() {
		for a.win.Canvas().Overlays().Top() != nil {
			a.win.Canvas().Overlays().Remove(a.win.Canvas().Overlays().Top())
		}
	})
	uiDoWait(func() { a.runAction("view") })
	waitFor(t, func() bool { return len(overlayEntries(a)) == 1 })
	uiDoWait(func() { overlayEntries(a)[0].SetText("correct horse battery") })
	tapButton(t, a, "Decrypt")
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if d := a.panels[1].doc; d != nil {
				if v, is := d.owner.(*viewer); is {
					ok = strings.Contains(string(v.data), "my private notes")
				}
			}
		})
		return ok
	})
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err == nil {
		t.Error("viewing wrote the plain text")
	}

	// decrypt to a file
	uiDoWait(func() { a.panels[1].closeDoc(a.panels[1].doc); a.setActive(a.panels[0]) })
	cursorWhenListed(t, a.panels[0], "notes.txt.age")
	uiDoWait(func() { a.runAction("age") })
	waitFor(t, func() bool { return len(overlayEntries(a)) == 1 })
	uiDoWait(func() { overlayEntries(a)[0].SetText("correct horse battery") })
	tapButton(t, a, "Decrypt")
	waitFor(t, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "notes.txt"))
		return err == nil && string(b) == "my private notes\n"
	})
}

// SSH keys: encrypted for the public key, decrypted with the private one.
func TestAgeSSHKey(t *testing.T) {
	dir := t.TempDir()
	pk, sk, _ := ed25519.GenerateKey(rand.Reader)
	b, _ := ssh.MarshalPrivateKey(sk, "test")
	keyFile := filepath.Join(t.TempDir(), "id_ed25519")
	os.WriteFile(keyFile, pem.EncodeToMemory(b), 0o600)
	sp, _ := ssh.NewPublicKey(pk)
	old, oldPub := ageKeyFiles, ageSSHPublic
	ageKeyFiles = func() []string { return []string{keyFile} }
	ageSSHPublic = func() string { return string(ssh.MarshalAuthorizedKey(sp)) }
	t.Cleanup(func() { ageKeyFiles, ageSSHPublic = old, oldPub })

	put(t, filepath.Join(dir, "plan.md"), []byte("# plan\n"))
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "plan.md")
	uiDoWait(func() { a.setActive(a.panels[0]); a.runAction("age") })
	waitFor(t, func() bool { return overlayRadio(a) != nil })
	if c := formLabelColor(t, a, "Public keys"); c != theme.ColorNameDisabled { // drawn as it opens
		t.Errorf("the keys' label is %q at first, not grey", c)
	}
	uiDoWait(func() { overlayRadio(a).SetSelected("Public keys") })
	if c := formLabelColor(t, a, "Public keys"); c != theme.ColorNameForeground {
		t.Errorf("the keys' label is %q, not lit", c)
	}
	if c := formLabelColor(t, a, "Password"); c != theme.ColorNameDisabled {
		t.Errorf("the password's label is %q, not grey", c)
	}
	tapButton(t, a, "Add my SSH key")
	es := overlayEntries(a)
	if !strings.HasPrefix(es[2].Text, "ssh-ed25519 ") {
		t.Fatalf("keys: %q", es[2].Text)
	}
	tapButton(t, a, "Encrypt")
	enc := filepath.Join(dir, "plan.md.age")
	waitFor(t, func() bool { st, err := os.Stat(enc); return err == nil && st.Size() > 100 })
	raw, _ := os.ReadFile(enc)
	if !strings.Contains(string(raw), "\n-> ssh-ed25519 ") {
		t.Fatalf("not for the SSH key: %q", raw[:60])
	}
	os.Remove(filepath.Join(dir, "plan.md"))
	uiDoWait(func() { a.refreshBoth() })
	cursorWhenListed(t, a.panels[0], "plan.md.age")
	waitFor(t, func() bool { return len(overlayEntries(a)) == 0 })
	uiDoWait(func() { a.runAction("age") })
	waitFor(t, func() bool { return len(overlayEntries(a)) == 2 }) // key file, passphrase
	if es := overlayEntries(a); es[0].Text != keyFile {
		t.Errorf("key file %q", es[0].Text)
	}
	tapButton(t, a, "Decrypt")
	waitFor(t, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "plan.md"))
		return err == nil && string(b) == "# plan\n"
	})
}

// formLabelColor is the colour of a label in the form of the dialog shown.
func formLabelColor(t *testing.T, a *App, label string) fyne.ThemeColorName {
	t.Helper()
	c := fyne.ThemeColorName("not found")
	uiDoWait(func() {
		for _, o := range a.win.Canvas().Overlays().List() {
			for _, x := range test.LaidOutObjects(o) {
				if r, ok := x.(*widget.RichText); ok && len(r.Segments) > 0 {
					if s, ok := r.Segments[len(r.Segments)-1].(*widget.TextSegment); ok && s.Text == label {
						c = s.Style.ColorName
					}
				}
			}
		}
	})
	return c
}
