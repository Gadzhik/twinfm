package undo

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ops"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "<none>"
	}
	return string(b)
}

// tree lists a folder's files with their contents
func tree(t *testing.T, root string) string {
	t.Helper()
	var out []string
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if fi.IsDir() {
			out = append(out, rel+"/")
		} else {
			out = append(out, rel+"="+read(p))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, " ")
}

// steps of a Copier run as the panels make them
func copyRecord(t *testing.T, move bool, items []string, dst string, conflict ops.Resolution) Record {
	t.Helper()
	fs := vfs.NewLocal()
	var its []ops.Item
	for _, p := range items {
		e, err := fs.Stat(vfs.FromOS(p))
		if err != nil {
			t.Fatal(err)
		}
		its = append(its, ops.Item{Path: vfs.FromOS(p), Entry: e})
	}
	kind := KindCopy
	if move {
		kind = KindMove
	}
	r := Record{Kind: kind, Items: len(items), Where: dst}
	c := &ops.Copier{Src: fs, Dst: fs, Move: move,
		OnConflict: func(string, vfs.Entry, vfs.Entry) ops.Resolution { return conflict },
		Log:        func(d ops.Done) { r.Steps = append(r.Steps, FromCopier(fs, d)) }}
	if err := c.Run(context.Background(), its, vfs.FromOS(dst), ""); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMoveBack(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	write(t, filepath.Join(src, "a.txt"), "a")
	write(t, filepath.Join(src, "dir", "b.txt"), "b")
	write(t, filepath.Join(dst, "dir", "c.txt"), "c") // a folder merged into
	before := tree(t, root)
	r := copyRecord(t, true, []string{filepath.Join(src, "a.txt"), filepath.Join(src, "dir")}, dst, ops.Overwrite)
	if tree(t, src) != "" {
		t.Fatalf("not moved: %s", tree(t, src))
	}
	res := Undo(context.Background(), r, nil)
	if len(res.Skipped) != 0 || len(res.Lost) != 0 {
		t.Errorf("%+v", res)
	}
	if got := tree(t, root); got != before {
		t.Errorf("after undo:\n%s\nbefore:\n%s", got, before)
	}
}

func TestMoveOverAFile(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	write(t, filepath.Join(src, "dir", "a.txt"), "new")
	write(t, filepath.Join(dst, "dir", "a.txt"), "old")
	r := copyRecord(t, true, []string{filepath.Join(src, "dir")}, dst, ops.Overwrite)
	if l := r.Lost(); len(l) != 1 || l[0] != filepath.Join(dst, "dir", "a.txt") {
		t.Fatalf("lost %v", l)
	}
	res := Undo(context.Background(), r, nil)
	// the moved file goes back; the one it wrote over cannot come back
	if read(filepath.Join(src, "dir", "a.txt")) != "new" || len(res.Lost) != 1 {
		t.Errorf("%+v %s", res, tree(t, root))
	}
	if _, err := os.Stat(filepath.Join(dst, "dir")); err != nil {
		t.Error("a folder that was there before was removed")
	}
}

func TestCopyBack(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	write(t, filepath.Join(src, "a.txt"), "a")
	write(t, filepath.Join(src, "dir", "b.txt"), "b")
	write(t, filepath.Join(src, "dir", "c.txt"), "c")
	write(t, filepath.Join(dst, "keep.txt"), "mine")
	before := tree(t, root)
	r := copyRecord(t, false, []string{filepath.Join(src, "a.txt"), filepath.Join(src, "dir")}, dst, ops.Overwrite)
	res := Undo(context.Background(), r, nil)
	if len(res.Skipped) != 0 || tree(t, root) != before {
		t.Errorf("%+v\n%s\n%s", res, tree(t, root), before)
	}

	// a copy changed since, and one whose original is gone, stay
	r = copyRecord(t, false, []string{filepath.Join(src, "dir")}, dst, ops.Overwrite)
	time.Sleep(10 * time.Millisecond)
	write(t, filepath.Join(dst, "dir", "b.txt"), "edited")
	os.Remove(filepath.Join(src, "dir", "c.txt"))
	res = Undo(context.Background(), r, nil)
	got := map[Reason]string{}
	for _, s := range res.Skipped {
		got[s.Reason] = filepath.Base(s.Path)
	}
	if got[Changed] != "b.txt" || got[NoOriginal] != "c.txt" || got[NotEmpty] != "dir" || len(res.Skipped) != 3 {
		t.Errorf("%+v", res.Skipped)
	}
	if tree(t, filepath.Join(dst, "dir")) != "b.txt=edited c.txt=c" {
		t.Error(tree(t, dst))
	}
}

func TestCopyOverAFile(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	write(t, filepath.Join(src, "a.txt"), "new")
	write(t, filepath.Join(dst, "a.txt"), "old")
	r := copyRecord(t, false, []string{filepath.Join(src, "a.txt")}, dst, ops.Overwrite)
	res := Undo(context.Background(), r, nil)
	// removing the copy would leave nothing in its place
	if read(filepath.Join(dst, "a.txt")) != "new" || len(res.Lost) != 1 {
		t.Errorf("%+v", res)
	}
	// keep both: the new name is taken back
	r = copyRecord(t, false, []string{filepath.Join(src, "a.txt")}, dst, ops.RenameNew)
	if _, err := os.Stat(filepath.Join(dst, "a (2).txt")); err != nil {
		t.Fatal(err)
	}
	if res := Undo(context.Background(), r, nil); res.Done != 1 || len(res.Lost) != 0 {
		t.Errorf("%+v", res)
	}
	if tree(t, dst) != "a.txt=new" {
		t.Error(tree(t, dst))
	}
}

func TestMoveBackOccupied(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	write(t, filepath.Join(src, "a.txt"), "a")
	os.MkdirAll(dst, 0o755)
	r := copyRecord(t, true, []string{filepath.Join(src, "a.txt")}, dst, ops.Overwrite)
	write(t, filepath.Join(src, "a.txt"), "another")
	res := Undo(context.Background(), r, nil)
	if len(res.Skipped) != 1 || res.Skipped[0].Reason != Occupied || read(filepath.Join(src, "a.txt")) != "another" || read(filepath.Join(dst, "a.txt")) != "a" {
		t.Errorf("%+v %s", res, tree(t, root))
	}
}

func TestRenamesBack(t *testing.T) {
	dir := t.TempDir()
	p := func(n string) string { return filepath.Join(dir, n) }
	write(t, p("a"), "A")
	write(t, p("b"), "B")
	write(t, p("c.txt"), "C")
	// a batch rename that swapped a and b, and c.txt → C.TXT
	os.Rename(p("a"), p("tmp"))
	os.Rename(p("b"), p("a"))
	os.Rename(p("tmp"), p("b"))
	os.Rename(p("c.txt"), p("C.TXT"))
	r := Record{Kind: KindBatch, Steps: []Step{{Op: Renamed, From: p("a"), To: p("b")}, {Op: Renamed, From: p("b"), To: p("a")}, {Op: Renamed, From: p("c.txt"), To: p("C.TXT")}}}
	res := Undo(context.Background(), r, nil)
	if res.Done != 3 || len(res.Skipped) != 0 {
		t.Errorf("%+v", res)
	}
	if got := tree(t, dir); got != "a=A b=B c.txt=C" {
		t.Error(got)
	}
	// renamed again by hand since: left, and nothing is lost
	os.Rename(p("a"), p("x"))
	os.Rename(p("b"), p("a"))
	write(t, p("b"), "new b")
	res = Undo(context.Background(), Record{Steps: []Step{{Op: Renamed, From: p("b"), To: p("a")}, {Op: Renamed, From: p("q"), To: p("x2")}}}, nil)
	reasons := []Reason{}
	for _, s := range res.Skipped {
		reasons = append(reasons, s.Reason)
	}
	if res.Done != 0 || len(reasons) != 2 || reasons[0] != Gone || reasons[1] != Occupied {
		t.Errorf("%+v", res)
	}
	if got := tree(t, dir); got != "a=B b=new b c.txt=C x=A" {
		t.Error(got)
	}
}

func TestMadeAndTrash(t *testing.T) {
	data, dir := t.TempDir(), t.TempDir()
	if runtime.GOOS == "windows" {
		t.Skip("the Recycle Bin there is the user's own")
	}
	t.Setenv("XDG_DATA_HOME", data) // never the real trash
	write(t, filepath.Join(dir, "a.txt"), "a")
	tr, err := platform.TrashItem(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Skip("no trash here:", err)
	}
	os.MkdirAll(filepath.Join(dir, "n1", "n2"), 0o755)
	r := Record{Kind: KindTrash, Steps: []Step{{Op: Trashed, From: tr.Original, Trash: tr}}}
	if res := Undo(context.Background(), r, nil); res.Done != 1 || read(filepath.Join(dir, "a.txt")) != "a" {
		t.Errorf("%+v", res)
	}
	if res := Undo(context.Background(), r, nil); len(res.Skipped) != 1 || res.Skipped[0].Reason != Occupied {
		t.Errorf("twice: %+v", res)
	}
	m := Record{Kind: KindMkdir, Steps: []Step{{Op: Made, To: filepath.Join(dir, "n1")}, {Op: Made, To: filepath.Join(dir, "n1", "n2")}}}
	if res := Undo(context.Background(), m, nil); res.Done != 2 {
		t.Errorf("%+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "n1")); !os.IsNotExist(err) {
		t.Error("the new folders stay")
	}
}

func TestJournal(t *testing.T) {
	var j Journal
	j.Add(Record{Kind: KindCopy}) // changed nothing: not kept
	if j.Len() != 0 {
		t.Error("an empty record kept")
	}
	for i := range Max + 5 {
		j.Add(Record{Kind: KindRename, Items: i, Steps: []Step{{Op: Renamed}}})
	}
	if j.Len() != Max {
		t.Error(j.Len())
	}
	if r, _ := j.Last(); r.Items != Max+4 {
		t.Error(r.Items)
	}
	r, _ := j.Take()
	if r2, _ := j.Last(); r.Items != Max+4 || r2.Items != Max+3 || j.Len() != Max-1 {
		t.Error(r.Items, r2.Items)
	}
}
