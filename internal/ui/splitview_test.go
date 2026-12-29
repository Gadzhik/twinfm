package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
)

// Split puts the parts in the other panel's folder with the cursor on the
// first; Join from there brings back the same bytes, again into the
// other panel (the first one).
func TestSplitJoinView(t *testing.T) {
	dir := t.TempDir()
	data := bytes.Repeat([]byte("0123456789"), 300)
	put(t, filepath.Join(dir, "big.bin"), data)
	a := duApp(t, dir)
	left, right := a.panels[0], a.panels[1]
	uiDoWait(func() { left.tab().sel = map[string]bool{"big.bin": true} })
	var other string
	uiDoWait(func() {
		other = a.splitTarget(left, filepath.Join(dir, "big.bin"))
		a.runSplit(left, filepath.Join(dir, "big.bin"), other, 1000, int64(len(data)))
	})
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			e, has := right.tab().current()
			ok = has && e.Name == "big.bin.001"
		})
		return ok
	})
	for _, n := range []string{"big.bin.001", "big.bin.003", "big.bin.crc"} {
		if _, err := os.Stat(filepath.Join(other, n)); err != nil {
			t.Fatal(n, err)
		}
	}
	os.Rename(filepath.Join(dir, "big.bin"), filepath.Join(dir, "was.bin"))
	uiDoWait(func() { right.focus() })
	uiDoWait(func() { a.runAction("join") })
	key(a, fyne.KeyReturn) // the question
	waitFor(t, func() bool {
		b, err := os.ReadFile(filepath.Join(dir, "big.bin"))
		return err == nil && bytes.Equal(b, data)
	})
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			e, has := left.tab().current()
			ok = has && e.Name == "big.bin"
		})
		return ok
	})
}

// A file not bigger than one part: the dialog says so at once, not
// "1 parts", and a smaller size gives the count again.
func TestSplitOnePart(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "small.bin"), bytes.Repeat([]byte("x"), 3000))
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "small.bin")
	uiDoWait(func() { a.setActive(a.panels[0]); a.showSplit() })
	var txt string
	uiDoWait(func() { txt = overlayText(a) })
	if !strings.Contains(txt, "small.bin (2.9 KB) is not bigger than one part") || strings.Contains(txt, "1 parts") {
		t.Fatalf("700M for 3000 bytes:\n%s", txt)
	}
	uiDoWait(func() {
		for _, e := range overlayEntries(a) {
			e.SetText("1K")
		}
		txt = overlayText(a)
	})
	if !strings.Contains(txt, "→ 3 parts of") {
		t.Fatalf("1K for 3000 bytes:\n%s", txt)
	}
}
