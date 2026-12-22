package platform

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf16"
)

// a $I note as Windows writes it
func recycleNote(ver uint64, path string, at time.Time) []byte {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint64(b[0:], ver)
	binary.LittleEndian.PutUint64(b[8:], 1234)
	binary.LittleEndian.PutUint64(b[16:], uint64(at.UnixNano()/100+116444736000000000))
	u := append(utf16.Encode([]rune(path)), 0)
	if ver == 2 {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(u)))
	} else {
		u = append(u, make([]uint16, 260-len(u))...)
	}
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

func TestParseRecycleInfo(t *testing.T) {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for _, v := range []uint64{1, 2} {
		p, got, ok := parseRecycleInfo(recycleNote(v, `C:\Users\me\Документы\a b.txt`, at))
		if !ok || p != `C:\Users\me\Документы\a b.txt` || !got.Equal(at) {
			t.Errorf("version %d: %q %v %v", v, p, got, ok)
		}
	}
	for _, b := range [][]byte{nil, make([]byte, 24), append(recycleNote(2, "x", at)[:24], 0xff, 0xff, 0, 0)} {
		if _, _, ok := parseRecycleInfo(b); ok {
			t.Errorf("% x read", b)
		}
	}
}

func TestFindRecycled(t *testing.T) {
	dir := t.TempDir()
	orig := filepath.Join(dir, "docs", "a.txt")
	start := time.Now()
	put := func(id, path string, at time.Time, withR bool) {
		os.WriteFile(filepath.Join(dir, "$I"+id), recycleNote(2, path, at), 0o644)
		if withR {
			os.WriteFile(filepath.Join(dir, "$R"+id), []byte("x"), 0o644)
		}
	}
	put("OLD.txt", orig, start.Add(-time.Hour), true)   // deleted before: not this one
	put("OTHER.txt", orig+"x", start, true)             // another file
	put("NOR.txt", orig, start.Add(time.Second), false) // its $R is gone
	put("NEW.txt", orig, start.Add(time.Millisecond), true)
	file, info := findRecycled(dir, orig, start)
	if file != filepath.Join(dir, "$RNEW.txt") || info != filepath.Join(dir, "$INEW.txt") {
		t.Errorf("%q %q", file, info)
	}
	if f, _ := findRecycled(dir, filepath.Join(dir, "none"), start); f != "" {
		t.Error(f)
	}
}

func TestUntrash(t *testing.T) {
	dir := t.TempDir()
	orig := filepath.Join(dir, "gone", "deeper", "a.txt")
	in := filepath.Join(dir, "trash-a.txt")
	note := filepath.Join(dir, "a.trashinfo")
	os.WriteFile(in, []byte("data"), 0o644)
	os.WriteFile(note, []byte("note"), 0o644)
	tr := Trashed{Original: orig, File: in, Info: note}
	os.MkdirAll(filepath.Dir(orig), 0o755)
	os.WriteFile(orig, []byte("new"), 0o644)
	if err := Untrash(tr); err != ErrRestoreExists {
		t.Errorf("over a file: %v", err)
	}
	os.RemoveAll(filepath.Join(dir, "gone"))
	if err := Untrash(tr); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(orig); string(b) != "data" {
		t.Errorf("%q", b)
	}
	if _, err := os.Stat(note); !os.IsNotExist(err) {
		t.Error("the note is left in the trash")
	}
	if err := Untrash(tr); err != ErrRestoreExists {
		t.Error(err)
	}
	os.Remove(orig)
	if err := Untrash(tr); err != ErrNotInTrash {
		t.Error(err)
	}
	if err := Untrash(Trashed{Original: orig}); err != ErrNotInTrash {
		t.Error(err)
	}
}

func TestRenameNoReplace(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(a, []byte("a"), 0o644)
	os.WriteFile(b, []byte("b"), 0o644)
	if err := RenameNoReplace(a, b); err != ErrRestoreExists {
		t.Errorf("over b: %v", err)
	}
	if x, _ := os.ReadFile(b); string(x) != "b" {
		t.Error("b replaced")
	}
	os.Remove(b)
	if err := RenameNoReplace(a, b); err != nil {
		t.Fatal(err)
	}
	if x, _ := os.ReadFile(b); string(x) != "a" {
		t.Error("not renamed")
	}
}
