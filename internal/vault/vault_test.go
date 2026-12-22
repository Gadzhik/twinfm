package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestVaultRoundTrip(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	dir := filepath.Join(t.TempDir(), "safe")
	const pw = "correct horse 42"
	if err := Create(dir, "short"); err == nil {
		t.Error("a short password was taken")
	}
	if err := Create(dir, pw); err != nil {
		t.Fatal(err)
	}
	if !IsVault(dir) {
		t.Fatal("not a vault")
	}
	if _, err := Open(dir, "wrong password!"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong password: %v", err)
	}
	ctx := context.Background()
	v, err := Open(dir, pw)
	if err != nil {
		t.Fatal(err)
	}
	work, err := v.Unlock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no such modes (Go shows 0777 for a folder)
	if info, _ := os.Stat(work); runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("working folder %v", info.Mode())
	}
	write(t, filepath.Join(work, "паспорт.txt"), "secret one")
	write(t, filepath.Join(work, "deep", "er", "b.txt"), "secret two")
	os.MkdirAll(filepath.Join(work, "empty"), 0o755)
	// Windows lets only administrators and Developer Mode make links
	linked := os.Symlink("паспорт.txt", filepath.Join(work, "link")) == nil
	ch, err := v.Lock(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Added) != 2 || linked && (len(ch.Skipped) != 1 || ch.Skipped[0] != "link") || !linked && len(ch.Skipped) != 0 {
		t.Errorf("%+v", ch)
	}
	if _, err := os.Stat(work); err == nil {
		t.Error("the working folder is still there")
	}
	// nothing readable in the vault
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if !d.IsDir() && strings.Contains(read(t, p), "secret") {
			t.Errorf("%s holds the text", p)
		}
		return nil
	})
	if _, err := os.Stat(filepath.Join(dir, "deep", "er", "b.txt.age")); err != nil {
		t.Error(err)
	}

	// again: change one, delete one, add one
	v, _ = Open(dir, pw)
	work, err = v.Unlock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(work, "паспорт.txt")) != "secret one" || read(t, filepath.Join(work, "deep", "er", "b.txt")) != "secret two" {
		t.Error("unlocked contents differ")
	}
	if _, err := os.Stat(filepath.Join(work, "empty")); err != nil {
		t.Error("the empty folder is gone")
	}
	write(t, filepath.Join(work, "паспорт.txt"), "secret one, changed")
	os.RemoveAll(filepath.Join(work, "deep"))
	write(t, filepath.Join(work, "new.txt"), "secret three")
	ch, err = v.Lock(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ch.Changed, ",") != "паспорт.txt" || strings.Join(ch.Added, ",") != "new.txt" || strings.Join(ch.Removed, ",") != filepath.Join("deep", "er", "b.txt") {
		t.Errorf("%+v", ch)
	}
	if _, err := os.Stat(filepath.Join(dir, "deep")); err == nil {
		t.Error("the deleted folder is still in the vault")
	}
	// unchanged files are not rewritten
	before, _ := os.Stat(filepath.Join(dir, "new.txt.age"))
	work, _ = v.Unlock(ctx)
	ch, _ = v.Lock(ctx, work)
	after, _ := os.Stat(filepath.Join(dir, "new.txt.age"))
	if !ch.Empty() || !before.ModTime().Equal(after.ModTime()) {
		t.Errorf("rewrote: %+v", ch)
	}
}

// A vault left unlocked is found again, and its changes locked in.
func TestLeftOpen(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	dir := filepath.Join(t.TempDir(), "v")
	Create(dir, "a long password")
	v, _ := Open(dir, "a long password")
	work, err := v.Unlock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(work, "a.txt"), "made before a crash")
	v2, _ := Open(dir, "a long password")
	var lo *ErrLeftOpen
	if _, err := v2.Unlock(context.Background()); !errors.As(err, &lo) || lo.Work != work {
		t.Fatalf("%v", err)
	}
	if LeftOpen(dir) != work {
		t.Error("LeftOpen")
	}
	if ch, err := v2.Lock(context.Background(), work); err != nil || len(ch.Added) != 1 {
		t.Fatalf("%+v %v", ch, err)
	}
	if LeftOpen(dir) != "" {
		t.Error("still marked open")
	}
	work, err = v2.Unlock(context.Background())
	if err != nil || read(t, filepath.Join(work, "a.txt")) != "made before a crash" {
		t.Errorf("%v", err)
	}
}

// A failing lock keeps the working folder and the vault as they were.
func TestLockFailureKeepsWork(t *testing.T) {
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("root writes anywhere; Windows ignores a folder's read-only mode")
	}
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	dir := filepath.Join(t.TempDir(), "v")
	Create(dir, "a long password")
	v, _ := Open(dir, "a long password")
	work, _ := v.Unlock(context.Background())
	write(t, filepath.Join(work, "sub", "a.txt"), "keep me")
	os.MkdirAll(filepath.Join(dir, "sub"), 0o700)
	os.Chmod(filepath.Join(dir, "sub"), 0o500) // cannot write there
	defer os.Chmod(filepath.Join(dir, "sub"), 0o700)
	if _, err := v.Lock(context.Background(), work); err == nil {
		t.Fatal("no error")
	}
	if read(t, filepath.Join(work, "sub", "a.txt")) != "keep me" {
		t.Error("the working copy was lost")
	}
	if LeftOpen(dir) != work {
		t.Error("not marked open any more")
	}
}

func TestCreateRefusesFull(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "x"), "x")
	if err := Create(dir, "a long password"); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("%v", err)
	}
	if _, err := Open(dir, "a long password"); !errors.Is(err, ErrNotVault) {
		t.Errorf("%v", err)
	}
}
