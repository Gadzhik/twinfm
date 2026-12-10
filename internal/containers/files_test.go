package containers

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"twinfm/internal/containers/containerstest"
	"twinfm/internal/vfs"
)

func TestFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake container runs sh and stat")
	}
	e, dir := fake(t)
	root := containerstest.Root(dir, "web")
	if err := os.MkdirAll(filepath.Join(root, "etc", "nginx"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "etc", "nginx", "nginx.conf"), []byte("worker_processes 1;\n"), 0o640)
	os.WriteFile(filepath.Join(root, "etc", "my file.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "etc", ".hidden"), []byte(""), 0o644)
	os.Symlink("nginx", filepath.Join(root, "etc", "conf"))
	os.Symlink("missing", filepath.Join(root, "etc", "broken"))
	os.Symlink("nginx/nginx.conf", filepath.Join(root, "etc", "main.conf"))

	var f vfs.FS = e.Files(Container{ID: "aaa111", Name: "web"})
	if f.Label() != "web" || f.ID() != "docker://aaa111" {
		t.Errorf("%s %s", f.Label(), f.ID())
	}
	es, err := f.List("/etc")
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(es, func(i, j int) bool { return es[i].Name < es[j].Name })
	var got []string
	for _, x := range es {
		s := x.Name
		if x.IsDir {
			s += "/"
		}
		if x.IsLink {
			s += "@"
		}
		got = append(got, s)
	}
	if strings.Join(got, " ") != ".hidden broken@ conf/@ main.conf@ my file.txt nginx/" {
		t.Fatalf("list %q", got)
	}
	st, err := f.Stat("/etc/nginx/nginx.conf")
	if err != nil || st.Size != 20 || st.Mode.Perm() != 0o640 || st.IsDir || st.ModTime.IsZero() {
		t.Fatalf("stat %+v %v", st, err)
	}
	if _, err := f.Stat("/etc/nope"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	r, err := f.Open("/etc/nginx/nginx.conf")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if string(b) != "worker_processes 1;\n" {
		t.Fatalf("read %q", b)
	}
	// a link is read as what it points to
	r, err = f.Open("/etc/main.conf")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(r)
	r.Close()
	if string(b) != "worker_processes 1;\n" {
		t.Fatalf("through the link %q", b)
	}
	// replace a file: the content changes, its mode stays
	w, err := f.Create("/etc/nginx/nginx.conf")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, "worker_processes 4;\n")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(filepath.Join(root, "etc", "nginx", "nginx.conf"))
	if b, _ := os.ReadFile(filepath.Join(root, "etc", "nginx", "nginx.conf")); string(b) != "worker_processes 4;\n" || fi.Mode().Perm() != 0o640 {
		t.Fatalf("written %q %v", b, fi.Mode())
	}
	if err := f.Mkdir("/etc/new"); err != nil {
		t.Fatal(err)
	}
	if err := f.Rename("/etc/my file.txt", "/etc/new/moved.txt"); err != nil {
		t.Fatal(err)
	}
	if err := f.Remove("/etc/new/moved.txt"); err != nil {
		t.Fatal(err)
	}
	if err := f.Remove("/etc/new"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "new")); err == nil {
		t.Fatal("folder not removed")
	}
	// a stopped container says so
	if _, err := e.Files(Container{ID: "bbb222", Name: "db"}).List("/"); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("stopped: %v", err)
	}
}
