package vfs

import (
	"archive/tar"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// tarOf writes a plain tar of the given headers and contents.
func tarOf(t *testing.T, ents []tar.Header, data []string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "t.tar")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)
	for i := range ents {
		h := ents[i]
		h.Size = int64(len(data[i]))
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		io.WriteString(tw, data[i])
	}
	tw.Close()
	f.Close()
	return p
}

func tarRead(t *testing.T, a *Archive, p string) string {
	t.Helper()
	r, err := a.Open(p)
	if err != nil {
		t.Fatalf("open %s: %v", p, err)
	}
	defer r.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

// A tar holding a file twice (tar -r appends a newer copy): the last one
// is the file, as tar extracts it, also after the archive is rewritten.
func TestTarLastCopyWins(t *testing.T) {
	p := tarOf(t, []tar.Header{{Name: "a.txt"}, {Name: "b.txt"}, {Name: "a.txt"}}, []string{"old", "b", "newer"})
	a, err := OpenArchive(NewLocal(), FromOS(p))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if got := tarRead(t, a, "/a.txt"); got != "newer" {
		t.Errorf("read %q, want the last copy", got)
	}
	if err := a.Remove("/b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := tarRead(t, a, "/a.txt"); got != "newer" {
		t.Errorf("after a rewrite %q, want the last copy", got)
	}
}

// A hard link in a tar reads as the file it links to, not as nothing; a
// rewrite keeps it readable.
func TestTarHardLink(t *testing.T) {
	p := tarOf(t, []tar.Header{{Name: "d/orig.txt"}, {Name: "d/link.txt", Typeflag: tar.TypeLink, Linkname: "d/orig.txt"}},
		[]string{"content", ""})
	a, err := OpenArchive(NewLocal(), FromOS(p))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if got := tarRead(t, a, "/d/link.txt"); got != "content" {
		t.Errorf("read %q through the link", got)
	}
	if e, _ := a.Stat("/d/link.txt"); e.Size != 7 {
		t.Errorf("size %d", e.Size)
	}
	if err := a.Rename("/d/orig.txt", "/d/moved.txt"); err != nil {
		t.Fatal(err)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := tarRead(t, a, "/d/link.txt"); got != "content" {
		t.Errorf("after a rewrite %q through the link", got)
	}
}
