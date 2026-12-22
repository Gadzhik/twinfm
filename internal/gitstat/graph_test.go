package gitstat

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func ge(h string, parents ...string) GraphEntry {
	return GraphEntry{LogEntry: LogEntry{Hash: h}, Parents: parents}
}

// A branch off a, merged back in m:
//
//	m      (col 0)  parents b, c
//	c      (col 1)  parent a
//	b      (col 0)  parent a
//	a      (col 0)
func TestLayoutMerge(t *testing.T) {
	es := []GraphEntry{ge("m", "b", "c"), ge("c", "a"), ge("b", "a"), ge("a")}
	Layout(es)
	cols := []int{es[0].Col, es[1].Col, es[2].Col, es[3].Col}
	if !slices.Equal(cols, []int{0, 1, 0, 0}) {
		t.Fatalf("columns %v", cols)
	}
	has := func(e GraphEntry, l Line) bool { return slices.Contains(e.Lines, l) }
	if !has(es[0], Line{0, 0, false}) || !has(es[0], Line{0, 1, false}) || len(es[0].Lines) != 2 {
		t.Errorf("merge row: %v", es[0].Lines)
	}
	if !has(es[1], Line{0, 0, true}) || !has(es[1], Line{1, 1, true}) || !has(es[1], Line{1, 1, false}) || !has(es[1], Line{0, 0, false}) || len(es[1].Lines) != 4 {
		t.Errorf("side commit: %v", es[1].Lines)
	}
	// b: lane 0 goes into b and on to a; c's lane 1, waiting for a too,
	// comes over to lane 0
	if !has(es[2], Line{0, 0, true}) || !has(es[2], Line{1, 1, true}) || !has(es[2], Line{0, 0, false}) || !has(es[2], Line{1, 0, false}) || len(es[2].Lines) != 4 {
		t.Errorf("b: %v", es[2].Lines)
	}
	if es[3].Width != 1 || !has(es[3], Line{0, 0, true}) || len(es[3].Lines) != 1 {
		t.Errorf("root: %+v", es[3])
	}
}

// Two branch tips over a common commit, and a commit with no child in the
// list: each tip gets a lane, they join at the common commit.
func TestLayoutTwoTips(t *testing.T) {
	es := []GraphEntry{ge("x", "base"), ge("y", "base"), ge("base")}
	Layout(es)
	if es[0].Col != 0 || es[1].Col != 1 || es[2].Col != 0 {
		t.Fatalf("columns %d %d %d", es[0].Col, es[1].Col, es[2].Col)
	}
	if slices.Contains(es[0].Lines, Line{0, 0, true}) {
		t.Error("a tip has a line from above")
	}
	// y's parent is already waited for in lane 0: its line goes there
	if !slices.Contains(es[1].Lines, Line{1, 0, false}) || !slices.Contains(es[1].Lines, Line{0, 0, true}) {
		t.Errorf("y: %v", es[1].Lines)
	}
	if es[2].Width != 1 {
		t.Errorf("base width %d", es[2].Width)
	}
}

// The columns match git log --graph's on a repository with a merged
// branch and one that is not merged.
func TestGraphLikeGit(t *testing.T) {
	gitEnv(t)
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	f := filepath.Join(dir, "f.txt")
	n := 0
	commit := func(msg string) {
		n++
		write(t, f, msg)
		commitAs(t, dir, "ann", fmt.Sprintf("2026-01-%02dT10:00:00Z", n), msg)
	}
	commit("c1")
	git(t, dir, "branch", "side")
	commit("c2")
	git(t, dir, "checkout", "-q", "-b", "feat")
	commit("f1")
	commit("f2")
	git(t, dir, "checkout", "-q", "main")
	commit("c3")
	git(t, dir, "merge", "-q", "--no-ff", "-s", "ours", "-m", "merge feat", "feat")
	git(t, dir, "checkout", "-q", "side")
	commit("s1")
	git(t, dir, "checkout", "-q", "main")
	es, err := Graph(context.Background(), dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "log", "--all", "--topo-order", "--graph", "--format=%h")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{}
	for _, l := range strings.Split(string(out), "\n") {
		if i := strings.Index(l, "*"); i >= 0 {
			// the hash is the last field: lines of other branches may follow the *
			f := strings.Fields(l)
			want[f[len(f)-1]] = i / 2
		}
	}
	if len(es) != 7 || len(want) != 7 {
		t.Fatalf("%d commits, git shows %d:\n%s", len(es), len(want), out)
	}
	for _, e := range es {
		if want[e.Short] != e.Col {
			t.Errorf("%s %q: column %d, git's %d\n%s", e.Short, e.Subject, e.Col, want[e.Short], out)
		}
	}
	if !slices.Contains(es[0].Refs, "HEAD -> main") && !slices.ContainsFunc(es, func(e GraphEntry) bool { return slices.Contains(e.Refs, "HEAD -> main") }) {
		t.Error("no HEAD -> main ref")
	}
}
