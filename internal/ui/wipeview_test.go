package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/wipe"
)

func TestWipeView(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("made-up secret"), 0o644)
	os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("keep"), 0o644)
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "secret.txt")
	uiDoWait(func() { app.runAction("wipe") })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Securely delete \"secret.txt\"") })
	var run *widget.Button
	var sure *widget.Check
	uiDoWait(func() {
		for _, o := range app.win.Canvas().Overlays().List() {
			for _, c := range test.LaidOutObjects(o) {
				switch x := c.(type) {
				case *widget.Button:
					if x.Text == "Delete securely" {
						run = x
					}
				case *widget.Check:
					sure = x
				}
			}
		}
	})
	if run == nil || sure == nil {
		t.Fatal("no button or box")
	}
	if !strings.Contains(overlayText(app), "Copies elsewhere are not reached") {
		t.Error(overlayText(app))
	}
	disabled := false
	uiDoWait(func() { disabled = run.Disabled() })
	if !disabled {
		t.Fatal("the button works before the box is ticked")
	}
	// words typed into this dialog by mistake, Enter after them: nothing
	// happens, even with a space (which ticks the box) or a "y" in them
	foc := func() (k *keyCatcher) {
		uiDoWait(func() { k, _ = app.win.Canvas().Focused().(*keyCatcher) })
		return
	}()
	if foc == nil {
		t.Fatal("the dialog has no key focus")
	}
	uiDoWait(func() {
		for _, r := range "copy yesterday files" {
			if r == ' ' {
				foc.TypedKey(&fyne.KeyEvent{Name: fyne.KeySpace})
			}
			foc.TypedRune(r)
		}
		foc.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	})
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "secret.txt")); err != nil || sure.Checked {
		t.Fatal("typing answered the dialog:", err, sure.Checked)
	}
	// a phrase ending with a space ("ok " and Enter) does not either
	uiDoWait(func() {
		foc.TypedRune('o')
		foc.TypedRune('k')
		foc.TypedKey(&fyne.KeyEvent{Name: fyne.KeySpace})
		foc.TypedRune(' ')
		foc.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	})
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "secret.txt")); err != nil || sure.Checked {
		t.Fatal("a phrase ending with a space answered the dialog:", err, sure.Checked)
	}
	old := wipeTyping
	wipeTyping = 100 * time.Millisecond
	defer func() { wipeTyping = old }()
	time.Sleep(200 * time.Millisecond)                                     // a pause after the typing
	uiDoWait(func() { foc.TypedKey(&fyne.KeyEvent{Name: fyne.KeySpace}) }) // Space ticks the box on purpose
	uiDoWait(func() { disabled = run.Disabled() })
	if disabled {
		t.Fatal("still disabled")
	}
	uiDoWait(func() { run.OnTapped() })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Files overwritten and deleted: 1") })
	if _, err := os.Stat(filepath.Join(dir, "secret.txt")); !os.IsNotExist(err) {
		t.Error("still there")
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Error(es)
	}
}

func TestWipeWarnings(t *testing.T) {
	all := strings.Join(wipeWarnings(wipe.Place{FS: "btrfs", CopyOnW: true, Flash: wipe.Yes, Encrypted: wipe.Yes}), "\n")
	for _, s := range []string{"btrfs writes changes", "The disk is an SSD", "encrypted (LUKS)", "Copies elsewhere"} {
		if !strings.Contains(all, s) {
			t.Error(s, all)
		}
	}
	if strings.Contains(all, "full-disk encryption") {
		t.Error("advises encryption on an encrypted disk")
	}
	hdd := strings.Join(wipeWarnings(wipe.Place{FS: "ext4", Flash: wipe.No, Encrypted: wipe.No}), "\n")
	if strings.Contains(hdd, "SSD") || strings.Contains(hdd, "copy-on-write") || strings.Contains(hdd, "full-disk") {
		t.Error(hdd)
	}
	ssd := strings.Join(wipeWarnings(wipe.Place{FS: "ext4", Flash: wipe.Yes, Encrypted: wipe.No}), "\n")
	if !strings.Contains(ssd, "full-disk encryption") {
		t.Error(ssd)
	}
}
