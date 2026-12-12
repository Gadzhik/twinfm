package semindex

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseMountInfo(t *testing.T) {
	in := `22 1 259:2 / / rw,relatime shared:1 - ext4 /dev/nvme0n1p2 rw
40 22 0:38 / /mnt/nas rw shared:20 - nfs4 nas:/export rw
41 22 0:39 / /mnt/my\040share rw shared:21 - cifs //srv/share rw
42 22 0:40 / /home/u/remote rw,nosuid shared:22 - fuse.sshfs u@host: rw
43 22 0:41 / /run/user/1000 rw shared:23 - tmpfs tmpfs rw
`
	got := parseMountInfo(strings.NewReader(in))
	for _, m := range []string{"/mnt/nas", "/mnt/my share", "/home/u/remote"} {
		if !got[m] {
			t.Errorf("%s not a network mount: %v", m, got)
		}
	}
	if got["/"] || got["/run/user/1000"] || len(got) != 3 {
		t.Errorf("mounts %v", got)
	}
}

// Network folders and the trash are skipped below the root, but a search
// started inside one indexes it.
func TestSkipNetworkAndTrash(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "a.txt"), "apple")
	write(t, filepath.Join(root, "nas", "b.txt"), "banana")
	write(t, filepath.Join(root, "data", "Trash", "files", "c.txt"), "cherry")
	// mountinfo is Linux's: its paths have no backslashes (which it
	// reads as escapes), so Windows checks only the trash
	mi := filepath.Join(t.TempDir(), "mountinfo")
	if runtime.GOOS != "windows" {
		os.WriteFile(mi, []byte("40 22 0:38 / "+filepath.Join(root, "nas")+" rw - nfs4 nas:/x rw\n"), 0o644)
	}
	defer func(o string) { mountInfo = o }(mountInfo)
	mountInfo = mi
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))

	calls := 0
	ix := Open(cache, root, "m")
	if err := ix.Update(context.Background(), fakeEmbed(&calls), nil, "", nil); err != nil {
		t.Fatal(err)
	}
	want := 1
	if runtime.GOOS == "windows" {
		want = 2 // nas/b.txt
	}
	if len(ix.Files) != want || ix.Files["a.txt"] == nil {
		t.Errorf("files %v", ix)
	}
	in := Open(cache, filepath.Join(root, "nas"), "m")
	if err := in.Update(context.Background(), fakeEmbed(&calls), nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if in.Files["b.txt"] == nil {
		t.Errorf("inside the network folder: %v", in)
	}
}
