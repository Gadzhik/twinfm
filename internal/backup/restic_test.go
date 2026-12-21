package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// resticBin is restic from TWINFM_RESTIC or PATH; the tests need it.
func resticBin(t *testing.T) string {
	if b := os.Getenv("TWINFM_RESTIC"); b != "" {
		return b
	}
	if b := Find(); b != "" {
		return b
	}
	t.Skip("restic is not installed")
	return ""
}

func run(t *testing.T, r *Restic, args ...string) {
	t.Helper()
	c, err := r.cmd(context.Background(), args...)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("restic %v: %v %s", args, err, out)
	}
}

func TestRestic(t *testing.T) {
	bin := resticBin(t)
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "sub"), 0o755)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("first"), 0o644)
	os.WriteFile(filepath.Join(src, "sub", "б файл.txt"), []byte("привет"), 0o644)
	big := make([]byte, 3<<20)
	rand.Read(big)
	os.WriteFile(filepath.Join(src, "big.bin"), big, 0o644)
	os.Symlink("a.txt", filepath.Join(src, "link"))
	r := &Restic{Bin: bin, Repo: filepath.Join(t.TempDir(), "repo"), Password: "test password 1"}
	run(t, r, "init")
	run(t, r, "backup", src)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("second"), 0o644)
	time.Sleep(10 * time.Millisecond)
	run(t, r, "backup", "--tag", "later", src)

	ctx := context.Background()
	ss, err := r.Snapshots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 2 || len(ss[0].Tags) != 1 || ss[0].Tags[0] != "later" || !ss[0].Time.After(ss[1].Time) {
		t.Fatalf("%+v", ss)
	}
	// the older snapshot has the first a.txt
	f, err := r.Open(ctx, ss[1])
	if err != nil {
		t.Fatal(err)
	}
	start := f.Start()
	if start != vfs.FromOS(src) {
		t.Errorf("start %q, want %q", start, vfs.FromOS(src))
	}
	es, err := f.List(start)
	if err != nil || len(es) != 4 {
		t.Fatalf("%v %+v", err, es)
	}
	read := func(p string) string {
		rc, err := f.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if s := read(start + "/a.txt"); s != "first" {
		t.Errorf("a.txt %q", s)
	}
	if s := read(start + "/sub/б файл.txt"); s != "привет" {
		t.Errorf("б файл %q", s)
	}
	if s := read(start + "/big.bin"); !bytes.Equal([]byte(s), big) {
		t.Error("big.bin differs")
	}
	if e, err := f.Stat(start + "/link"); err != nil || !e.IsLink {
		t.Errorf("link %+v %v", e, err)
	}
	if e, err := f.Stat(start + "/big.bin"); err != nil || e.Size != 3<<20 {
		t.Errorf("size %+v %v", e, err)
	}
	// closing a file read only in part does not hang
	rc, _ := f.Open(start + "/big.bin")
	rc.Read(make([]byte, 10))
	done := make(chan struct{})
	go func() { rc.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close hung")
	}
	if _, err := f.Stat(start + "/nothing"); err == nil {
		t.Error("a missing file found")
	}
	if f.Remove(start+"/a.txt") != vfs.ErrReadOnly || f.Mkdir(start+"/x") != vfs.ErrReadOnly {
		t.Error("writable")
	}

	bad := &Restic{Bin: bin, Repo: r.Repo, Password: "wrong"}
	if _, err := bad.Snapshots(ctx); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong password: %v", err)
	}
	none := &Restic{Bin: bin, Repo: filepath.Join(t.TempDir(), "none"), Password: "x"}
	if _, err := none.Snapshots(ctx); !errors.Is(err, ErrNoRepo) {
		t.Errorf("no repository: %v", err)
	}
	// the user's own RESTIC_ settings do not leak in
	t.Setenv("RESTIC_PASSWORD", "wrong")
	t.Setenv("RESTIC_REPOSITORY", "/nonexistent")
	if _, err := r.Snapshots(ctx); err != nil {
		t.Errorf("with the user's env: %v", err)
	}
}

func TestNoRestic(t *testing.T) {
	r := &Restic{Bin: filepath.Join(t.TempDir(), "no-such-restic"), Repo: "x", Password: "x"}
	_, err := r.Snapshots(context.Background())
	var ee *exec.Error
	if err == nil || (!errors.As(err, &ee) && !errors.Is(err, os.ErrNotExist)) {
		t.Errorf("%v", err)
	}
}

// A folder copied out of a snapshot with the panels' copier: files keep
// their mode, a link is read as its target (restic dumps only files).
func TestCopyOut(t *testing.T) {
	bin := resticBin(t)
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "sub"), 0o755)
	os.WriteFile(filepath.Join(src, "a -> b.txt"), []byte("first"), 0o644) // " -> " in a name
	os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("b"), 0o600)
	os.Symlink("a -> b.txt", filepath.Join(src, "link"))
	os.Symlink("../a -> b.txt", filepath.Join(src, "sub", "up"))
	r := &Restic{Bin: bin, Repo: filepath.Join(t.TempDir(), "repo"), Password: "pw"}
	run(t, r, "init")
	run(t, r, "backup", src)
	ss, _ := r.Snapshots(context.Background())
	f, err := r.Open(context.Background(), ss[0])
	if err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	c := &ops.Copier{Src: f, Dst: vfs.NewLocal(), Progress: &ops.Progress{}}
	e, _ := f.Stat(f.Start())
	if err := c.Run(context.Background(), []ops.Item{{Path: f.Start(), Entry: e}}, vfs.FromOS(dst), ""); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dst, filepath.Base(src))
	for p, want := range map[string]string{"a -> b.txt": "first", "link": "first", "sub/b.txt": "b", "sub/up": "first"} {
		if b, err := os.ReadFile(filepath.Join(out, p)); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", p, b, err)
		}
	}
	if info, err := os.Stat(filepath.Join(out, "sub", "b.txt")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v %v", info, err)
	}
}
