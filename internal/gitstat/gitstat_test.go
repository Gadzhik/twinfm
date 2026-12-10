package gitstat

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStatus(t *testing.T) {
	if !Available() {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1") // e.g. core.autocrlf on Windows runners
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	ctx := context.Background()
	dir := t.TempDir()
	if s, err := Read(ctx, dir); s != nil || err != nil {
		t.Fatalf("outside a repo: %v %v", s, err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	write(t, filepath.Join(dir, "a.txt"), "one\n")
	write(t, filepath.Join(dir, "src", "b.go"), "package b\n")
	write(t, filepath.Join(dir, ".gitignore"), "build/\n*.log\n")
	// before the first commit: stage and unstage still work
	if err := Stage(ctx, dir, filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := Unstage(ctx, dir, filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")

	write(t, filepath.Join(dir, "a.txt"), "two\n")
	write(t, filepath.Join(dir, "src", "new.go"), "package b\n")
	write(t, filepath.Join(dir, "build", "out.bin"), "x")
	write(t, filepath.Join(dir, "src", "debug.log"), "x")
	write(t, filepath.Join(dir, "докум", "файл.txt"), "x")

	s, err := Read(ctx, filepath.Join(dir, "src"))
	if err != nil || s == nil {
		t.Fatal(err)
	}
	if s.Branch != "main" || len(s.Head) != 7 || s.Changed != 3 {
		t.Fatalf("branch %q head %q changed %d: %v", s.Branch, s.Head, s.Changed, s.Files)
	}
	top := s.For(dir)
	want := map[string]State{"a.txt": Modified, "src": Untracked, "build": Ignored, "докум": Untracked}
	for k, v := range want {
		if top[k] != v {
			t.Errorf("%s: %v, want %v (%v)", k, top[k], v, top)
		}
	}
	if _, ok := top[".gitignore"]; ok {
		t.Error("clean file listed")
	}
	src := s.For(filepath.Join(dir, "src"))
	if src["new.go"] != Untracked || src["debug.log"] != Ignored || Lookup(src, "b.go") != Clean {
		t.Errorf("src: %v", src)
	}
	if Lookup(s.For(filepath.Join(dir, "build")), "out.bin") != Ignored {
		t.Error("inside an ignored folder")
	}

	if err := Stage(ctx, dir, filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	s, _ = Read(ctx, dir)
	if s.For(dir)["a.txt"] != Staged {
		t.Fatalf("staged: %v", s.Files)
	}
	if f, _ := StagedFiles(ctx, dir); len(f) != 1 || f[0] != "a.txt" {
		t.Fatalf("staged files %v", f)
	}
	old, ok, err := Show(ctx, dir, "HEAD", filepath.Join(dir, "a.txt"))
	if err != nil || !ok || string(old) != "one\n" {
		t.Fatalf("show %q %v %v", old, ok, err)
	}
	if _, ok, _ := Show(ctx, dir, "HEAD", filepath.Join(dir, "src", "new.go")); ok {
		t.Fatal("new file found at HEAD")
	}
	sum, err := Commit(ctx, dir, "change a")
	if err != nil || len(sum) < 9 || sum[8:] != "change a" {
		t.Fatalf("commit %q %v", sum, err)
	}
	write(t, filepath.Join(dir, "a.txt"), "three\n")
	if err := Discard(ctx, dir, filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "two\n" {
		t.Fatalf("discard: %q", b)
	}
}
