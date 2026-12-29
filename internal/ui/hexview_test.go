package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
)

// Alt+H on a file: typing in the hex column and in the text column
// overwrites bytes, Ctrl+Z takes one back, Ctrl+G and Ctrl+F move the
// cursor, Ctrl+S writes only the changed bytes, closing with changes asks.
func TestHexEdit(t *testing.T) {
	dir := t.TempDir()
	data := bytes.Repeat([]byte{0}, 5000)
	copy(data[4000:], "MAGIC")
	p := filepath.Join(dir, "blob.bin")
	put(t, p, data)
	a := duApp(t, dir)
	pn := a.activePanel()
	waitFor(t, func() bool { var n int; uiDoWait(func() { n = len(pn.tab().items) }); return n > 0 })
	cursorOn(t, pn, "blob.bin")
	uiDoWait(func() { a.runAction("hex_edit") })
	var v *hexView
	uiDoWait(func() {
		if f := pn.other().doc; f != nil {
			v, _ = f.owner.(*hexView)
		}
	})
	if v == nil {
		t.Fatal("no hex editor")
	}
	key := func(k fyne.KeyName) { uiDoWait(func() { v.frame.TypedKey(&fyne.KeyEvent{Name: k}) }) }
	typ := func(s string) {
		for _, r := range s {
			uiDoWait(func() { v.frame.TypedRune(r) })
		}
	}
	short := func(k string) { uiDoWait(func() { v.frame.shortcuts[k]() }) }
	typ("deAD") // two bytes in the hex column
	key(fyne.KeyTab)
	typ("hi") // two in the text column
	if b, _, _ := v.h.Read(0, 4); string(b) != "\xde\xadhi" || v.cur != 4 {
		t.Fatalf("% x cur %d", b, v.cur)
	}
	short("Ctrl+Z")
	if b, _, _ := v.h.Read(0, 4); string(b) != "\xde\xadh\x00" || v.cur != 3 {
		t.Fatalf("undo: % x cur %d", b, v.cur)
	}
	short("Ctrl+F")
	uiDoWait(func() { v.bar.SetText("MAGIC"); v.bar.onEnter() })
	waitFor(t, func() bool { var c int64; uiDoWait(func() { c = v.cur }); return c == 4000 })
	short("Ctrl+G")
	uiDoWait(func() { v.bar.SetText("0x10"); v.bar.onEnter() })
	if v.cur != 16 {
		t.Fatal("go to:", v.cur)
	}
	short("Ctrl+G")
	uiDoWait(func() { v.bar.SetText("-1"); v.bar.onEnter() })
	if v.cur != 4999 {
		t.Fatal("from the end:", v.cur)
	}
	typ("!") // the text column still: the last byte
	uiDoWait(func() { v.frame.Close() })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "not saved yet") })
	tapButton(t, a, "Save")
	got, _ := os.ReadFile(p)
	want := append([]byte{}, data...)
	copy(want, "\xde\xadh")
	want[4999] = '!'
	if !bytes.Equal(got, want) {
		t.Fatalf("saved % x … % x", got[:4], got[4996:])
	}
	if !v.frame.closed {
		t.Fatal("not closed after saving")
	}
}
