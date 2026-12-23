package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/vfs"
)

func mkTree(t *testing.T) (string, *vfs.Local) {
	t.Helper()
	root := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "src", "sub"), 0o755))
	must(os.WriteFile(filepath.Join(root, "src", "a.txt"), []byte("hello world\nsecond line"), 0o644))
	must(os.WriteFile(filepath.Join(root, "src", "sub", "b.go"), []byte("package b"), 0o644))
	must(os.MkdirAll(filepath.Join(root, "dst"), 0o755))
	return vfs.FromOS(root), vfs.NewLocal()
}

func item(t *testing.T, f vfs.FS, p string) Item {
	e, err := f.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return Item{Path: p, Entry: e}
}

func TestCopyMoveRecursive(t *testing.T) {
	root, l := mkTree(t)
	c := &Copier{Src: l, Dst: l}
	if err := c.Run(context.Background(), []Item{item(t, l, root+"/src")}, root+"/dst", ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.FromSlash(root + "/dst/src/sub/b.go"))
	if err != nil || string(b) != "package b" {
		t.Fatalf("copy failed: %v %q", err, b)
	}
	if c.Progress.DoneFiles.Load() != 2 {
		t.Fatalf("files done = %d", c.Progress.DoneFiles.Load())
	}
	// copying into itself must fail
	c2 := &Copier{Src: l, Dst: l}
	if err := c2.Run(context.Background(), []Item{item(t, l, root+"/src")}, root+"/src/sub", ""); err == nil {
		t.Fatal("expected error copying into itself")
	}
	// move with rename
	m := &Copier{Src: l, Dst: l, Move: true}
	if err := m.Run(context.Background(), []Item{item(t, l, root+"/dst/src/a.txt")}, root+"/dst", "moved.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.FromSlash(root + "/dst/moved.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.FromSlash(root + "/dst/src/a.txt")); !os.IsNotExist(err) {
		t.Fatal("source still exists after move")
	}
}

func TestConflictSkipAndKeepBoth(t *testing.T) {
	root, l := mkTree(t)
	os.WriteFile(filepath.FromSlash(root+"/dst/a.txt"), []byte("old"), 0o644)
	c := &Copier{Src: l, Dst: l, OnConflict: func(string, vfs.Entry, vfs.Entry) Resolution { return Skip }}
	if err := c.Run(context.Background(), []Item{item(t, l, root+"/src/a.txt")}, root+"/dst", ""); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.FromSlash(root + "/dst/a.txt"))
	if string(b) != "old" {
		t.Fatal("skip overwrote file")
	}
	c = &Copier{Src: l, Dst: l, OnConflict: func(string, vfs.Entry, vfs.Entry) Resolution { return RenameNew }}
	if err := c.Run(context.Background(), []Item{item(t, l, root+"/src/a.txt")}, root+"/dst", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.FromSlash(root + "/dst/a (2).txt")); err != nil {
		t.Fatal("keep-both did not create a (2).txt")
	}
}

func TestPackAndReadArchives(t *testing.T) {
	for _, cs := range []struct{ ext, pw string }{{".zip", ""}, {".tar.gz", ""}, {".7z", ""}, {".zip", "pw"}, {".7z", "pw"}} {
		ext := cs.ext
		root, l := mkTree(t)
		arch := root + "/dst/out" + ext
		if err := PackWith(context.Background(), l, []Item{item(t, l, root+"/src")}, l, arch, nil, PackOptions{Password: cs.pw}); err != nil {
			t.Fatal(err)
		}
		if cs.pw != "" {
			raw, _ := os.ReadFile(filepath.FromSlash(arch))
			if strings.Contains(string(raw), "hello") {
				t.Fatalf("%s: plain text in an encrypted archive", ext)
			}
			if ext == ".zip" {
				if _, err := vfs.OpenArchivePassword(l, arch, "wrong"); err == nil {
					t.Errorf("%s: a wrong password opened it", ext)
				}
			}
		}
		a, err := vfs.OpenArchivePassword(l, arch, cs.pw)
		if err != nil {
			t.Fatal(err)
		}
		es, err := a.List("/src/sub")
		if err != nil || len(es) != 1 || es[0].Name != "b.go" {
			t.Fatalf("%s list: %v %+v", ext, err, es)
		}
		// extract via Copier
		c := &Copier{Src: a, Dst: l}
		top, _ := a.List("/")
		var items []Item
		for _, e := range top {
			items = append(items, Item{Path: "/" + e.Name, Entry: e})
		}
		os.MkdirAll(filepath.FromSlash(root+"/x"), 0o755)
		if err := c.Run(context.Background(), items, root+"/x", ""); err != nil {
			t.Fatal(ext, cs.pw, err)
		}
		b, _ := os.ReadFile(filepath.FromSlash(root + "/x/src/a.txt"))
		if !strings.HasPrefix(string(b), "hello") {
			t.Fatalf("%s extract content %q", ext, b)
		}
		a.Close()
	}
	root, l := mkTree(t)
	if err := PackWith(context.Background(), l, []Item{item(t, l, root+"/src")}, l, root+"/dst/x.tar.gz", nil, PackOptions{Password: "pw"}); err == nil {
		t.Error("tar.gz took a password")
	}
}

