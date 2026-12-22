package gitstat

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestHistoryAndBranches(t *testing.T) {
	if !Available() {
		t.Skip("no git")
	}
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "Ann",
		"GIT_AUTHOR_EMAIL": "a@example.com", "GIT_COMMITTER_NAME": "Ann", "GIT_COMMITTER_EMAIL": "a@example.com"} {
		t.Setenv(k, v)
	}
	ctx := context.Background()
	remote := t.TempDir()
	git(t, remote, "init", "-q", "--bare", "-b", "main")
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "remote", "add", "origin", remote)
	if cs, err := Log(ctx, dir, dir, 10); err != nil || len(cs) != 0 {
		t.Fatalf("log before the first commit: %v %v", cs, err)
	}
	write(t, filepath.Join(dir, "old.txt"), "v1\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "first")
	git(t, dir, "mv", "old.txt", "new.txt")
	git(t, dir, "commit", "-q", "-m", "rename")
	write(t, filepath.Join(dir, "new.txt"), "v2\n")
	git(t, dir, "commit", "-qam", "second")

	cs, err := Log(ctx, dir, filepath.Join(dir, "new.txt"), 10)
	if err != nil || len(cs) != 3 || cs[0].Subject != "second" || cs[2].Subject != "first" || cs[0].Author != "t" || cs[0].Date.IsZero() {
		t.Fatalf("log %+v %v", cs, err)
	}
	if p := PathAt(ctx, dir, cs[2].Hash, filepath.Join(dir, "new.txt")); p != "old.txt" {
		t.Fatalf("path at first: %q", p)
	}
	if b, ok := ShowRel(ctx, dir, cs[2].Hash, "old.txt"); !ok || string(b) != "v1\n" {
		t.Fatalf("show %q", b)
	}
	if txt, err := CommitText(ctx, dir, cs[0].Hash); err != nil || !strings.Contains(txt, "second") || !strings.Contains(txt, "new.txt") {
		t.Fatalf("commit text %q %v", txt, err)
	}
	// push sets the upstream; a new branch; switching back
	if _, err := Push(ctx, dir); err != nil {
		t.Fatal(err)
	}
	s, _ := Read(ctx, dir)
	if s.Ahead != 0 {
		t.Errorf("ahead after push: %d", s.Ahead)
	}
	if err := NewBranch(ctx, dir, "feature"); err != nil {
		t.Fatal(err)
	}
	bs, cur, err := Branches(ctx, dir)
	if err != nil || cur != "feature" || len(bs) != 2 {
		t.Fatalf("branches %v %q %v", bs, cur, err)
	}
	if _, err := Push(ctx, dir); err != nil { // first push of a new branch
		t.Fatal(err)
	}
	if err := Switch(ctx, dir, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := Pull(ctx, dir); err != nil {
		t.Fatal(err)
	}
	// a clone that is behind pulls the new commit
	clone := t.TempDir()
	git(t, clone, "clone", "-q", remote, ".")
	write(t, filepath.Join(dir, "new.txt"), "v3\n")
	git(t, dir, "commit", "-qam", "third")
	if _, err := Push(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Pull(ctx, clone); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(clone, "new.txt")); string(b) != "v3\n" {
		t.Fatalf("pulled %q", b)
	}
}

func TestIdentity(t *testing.T) {
	if !Available() {
		t.Skip("no git")
	}
	global := filepath.Join(t.TempDir(), "gitconfig") // never the real ~/.gitconfig
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// no guessing from the user and host names
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.useConfigOnly")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	ctx := context.Background()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	if HasIdentity(ctx, dir) {
		t.Fatal("identity without any config")
	}
	if err := SetIdentity(ctx, dir, "Ann", "a@example.com", false); err != nil {
		t.Fatal(err)
	}
	if !HasIdentity(ctx, dir) {
		t.Fatal("no identity after setting it in the repository")
	}
	if _, err := os.Stat(global); err == nil {
		t.Fatal("a local identity was written to the global config")
	}
	other := t.TempDir()
	git(t, other, "init", "-q", "-b", "main")
	if HasIdentity(ctx, other) {
		t.Fatal("the local identity leaked into another repository")
	}
	if err := SetIdentity(ctx, other, "Ann", "a@example.com", true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(global); !strings.Contains(string(b), "a@example.com") {
		t.Fatalf("global config: %q", b)
	}
	write(t, filepath.Join(other, "f.txt"), "x\n")
	if err := StageAll(ctx, other); err != nil {
		t.Fatal(err)
	}
	if sum, err := Commit(ctx, other, "first"); err != nil || !strings.HasSuffix(sum, "first") {
		t.Fatalf("commit: %q %v", sum, err)
	}
}

func TestCommitDiff(t *testing.T) {
	if !Available() {
		t.Skip("no git")
	}
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "t",
		"GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
	ctx := context.Background()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, filepath.Join(dir, "a.txt"), "one\n")
	// before the first commit: everything is new
	d, err := CommitDiff(ctx, dir, true)
	if err != nil || !strings.Contains(d, "+one") || !strings.Contains(d, "a.txt") {
		t.Fatalf("first: %q %v", d, err)
	}
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "Add a")
	write(t, filepath.Join(dir, "a.txt"), "two\n")
	write(t, filepath.Join(dir, "new.txt"), "fresh\n")
	if d, _ := CommitDiff(ctx, dir, false); d != "" {
		t.Fatalf("nothing staged, got %q", d)
	}
	d, _ = CommitDiff(ctx, dir, true)
	if !strings.Contains(d, "-one") || !strings.Contains(d, "+two") || !strings.Contains(d, "+fresh") {
		t.Fatalf("all: %q", d)
	}
	git(t, dir, "add", "a.txt")
	d, _ = CommitDiff(ctx, dir, false)
	if !strings.Contains(d, "+two") || strings.Contains(d, "fresh") {
		t.Fatalf("staged: %q", d)
	}
	if s := RecentSubjects(ctx, dir, 5); len(s) != 1 || s[0] != "Add a" {
		t.Fatalf("subjects %q", s)
	}
}

// Root starts git only under a .git, and there, not in the folder asked
// about (Windows will not delete a folder a process works in)
func TestRootWithoutGit(t *testing.T) {
	if !Available() {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	ctx := context.Background()
	plain := t.TempDir()
	write(t, filepath.Join(plain, "deep", "x.txt"), "x")
	if dotGitAbove(filepath.Join(plain, "deep")) != "" && Root(ctx, filepath.Join(plain, "deep")) != "" {
		t.Skip("the temporary folder is inside a repository")
	}
	if r := Root(ctx, filepath.Join(plain, "deep")); r != "" {
		t.Fatal("outside a repository:", r)
	}
	repo := t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	write(t, filepath.Join(repo, "src", "pkg", "a.go"), "package a\n")
	sub := filepath.Join(repo, "src", "pkg")
	if dotGitAbove(sub) != repo {
		t.Fatal("found", dotGitAbove(sub))
	}
	same := func(a, b string) bool {
		x, _ := filepath.EvalSymlinks(a)
		y, _ := filepath.EvalSymlinks(b)
		return strings.EqualFold(filepath.Clean(x), filepath.Clean(y))
	}
	if r := Root(ctx, sub); !same(r, repo) {
		t.Fatalf("root %q, want %q", r, repo)
	}
	if err := os.RemoveAll(sub); err != nil { // nothing works in it any more
		t.Fatal(err)
	}
	// a .git file (a worktree or a submodule) counts too
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, repo, "worktree", "add", "-q", wt)
	if r := Root(ctx, wt); !same(r, wt) {
		t.Fatalf("worktree root %q, want %q", r, wt)
	}
}
