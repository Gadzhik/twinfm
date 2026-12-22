package wipe

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPaths(t *testing.T) {
	dir := t.TempDir()
	secret := bytes.Repeat([]byte("made-up secret 42 "), 200000) // 3.6 MB, more than one buffer
	os.MkdirAll(filepath.Join(dir, "box", "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "box", "a.txt"), secret, 0o644)
	os.WriteFile(filepath.Join(dir, "box", "sub", "ro.txt"), []byte("read-only secret"), 0o444)
	os.WriteFile(filepath.Join(dir, "box", "empty"), nil, 0o644)
	outside := filepath.Join(dir, "keep.txt")
	os.WriteFile(outside, []byte("not to be touched"), 0o644)
	linked := false
	if os.Symlink(outside, filepath.Join(dir, "box", "link")) == nil {
		linked = true
	}
	var seen [][]byte
	afterOverwrite = func(p string) {
		b, _ := os.ReadFile(p)
		seen = append(seen, b)
	}
	defer func() { afterOverwrite = nil }()
	var got int64
	r, err := Paths(context.Background(), []string{filepath.Join(dir, "box")}, func(n int64) { got += n })
	if err != nil {
		t.Fatal(err)
	}
	if r.Files != 3 || r.Folders != 2 || r.Bytes != int64(len(secret))+16 || got != r.Bytes || len(r.Skipped) != 0 {
		t.Errorf("%+v %d", r, got)
	}
	if linked && r.Links != 1 {
		t.Error("link", r.Links)
	}
	// the bytes in the file were others before it was deleted, and as long
	for _, b := range seen {
		if bytes.Contains(b, []byte("secret")) {
			t.Error("not overwritten")
		}
	}
	if len(seen) != 3 || len(seen[0]) != len(secret) {
		t.Errorf("%d files seen", len(seen))
	}
	if _, err := os.Stat(filepath.Join(dir, "box")); !os.IsNotExist(err) {
		t.Error("box is still there")
	}
	if b, _ := os.ReadFile(outside); string(b) != "not to be touched" {
		t.Error("the link was followed")
	}
	// nothing with a random name left behind
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Error(es)
	}
}

func TestHardLink(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(a, []byte("shared"), 0o644)
	if err := os.Link(a, b); err != nil {
		t.Skip(err)
	}
	r, _ := Paths(context.Background(), []string{a}, nil)
	if r.Files != 0 || len(r.Skipped) != 1 || r.Skipped[0].Err != ErrLinked {
		t.Errorf("%+v", r)
	}
	if got, _ := os.ReadFile(b); string(got) != "shared" {
		t.Error("the other name changed")
	}
}

func TestStop(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	os.WriteFile(p, []byte("x"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Paths(ctx, []string{p}, nil); err != context.Canceled {
		t.Error(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Error("deleted after the stop")
	}
}

func TestSize(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "d"), 0o755)
	os.WriteFile(filepath.Join(dir, "d", "a"), make([]byte, 10), 0o644)
	os.WriteFile(filepath.Join(dir, "b"), make([]byte, 5), 0o644)
	if runtime.GOOS != "windows" {
		os.Symlink(filepath.Join(dir, "b"), filepath.Join(dir, "d", "l"))
	}
	if n, s := Size([]string{filepath.Join(dir, "d"), filepath.Join(dir, "b")}); n != 2 || s != 15 {
		t.Error(n, s)
	}
}
