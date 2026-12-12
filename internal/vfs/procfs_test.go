package vfs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProcFS(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/proc is Linux's")
	}
	f := NewProcFS(os.Getpid(), "test")
	dir := ProcDir(os.Getpid())
	// an open file of this process shows in fd/ and leads to the file
	tmp := filepath.Join(t.TempDir(), "held.txt")
	os.WriteFile(tmp, []byte("held"), 0o644)
	h, _ := os.Open(tmp)
	defer h.Close()
	es, err := f.List(dir + "/fd")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range es {
		if tg, _ := f.Readlink(dir + "/fd/" + e.Name); tg == tmp {
			found = e.IsLink
			r, err := f.Open(dir + "/fd/" + e.Name)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(r)
			r.Close()
			if string(b) != "held" {
				t.Errorf("through the link: %q", b)
			}
		}
	}
	if !found {
		t.Errorf("held.txt not among the open files %v", es)
	}
	r, err := f.Open(dir + "/environ")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	// the environment the process started with, one variable to a line
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) < 2 || strings.Contains(string(b), "\x00") {
		t.Errorf("environ not one to a line")
	}
	if _, err := f.Create(dir + "/x"); !errors.Is(err, ErrReadOnly) || !f.ReadOnly() {
		t.Error("writable")
	}
	if _, err := f.List("/proc/999999999"); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("ended process: %v", err)
	}
}