func TestSearch(t *testing.T) {
	root, l := mkTree(t)
	out := make(chan SearchResult, 10)
	go Search(context.Background(), l, root, SearchQuery{Pattern: "*.txt", Contains: "SECOND", IgnoreCase: true}, out)
	var got []SearchResult
	for r := range out {
		got = append(got, r)
	}
	if len(got) != 1 || got[0].Line != "second line" {
		t.Fatalf("search: %+v", got)
	}
}

func TestDeleteAndSize(t *testing.T) {
	root, l := mkTree(t)
	s, nf, nd, err := DirSize(context.Background(), l, root+"/src")
	if err != nil || nf != 2 || nd != 1 || s != int64(len("hello world\nsecond line")+len("package b")) {
		t.Fatalf("dirsize %d %d %d %v", s, nf, nd, err)
	}
	if err := Delete(context.Background(), l, []Item{item(t, l, root+"/src")}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.FromSlash(root + "/src")); !os.IsNotExist(err) {
		t.Fatal("not deleted")
	}
}

func TestRenameRule(t *testing.T) {
	es := []vfs.Entry{{Name: "IMG_1.JPG"}, {Name: "IMG_2.JPG"}}
	got, err := ApplyRename(RenameRule{Mask: "photo_[C].[E]", Case: 1, CounterStart: 1, CounterWidth: 3}, es)
	if err != nil || got[0] != "photo_001.jpg" || got[1] != "photo_002.jpg" {
		t.Fatalf("%v %v", got, err)
	}
	got, _ = ApplyRename(RenameRule{Find: `IMG_(\d)`, Replace: "pic$1", Regex: true}, es)
	if got[0] != "pic1.JPG" {
		t.Fatal(got)
	}
}

func TestGlob(t *testing.T) {
	if !MatchGlob("*.go;*.md", "README.MD") || MatchGlob("*.go", "a.txt") || !MatchGlob("read", "README.md") {
		t.Fatal("glob")
	}
}

func TestSync(t *testing.T) {
	l := vfs.NewLocal()
	a, b := t.TempDir(), t.TempDir()
	w := func(dir, rel, content string, mt time.Time) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
		os.Chtimes(p, mt, mt)
	}
	old, newer := time.Now().Add(-time.Hour), time.Now()
	w(a, "same.txt", "x", old)
	w(b, "same.txt", "x", old)
	w(a, "onlyleft.txt", "L", old)
	w(b, "onlyright.txt", "R", old)
	w(a, "sub/changed.txt", "new content", newer)
	w(b, "sub/changed.txt", "old", old)
	w(a, "deep/x/y.txt", "deep", old)
	la, lb := vfs.FromOS(a), vfs.FromOS(b)

	items, err := SyncCompare(context.Background(), l, la, l, lb, SyncOptions{Mode: SyncMirror, Subdirs: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]SyncAction{}
	for _, it := range items {
		got[it.Rel] = it.Action
	}
	want := map[string]SyncAction{"onlyleft.txt": ActCopyRight, "onlyright.txt": ActDeleteRight,
		"sub/changed.txt": ActCopyRight, "deep": ActCopyRight}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: action %v want %v (all: %v)", k, got[k], v, got)
		}
	}
	if _, ok := got["same.txt"]; ok {
		t.Error("equal file listed")
	}
	if err := SyncRun(context.Background(), l, la, l, lb, items, nil); err != nil {
		t.Fatal(err)
	}
	again, _ := SyncCompare(context.Background(), l, la, l, lb, SyncOptions{Mode: SyncMirror, Subdirs: true}, nil)
	if len(again) != 0 {
		t.Fatalf("trees differ after mirror: %+v", again)
	}
	if b, _ := os.ReadFile(filepath.Join(b, "deep", "x", "y.txt")); string(b) != "deep" {
		t.Fatal("deep dir not copied")
	}
	// content comparison detects same-size same-time different content
	w(a, "c.txt", "aaaa", old)
	w(b, "c.txt", "bbbb", old)
	items, _ = SyncCompare(context.Background(), l, la, l, lb, SyncOptions{Mode: SyncToRight, ByContent: true, Subdirs: true}, nil)
	if len(items) != 1 || items[0].State != SyncDiffers {
		t.Fatalf("content compare: %+v", items)
	}
}

