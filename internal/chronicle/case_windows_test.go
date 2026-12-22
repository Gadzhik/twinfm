package chronicle

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Windows' names are the same in any case: a folder chosen as c:\users\…
// still leaves the journal's own files and the versions' store out.
func TestOwnFilesAnyCase(t *testing.T) {
	old := settle
	settle = 100 * time.Millisecond
	defer func() { settle = old }()
	root := t.TempDir()
	store := filepath.Join(root, "store")
	put(t, filepath.Join(store, "blob"), "x")
	r, err := Open(filepath.Join(root, "own", "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Ignore(store)
	r.SetRoots([]string{strings.ToUpper(root)}, nil)
	r.Scan(context.Background())
	live := r.StartLive() == nil
	put(t, filepath.Join(store, "blob2"), "y")
	put(t, filepath.Join(root, "real.txt"), "z")
	time.Sleep(time.Second)
	r.Scan(context.Background())
	got := lines(t, r, root)
	if len(got) != 1 || !strings.EqualFold(got[0], "created real.txt") {
		t.Fatal("live", live, got)
	}
}
