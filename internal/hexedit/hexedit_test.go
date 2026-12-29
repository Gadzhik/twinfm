package hexedit

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEdit(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.bin")
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<16) // 1 MB
	copy(data[700000:], "NEEDLE")
	os.WriteFile(p, data, 0o644)
	h, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	b, mark, _ := h.Read(int64(len(data))-4, 100)
	if string(b) != "cdef" || len(mark) != 4 {
		t.Fatal("end:", string(b))
	}
	h.Set(0, 'X')
	h.Set(1, 'Y')
	h.Set(1, 'Z')
	h.Set(2, '2') // the same as on disk: nothing
	b, mark, _ = h.Read(0, 3)
	if string(b) != "XZ2" || !mark[0] || !mark[1] || mark[2] || h.Changed() != 2 {
		t.Fatal(string(b), mark, h.Changed())
	}
	h.Undo()
	if b, _, _ = h.Read(0, 2); string(b) != "XY" {
		t.Fatal("undo:", string(b))
	}
	h.Undo()
	h.Undo()
	if b, _, _ = h.Read(0, 2); string(b) != "01" || h.Changed() != 0 {
		t.Fatal("undo all:", string(b), h.Changed())
	}
	h.Redo()
	if b, _, _ = h.Read(0, 2); string(b) != "X1" {
		t.Fatal("redo:", string(b))
	}
	at, _ := h.Find(context.Background(), []byte("NEEDLE"), 1, false)
	if at != 700000 {
		t.Fatal("find:", at)
	}
	if at, _ := h.Find(context.Background(), []byte("NEEDLE"), int64(len(data)), true); at != 700000 {
		t.Fatal("find back:", at)
	}
	if at, _ := h.Find(context.Background(), []byte("NEEDLE"), 700001, false); at != -1 {
		t.Fatal("past:", at)
	}
	if at, _ := h.Find(context.Background(), []byte("X1"), 0, false); at != 0 {
		t.Fatal("changed bytes found:", at)
	}
	h.Set(int64(len(data))-1, '!')
	if err := h.Save(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if len(got) != len(data) || got[0] != 'X' || got[len(got)-1] != '!' || !bytes.Equal(got[1:len(got)-1], data[1:len(data)-1]) {
		t.Fatal("saved wrong")
	}
	h.Set(5, '#')
	later := time.Now().Add(time.Minute)
	os.Chtimes(p, later, later)
	if err := h.Save(); !errors.Is(err, ErrChanged) {
		t.Fatal("changed on disk:", err)
	}
}

func TestParse(t *testing.T) {
	for in, want := range map[string]string{"de ad be ef": "\xde\xad\xbe\xef", "0x7f45": "\x7f\x45", "cafe": "cafe", "hello": "hello"} {
		if b, err := Pattern(in, false); err != nil || string(b) != want {
			t.Errorf("%q: %q %v", in, b, err)
		}
	}
	if b, _ := Pattern("cafe", true); string(b) != "\xca\xfe" {
		t.Error("hex only")
	}
	if _, err := Pattern("xyz", true); err == nil {
		t.Error("not hex")
	}
	for in, want := range map[string]int64{"1024": 1024, "0x400": 1024, "400h": 1024, "-16": 4984, "99999": 4999, "0": 0} {
		if v, err := ParseOffset(in, 5000); err != nil || v != want {
			t.Errorf("%q: %d %v", in, v, err)
		}
	}
	if _, err := ParseOffset("12z", 1000); err == nil {
		t.Error("12z")
	}
}
