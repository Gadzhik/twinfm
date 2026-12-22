package chronicle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func open(t *testing.T, root string) *Recorder {
	t.Helper()
	r, err := Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if err := r.SetRoots([]string{root}, DefaultExclude); err != nil {
		t.Fatal(err)
	}
	return r
}

// lines gives "kind rel[<-from]" of the events, sorted
func lines(t *testing.T, r *Recorder, root string) []string {
	t.Helper()
	evs, err := r.Query(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range evs {
		rel, _ := filepath.Rel(root, e.Path)
		s := string(e.Kind) + " " + filepath.ToSlash(rel)
		if e.From != "" {
			f, _ := filepath.Rel(root, e.From)
			s += "<-" + filepath.ToSlash(f)
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "keep.txt"), "same")
	put(t, filepath.Join(root, "edit.txt"), "one")
	put(t, filepath.Join(root, "gone.txt"), "bye")
	put(t, filepath.Join(root, "old", "a.txt"), "aaa")
	put(t, filepath.Join(root, "old", "b.txt"), "bbb")
	put(t, filepath.Join(root, "trash", "x", "y.txt"), "y")
	put(t, filepath.Join(root, "rename me.pdf"), "pdf data")
	put(t, filepath.Join(root, "node_modules", "lib.js"), "x")
	r := open(t, root)
	ctx := context.Background()
	if n, err := r.Scan(ctx); err != nil || n != 0 {
		t.Fatal("the first look records nothing:", n, err)
	}
	if r.Status().Files < 9 {
		t.Fatal(r.Status())
	}
	time.Sleep(20 * time.Millisecond)
	put(t, filepath.Join(root, "edit.txt"), "one two")
	os.Remove(filepath.Join(root, "gone.txt"))
	os.RemoveAll(filepath.Join(root, "trash"))
	os.Rename(filepath.Join(root, "old"), filepath.Join(root, "new"))
	os.Rename(filepath.Join(root, "rename me.pdf"), filepath.Join(root, "new", "renamed.pdf"))
	put(t, filepath.Join(root, "fresh.txt"), "new")
	put(t, filepath.Join(root, "node_modules", "other.js"), "noise")
	var before []string // the state the moves are judged by
	if rows, err := r.db.Query(`SELECT path, ino, size, dir FROM state ORDER BY path`); err == nil {
		for rows.Next() {
			var p string
			var ino, size int64
			var dir bool
			rows.Scan(&p, &ino, &size, &dir)
			before = append(before, fmt.Sprintf("%s ino=%d size=%d dir=%v", strings.TrimPrefix(p, root), ino, size, dir))
		}
		rows.Close()
	}
	if _, err := r.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	got := lines(t, r, root)
	want := []string{
		"changed edit.txt",
		"created fresh.txt",
		"deleted gone.txt",
		"deleted trash", // its contents are not told one by one
		"moved new/renamed.pdf<-rename me.pdf",
		"moved new<-old", // nor what moved with a folder
	}
	if runtime.GOOS == "windows" { // no inodes: a file moved under its own name is seen (by size and time), a renamed one or a folder is not
		want = []string{"changed edit.txt", "created fresh.txt", "created new", "created new/renamed.pdf",
			"deleted gone.txt", "deleted old", "deleted rename me.pdf", "deleted trash",
			"moved new/a.txt<-old/a.txt", "moved new/b.txt<-old/b.txt"}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		// what the moves were judged by
		for _, l := range before {
			t.Log("before:", l)
		}
		for _, p := range []string{"new", "new/a.txt", "new/renamed.pdf", "fresh.txt"} {
			if fi, err := os.Lstat(filepath.Join(root, p)); err == nil {
				t.Logf("now %s ino=%d", p, inode(fi))
			}
		}
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// a change found by a look has the file's own time; a deletion, the two looks
	evs, _ := r.Query(Filter{})
	for _, e := range evs {
		switch e.Kind {
		case Changed:
			fi, _ := os.Stat(filepath.Join(root, "edit.txt"))
			if !e.Time.Equal(fi.ModTime()) || !e.After.IsZero() {
				t.Error("changed: not the file's time", e)
			}
		case Deleted:
			if e.After.IsZero() || !e.After.Before(e.Time) {
				t.Error("deleted: no period", e)
			}
		}
	}
	// nothing more the next time
	if n, _ := r.Scan(ctx); n != 0 {
		t.Fatal("found again:", lines(t, r, root))
	}
}

func TestQuery(t *testing.T) {
	root := t.TempDir()
	r := open(t, root)
	r.Scan(context.Background())
	put(t, filepath.Join(root, "Report.PDF"), "x")
	put(t, filepath.Join(root, "docs", "notes.txt"), "x")
	r.Scan(context.Background())
	if evs, _ := r.Query(Filter{Text: "*.pdf"}); len(evs) != 1 {
		t.Fatal("pattern", evs)
	}
	if evs, _ := r.Query(Filter{Text: "NOTES"}); len(evs) != 1 {
		t.Fatal("text", evs)
	}
	if evs, _ := r.Query(Filter{Under: filepath.Join(root, "docs")}); len(evs) != 1 {
		t.Fatal("under", evs)
	}
	if evs, _ := r.Query(Filter{Kinds: []Kind{Deleted}}); len(evs) != 0 {
		t.Fatal("kinds", evs)
	}
	if evs, _ := r.Query(Filter{From: time.Now().Add(time.Hour)}); len(evs) != 0 {
		t.Fatal("period", evs)
	}
	r.Forget()
	if evs, _ := r.Query(Filter{}); len(evs) != 0 {
		t.Fatal("forget")
	}
	// a folder no longer watched loses its state
	r.SetRoots(nil, nil)
	if r.Status().Files != 0 {
		t.Fatal(r.Status())
	}
}

func TestDiffSameNameElsewhere(t *testing.T) {
	// no inodes (Windows): an empty file is never taken for a moved one
	old := map[string]rec{"/a/x.txt": {size: 0, mtime: 5}}
	now := map[string]rec{"/b/x.txt": {size: 0, mtime: 5}}
	evs := diff(old, now, time.Unix(0, 1), time.Unix(0, 10))
	if len(evs) != 2 {
		t.Fatal(evs)
	}
	// a folder with a differently cased name is another path (Linux)
	old = map[string]rec{"/r/Foo": {dir: true, ino: 1}, "/r/Foo/a": {ino: 2, size: 1}, "/r/foo2": {dir: true, ino: 3}}
	now = map[string]rec{"/r/Foo": {dir: true, ino: 1}, "/r/Foo/a": {ino: 2, size: 1}}
	evs = diff(old, now, time.Unix(0, 1), time.Unix(0, 10))
	if len(evs) != 1 || evs[0].Path != "/r/foo2" || evs[0].Kind != Deleted {
		t.Fatal(evs)
	}
}

func TestLive(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("no live watch here")
	}
	old := settle
	settle = 200 * time.Millisecond
	defer func() { settle = old }()
	root := t.TempDir()
	put(t, filepath.Join(root, "doc.txt"), "v1")
	put(t, filepath.Join(root, "move.txt"), "mm")
	r := open(t, root)
	r.Scan(context.Background())
	if err := r.StartLive(); err != nil {
		t.Fatal(err)
	}
	if !r.Status().Live {
		t.Fatal("not live")
	}
	// several writes: one change
	for i := 0; i < 5; i++ {
		f, _ := os.OpenFile(filepath.Join(root, "doc.txt"), os.O_APPEND|os.O_WRONLY, 0)
		f.WriteString("more ")
		f.Close()
		time.Sleep(10 * time.Millisecond)
	}
	put(t, filepath.Join(root, "made.txt"), "written right after creating")
	os.MkdirAll(filepath.Join(root, "unpacked", "inner"), 0o755)
	put(t, filepath.Join(root, "unpacked", "inner", "f.txt"), "f")
	os.Rename(filepath.Join(root, "move.txt"), filepath.Join(root, "moved.txt"))
	os.Remove(filepath.Join(root, "doc.txt"))
	put(t, filepath.Join(root, "node_modules", "x.js"), "noise")

	want := []string{"changed doc.txt", "created made.txt", "created unpacked", "created unpacked/inner", "created unpacked/inner/f.txt", "deleted doc.txt", "moved moved.txt<-move.txt"}
	if runtime.GOOS == "windows" {
		want = append(want[:len(want)-1], "moved moved.txt<-move.txt")
	}
	deadline := time.Now().Add(5 * time.Second)
	var got []string
	for time.Now().Before(deadline) {
		got = lines(t, r, root)
		if strings.Join(got, "\n") == strings.Join(want, "\n") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	evs, _ := r.Query(Filter{})
	for _, e := range evs {
		if !e.Live || !e.After.IsZero() {
			t.Error("not live:", e)
		}
	}
	// a look afterwards finds nothing more: the state was kept up live
	r.StopLive()
	if n, _ := r.Scan(context.Background()); n != 0 {
		t.Fatal("found again by the look:", lines(t, r, root))
	}
}

// an editor that saves by writing a new file and renaming it over the old
func TestLiveSaveByRename(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip()
	}
	old := settle
	settle = 200 * time.Millisecond
	defer func() { settle = old }()
	root := t.TempDir()
	put(t, filepath.Join(root, "a.txt"), "v1")
	r := open(t, root)
	r.Scan(context.Background())
	r.StartLive()
	put(t, filepath.Join(root, ".a.txt.swp"), "v2 longer")
	os.Rename(filepath.Join(root, ".a.txt.swp"), filepath.Join(root, "a.txt"))
	time.Sleep(time.Second)
	got := strings.Join(lines(t, r, root), ",")
	if strings.Contains(got, "deleted a.txt") {
		t.Fatal("a save was told as a deletion:", got)
	}
}

func TestPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the profile's permissions keep it")
	}
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "j.db")
	r, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.SetRoots([]string{root}, nil)
	r.Scan(context.Background())
	for _, x := range []string{db, db + "-wal", db + "-shm"} {
		fi, err := os.Stat(x)
		if err != nil {
			continue
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: %v", filepath.Base(x), fi.Mode().Perm())
		}
	}
}

