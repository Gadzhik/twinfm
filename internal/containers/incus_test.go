package containers

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"twinfm/internal/containers/containerstest"
	"twinfm/internal/vfs"
)

// The files of an Incus instance: list, read through links, write in a
// stream, change; a stopped one says so.
func TestInstanceFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake instance runs sh and stat")
	}
	_, dir := fake(t)
	exe, _ := os.Executable()
	root := containerstest.Root(dir, "web")
	os.MkdirAll(filepath.Join(root, "etc", "app"), 0o755)
	os.WriteFile(filepath.Join(root, "etc", "app", "app.conf"), []byte("port=80\n"), 0o640)
	os.Symlink("app/app.conf", filepath.Join(root, "etc", "main.conf"))

	var f vfs.FS = InstanceFiles(exe, "incus", "web")
	if f.ID() != "incus://web" || f.Label() != "web" {
		t.Errorf("%s %s", f.ID(), f.Label())
	}
	es, err := f.List("/etc")
	if err != nil || len(es) != 2 {
		t.Fatalf("list %+v %v", es, err)
	}
	r, err := f.Open("/etc/main.conf")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if string(b) != "port=80\n" {
		t.Errorf("read %q", b)
	}
	big := strings.Repeat("ж", 300000)
	w, err := f.Create("/etc/app/big.txt")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, big)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "etc", "app", "big.txt")); string(got) != big {
		t.Errorf("written %d bytes", len(got))
	}
	if err := f.Rename("/etc/app/big.txt", "/etc/app/b.txt"); err != nil {
		t.Fatal(err)
	}
	if err := f.Mkdir("/etc/new"); err != nil {
		t.Fatal(err)
	}
	if err := f.Remove("/etc/app/b.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Stat("/etc/app/b.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("removed: %v", err)
	}
	if _, err := f.Open("/etc/app"); err == nil {
		t.Error("opened a folder")
	}
	if _, err := InstanceFiles(exe, "incus", "db").List("/"); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("stopped: %v", err)
	}
}
