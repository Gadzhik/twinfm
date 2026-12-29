package splitjoin

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitJoin(t *testing.T) {
	src := t.TempDir()
	data := make([]byte, 2500)
	rand.New(rand.NewSource(1)).Read(data)
	file := filepath.Join(src, "фильм.mkv")
	os.WriteFile(file, data, 0o644)
	parts := t.TempDir()
	var last int64
	got, err := Split(context.Background(), file, parts, 1000, func(n int64) { last = n })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || filepath.Base(got[2]) != "фильм.mkv.003" || filepath.Base(got[3]) != "фильм.mkv.crc" || last != 2500 {
		t.Fatal(got, last)
	}
	crc, _ := os.ReadFile(got[3])
	if !strings.Contains(string(crc), "filename=фильм.mkv\r\nsize=2500\r\ncrc32=") {
		t.Errorf("crc file: %q", crc)
	}
	if _, err := Split(context.Background(), file, parts, 1000, nil); err == nil {
		t.Error("split again over the parts")
	}
	out := t.TempDir()
	j, err := Join(context.Background(), got[1], out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(j); !bytes.Equal(b, data) || filepath.Base(j) != "фильм.mkv" {
		t.Fatal("joined differs", j)
	}
	j2, err := Join(context.Background(), got[3], out, nil)
	if err != nil || filepath.Base(j2) != "фильм (2).mkv" {
		t.Fatal("not written over:", j2, err)
	}
	// a damaged part
	b, _ := os.ReadFile(got[1])
	b[5] ^= 1
	os.WriteFile(got[1], b, 0o644)
	if _, err := Join(context.Background(), got[0], out, nil); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Error("damaged:", err)
	}
	// a missing last part
	os.Remove(got[2])
	if _, err := Join(context.Background(), got[0], out, nil); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Error("missing:", err)
	}
	if es, _ := os.ReadDir(out); len(es) != 2 {
		t.Errorf("a bad join left a file: %d files", len(es))
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"100M": 100 << 20, "4095 MB": 4095 << 20, "1.5G": 3 << 29, "25000k": 25000 << 10, "123": 123, "2,5 MiB": 5 << 19} {
		if g, err := ParseSize(in); err != nil || g != want {
			t.Errorf("%s: %d %v", in, g, err)
		}
	}
	for _, bad := range []string{"", "x", "-5M", "0"} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestCancelLeavesNothing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.bin")
	os.WriteFile(file, make([]byte, 5000), 0o644)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Split(ctx, file, dir, 1000, nil); err == nil {
		t.Fatal("cancelled")
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("left %d files", len(es))
	}
}
