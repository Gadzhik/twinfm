package vfs

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"golang.org/x/net/webdav"
)

func TestWebDAV(t *testing.T) {
	dir := t.TempDir()
	h := &webdav.Handler{FileSystem: webdav.Dir(dir), LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(h)
	defer srv.Close()
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	pn, _ := strconv.Atoi(port)

	f, err := Dial(ConnParams{Proto: "webdav", Host: host, Port: pn}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Mkdir("/docs"); err != nil {
		t.Fatal(err)
	}
	w, err := f.Create("/docs/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(w, "hello dav")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	es, err := f.List("/docs")
	if err != nil || len(es) != 1 || es[0].Name != "a.txt" || es[0].Size != 9 {
		t.Fatalf("list: %v %+v", err, es)
	}
	if err := f.Rename("/docs/a.txt", "/docs/b.txt"); err != nil {
		t.Fatal(err)
	}
	r, err := f.Open("/docs/b.txt")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if string(b) != "hello dav" {
		t.Fatalf("content %q", b)
	}
	if e, err := f.Stat("/docs"); err != nil || !e.IsDir {
		t.Fatalf("stat dir: %v %+v", err, e)
	}
	if err := RemoveAll(f, "/docs"); err != nil {
		t.Fatal(err)
	}
	if es, _ := f.List("/"); len(es) != 0 {
		t.Fatalf("not removed: %+v", es)
	}
	_ = http.StatusOK
}

func TestSplitTop(t *testing.T) {
	cases := map[string][2]string{"/": {"", ""}, "/b": {"b", ""}, "/b/x/y": {"b", "x/y"}, "/b/": {"b", ""}}
	for in, want := range cases {
		a, b := splitTop(in)
		if a != want[0] || b != want[1] {
			t.Errorf("splitTop(%q)=%q,%q", in, a, b)
		}
	}
}

func TestS3(t *testing.T) {
	faker := gofakes3.New(s3mem.New())
	srv := httptest.NewServer(faker.Server())
	defer srv.Close()
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	pn, _ := strconv.Atoi(port)
	f, err := Dial(ConnParams{Proto: "s3+http", Host: host, Port: pn, User: "key", Password: "secret", Region: "us-east-1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Mkdir("/bucket1"); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(f, "/bucket1/photos/2026"); err != nil {
		t.Fatal(err)
	}
	w, _ := f.Create("/bucket1/photos/2026/a.jpg")
	io.WriteString(w, strings.Repeat("x", 1000))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	root, err := f.List("/")
	if err != nil || len(root) != 1 || root[0].Name != "bucket1" || !root[0].IsDir {
		t.Fatalf("buckets: %v %+v", err, root)
	}
	es, err := f.List("/bucket1/photos")
	if err != nil || len(es) != 1 || es[0].Name != "2026" || !es[0].IsDir {
		t.Fatalf("prefix list: %v %+v", err, es)
	}
	es, _ = f.List("/bucket1/photos/2026")
	if len(es) != 1 || es[0].Name != "a.jpg" || es[0].Size != 1000 {
		t.Fatalf("objects: %+v", es)
	}
	if e, err := f.Stat("/bucket1/photos"); err != nil || !e.IsDir {
		t.Fatalf("stat prefix: %v %+v", err, e)
	}
	if err := f.Rename("/bucket1/photos/2026/a.jpg", "/bucket1/photos/2026/b.jpg"); err != nil {
		t.Fatal(err)
	}
	r, err := f.Open("/bucket1/photos/2026/b.jpg")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if len(b) != 1000 {
		t.Fatalf("read %d bytes", len(b))
	}
	if err := RemoveAll(f, "/bucket1/photos"); err != nil {
		t.Fatal(err)
	}
	if es, _ := f.List("/bucket1"); len(es) != 0 {
		t.Fatalf("not removed: %+v", es)
	}
}
