package gitstat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStash(t *testing.T) {
	gitEnv(t)
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	ctx := context.Background()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, filepath.Join(dir, "a.txt"), "one\n")
	commitAs(t, dir, "ann", "2026-01-02T10:00:00Z", "Start")

	if err := StashPush(ctx, dir, "", false); err != ErrNothingToStash {
		t.Fatalf("clean tree: %v", err)
	}
	write(t, filepath.Join(dir, "a.txt"), "two\n")
	write(t, filepath.Join(dir, "new.txt"), "fresh\n")
	if err := StashPush(ctx, dir, "half-done login", true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "one\n" {
		t.Fatalf("tree not clean: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); err == nil {
		t.Fatal("untracked file stayed")
	}
	list, err := Stashes(ctx, dir)
	if err != nil || len(list) != 1 || list[0].Ref != "stash@{0}" || !strings.Contains(list[0].Subject, "half-done login") || list[0].Date.IsZero() {
		t.Fatalf("%+v %v", list, err)
	}
	p, err := StashPatch(ctx, dir, "stash@{0}")
	if err != nil || !strings.Contains(p, "+two") || !strings.Contains(p, "+fresh") {
		t.Fatalf("patch %q %v", p, err)
	}
	if err := StashDo(ctx, dir, "apply", "stash@{0}"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "new.txt")); string(b) != "fresh\n" {
		t.Fatal("apply did not bring the untracked file back")
	}
	if list, _ := Stashes(ctx, dir); len(list) != 1 {
		t.Fatal("apply removed the stash")
	}
	if err := StashDo(ctx, dir, "drop", "stash@{0}"); err != nil {
		t.Fatal(err)
	}
	if list, _ := Stashes(ctx, dir); len(list) != 0 {
		t.Fatal("drop kept the stash")
	}
	if err := StashDo(ctx, dir, "clear", ""); err == nil {
		t.Fatal("unknown verb accepted")
	}
}