func TestPauseResume(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	big := make([]byte, 4<<20)
	os.WriteFile(filepath.Join(src, "big.bin"), big, 0o644)
	l := vfs.NewLocal()
	pr := &Progress{Started: time.Now()}
	pr.Pause()
	done := make(chan error, 1)
	go func() {
		e, _ := l.Stat(vfs.FromOS(filepath.Join(src, "big.bin")))
		c := &Copier{Src: l, Dst: l, Progress: pr}
		done <- c.Run(context.Background(), []Item{{Path: vfs.FromOS(filepath.Join(src, "big.bin")), Entry: e}}, vfs.FromOS(dst), "")
	}()
	time.Sleep(300 * time.Millisecond)
	if pr.DoneBytes.Load() != 0 {
		t.Fatal("copied while paused")
	}
	select {
	case <-done:
		t.Fatal("finished while paused")
	default:
	}
	pr.Resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if pr.DoneBytes.Load() != int64(len(big)) {
		t.Fatalf("%d bytes", pr.DoneBytes.Load())
	}
	// cancelling a paused job ends it
	pr2 := &Progress{}
	pr2.Pause()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	if err := pr2.Wait(ctx); err == nil {
		t.Fatal("wait ignored cancel")
	}
}

// A replace stopped half way keeps the old file; a whole one leaves no
// part file behind.
func TestOverwriteStoppedKeepsOld(t *testing.T) {
	root, l := mkTree(t)
	big := make([]byte, 48<<20)
	for i := range big {
		big[i] = byte(i)
	}
	os.WriteFile(filepath.FromSlash(root+"/src/big.bin"), big, 0o644)
	dst := filepath.FromSlash(root + "/dst/big.bin")
	os.WriteFile(dst, []byte("old"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	pr := &Progress{} // set before Run: the watcher below reads it at once
	c := &Copier{Src: l, Dst: l, Progress: pr, OnConflict: func(string, vfs.Entry, vfs.Entry) Resolution { return Overwrite }}
	go func() {
		for pr.DoneBytes.Load() < 1<<20 && ctx.Err() == nil {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	if err := c.Run(ctx, []Item{item(t, l, root+"/src/big.bin")}, root+"/dst", ""); err == nil {
		t.Fatal("not stopped")
	}
	if b, _ := os.ReadFile(dst); string(b) != "old" {
		t.Fatalf("the old file is lost: %d bytes", len(b))
	}
	c = &Copier{Src: l, Dst: l, OnConflict: func(string, vfs.Entry, vfs.Entry) Resolution { return Overwrite }}
	if err := c.Run(context.Background(), []Item{item(t, l, root+"/src/big.bin")}, root+"/dst", ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); len(b) != len(big) {
		t.Fatal("not replaced", len(b))
	}
	es, _ := os.ReadDir(filepath.FromSlash(root + "/dst"))
	if len(es) != 1 {
		t.Fatal("left behind:", es)
	}
}

// A match inside a binary file gives no line of junk.
func TestSearchBinary(t *testing.T) {
	root, l := mkTree(t)
	os.WriteFile(filepath.FromSlash(root+"/src/sheet.xlsm"), []byte("PK\x03\x04\x00\x14\x00\x08\x00xl/macrosheets/sheet1.xml\xff\xfe\x00\x01"), 0o644)
	out := make(chan SearchResult, 10)
	go Search(context.Background(), l, root, SearchQuery{Pattern: "*", Contains: "macro", IgnoreCase: true}, out)
	var got []SearchResult
	for r := range out {
		got = append(got, r)
	}
	if len(got) != 1 || !got[0].Binary || got[0].Line != "" {
		t.Fatalf("%+v", got)
	}
}

// a sync of a folder and one inside it is refused: a mirror deleted the
// inner folder, its own source, as a folder the other side lacked
func TestSyncNested(t *testing.T) {
	root, l := mkTree(t)
	for _, p := range [][2]string{{root + "/src/sub", root + "/src"}, {root + "/src", root + "/src/sub"}} {
		if _, err := SyncCompare(context.Background(), l, p[0], l, p[1], SyncOptions{Mode: SyncMirror, Subdirs: true}, nil); !errors.Is(err, ErrSyncNested) {
			t.Errorf("%v: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.FromSlash(root + "/src/sub/b.go")); err != nil {
		t.Fatal(err)
	}
	// side by side, and the same folder (all equal), still compare
	for _, p := range [][2]string{{root + "/src", root + "/dst"}, {root + "/src", root + "/src"}, {root + "/src", root + "/src2"}} {
		if _, err := SyncCompare(context.Background(), l, p[0], l, p[1], SyncOptions{Mode: SyncMirror, Subdirs: true}, nil); err != nil {
			t.Errorf("%v: %v", p, err)
		}
	}
}