// the journal kept inside a folder watched does not record itself
func TestOwnFiles(t *testing.T) {
	old := settle
	settle = 100 * time.Millisecond
	defer func() { settle = old }()
	root := t.TempDir()
	store := filepath.Join(root, "store")
	put(t, filepath.Join(store, "blob"), "x")
	r, err := Open(filepath.Join(root, ".config", "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Ignore(store)
	r.SetRoots([]string{root}, nil)
	r.Scan(context.Background())
	live := r.StartLive() == nil
	put(t, filepath.Join(store, "blob2"), "y")
	put(t, filepath.Join(root, "real.txt"), "z")
	time.Sleep(time.Second)
	r.Scan(context.Background())
	got := lines(t, r, root)
	if strings.Join(got, ",") != "created real.txt" {
		t.Fatal("live", live, got)
	}
}

// A new file given the inode of a deleted one (ext4 does that) is not a
// move; a moved file, same inode, size and time, is.
func TestReusedInode(t *testing.T) {
	t0, t1 := time.Unix(100, 0), time.Unix(200, 0)
	old := map[string]rec{
		"/r/gone.txt": {size: 3, mtime: t0.UnixNano(), ino: 7},
		"/r/a.pdf":    {size: 8, mtime: t0.UnixNano(), ino: 9},
	}
	now := map[string]rec{
		"/r/fresh.txt": {size: 3, mtime: t1.UnixNano(), ino: 7}, // new, the old inode
		"/r/b.pdf":     {size: 8, mtime: t0.UnixNano(), ino: 9}, // renamed
	}
	var got []string
	for _, e := range diff(old, now, t0, t1) {
		got = append(got, string(e.Kind)+" "+e.Path+"<-"+e.From)
	}
	sort.Strings(got)
	want := "created /r/fresh.txt<-|deleted /r/gone.txt<-|moved /r/b.pdf<-/r/a.pdf"
	if strings.Join(got, "|") != want {
		t.Errorf("got %s", strings.Join(got, "|"))
	}
}

// A file made empty and written a moment after is one "created" line
// with the size it ended with, and OnLive hears of it.
func TestLiveCreatedSize(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("no live watch here")
	}
	old := settle
	settle = 200 * time.Millisecond
	defer func() { settle = old }()
	root := t.TempDir()
	r := open(t, root)
	heard := make(chan struct{}, 10)
	r.OnLive = func() { heard <- struct{}{} }
	r.Scan(context.Background())
	if err := r.StartLive(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "made.txt")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	f.WriteString("made-up text")
	f.Close()
	deadline := time.Now().Add(5 * time.Second)
	var evs []Event
	for time.Now().Before(deadline) {
		evs, _ = r.Query(Filter{})
		if len(evs) == 1 && evs[0].Size == 12 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(evs) != 1 || evs[0].Kind != Created || evs[0].Size != 12 {
		t.Fatalf("%+v", evs)
	}
	select {
	case <-heard:
	case <-time.After(2 * time.Second):
		t.Fatal("OnLive not called")
	}
}
