package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFiles(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".stfolder"), 0o755)
	os.MkdirAll(filepath.Join(root, "docs", "deep"), 0o755)
	os.WriteFile(filepath.Join(root, "docs", "plan.txt"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(root, "docs", "plan.sync-conflict-20261220-101500-ABCDEFG.txt"), []byte("theirs"), 0o644)
	os.WriteFile(filepath.Join(root, "docs", "deep", "notes.sync-conflict-20261221-090000-XYZ1234"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "docs", "plan.sync-conflict-bad.txt"), []byte("not one"), 0o644)
	vdir := filepath.Join(root, ".stversions", "docs")
	os.MkdirAll(vdir, 0o755)
	os.WriteFile(filepath.Join(vdir, "plan~20261219-080000.txt"), []byte("old 1"), 0o644)
	os.WriteFile(filepath.Join(vdir, "plan~20261220-080000.txt"), []byte("old 22"), 0o644)
	os.WriteFile(filepath.Join(vdir, "planner~20261220-080000.txt"), []byte("other"), 0o644)
	// a conflict-looking name inside .stversions is not a conflict
	os.WriteFile(filepath.Join(vdir, "x.sync-conflict-20261220-101500-ABCDEFG.txt"), nil, 0o644)

	if got := Root(filepath.Join(root, "docs", "deep")); got != root {
		t.Error(got)
	}
	if got := Root(t.TempDir()); got != "" {
		t.Error(got)
	}
	cs := Conflicts(root)
	if len(cs) != 2 {
		t.Fatalf("%+v", cs)
	}
	// newest first
	if filepath.Base(cs[0].Original) != "notes" || cs[0].Device != "XYZ1234" {
		t.Errorf("%+v", cs[0])
	}
	if cs[1].Original != filepath.Join(root, "docs", "plan.txt") || cs[1].When.Format("2006-01-02 15:04:05") != "2026-12-20 10:15:00" || cs[1].Size != 6 {
		t.Errorf("%+v", cs[1])
	}
	vs := Versions(root, filepath.Join(root, "docs", "plan.txt"))
	if len(vs) != 2 || vs[0].Size != 6 || vs[0].When.Day() != 20 || vs[1].When.Day() != 19 {
		t.Errorf("%+v", vs)
	}
	if v := Versions(root, filepath.Join(t.TempDir(), "x")); v != nil {
		t.Error(v)
	}
}

// a made-up Syncthing answering as the real one does
func fake(t *testing.T, folderPath string) *httptest.Server {
	t.Helper()
	var scanned string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "made-up-key" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		out := map[string]any{
			"/rest/config/folders": []any{
				map[string]any{"id": "abcd-1234", "label": "Documents", "path": folderPath, "type": "sendreceive",
					"devices": []any{map[string]any{"deviceID": "ME-1"}, map[string]any{"deviceID": "PHONE-2"}, map[string]any{"deviceID": "LAPTOP-3"}}},
				map[string]any{"id": "other", "label": "Other", "path": "/nowhere"},
			},
			"/rest/db/status":          map[string]any{"state": "syncing", "globalBytes": 1000, "needBytes": 250, "needFiles": 3},
			"/rest/system/status":      map[string]any{"myID": "ME-1"},
			"/rest/config/devices":     []any{map[string]any{"deviceID": "PHONE-2", "name": "Phone"}, map[string]any{"deviceID": "ME-1", "name": "This"}},
			"/rest/system/connections": map[string]any{"connections": map[string]any{"PHONE-2": map[string]any{"connected": true}, "LAPTOP-3": map[string]any{"connected": false}}},
			"/rest/folder/errors":      map[string]any{"errors": []any{map[string]any{"path": "a.txt", "error": "permission denied"}}},
		}[r.URL.Path]
		if r.URL.Path == "/rest/db/scan" && r.Method == "POST" {
			scanned = r.URL.Query().Get("folder")
			return
		}
		if r.URL.Path == "/scanned" {
			out = scanned
		}
		if out == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAPI(t *testing.T) {
	dir := t.TempDir()
	srv := fake(t, dir)
	addr := strings.TrimPrefix(srv.URL, "http://")
	c, err := New(addr, "made-up-key", false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r, err := c.FolderOf(ctx, filepath.Join(dir, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Folder.Label != "Documents" || r.Status.State != "syncing" || r.Status.NeedFiles != 3 {
		t.Errorf("%+v", r)
	}
	if len(r.Devices) != 2 || r.Devices[0].Name != "Phone" || !r.Devices[0].Connected || r.Devices[1].Name != "LAPTOP" || r.Devices[1].Connected {
		t.Errorf("%+v", r.Devices)
	}
	if len(r.Errors) != 1 || r.Errors[0] != "a.txt: permission denied" {
		t.Error(r.Errors)
	}
	if _, err := c.FolderOf(ctx, t.TempDir()); !errors.Is(err, ErrNotShared) {
		t.Error(err)
	}
	if err := c.Scan(ctx, "abcd-1234"); err != nil {
		t.Error(err)
	}
	var scanned string
	c.do(ctx, "GET", "/scanned", nil, &scanned)
	if scanned != "abcd-1234" {
		t.Error(scanned)
	}
	bad, _ := New(addr, "wrong", false)
	if _, err := bad.FolderOf(ctx, dir); err == nil || !strings.Contains(err.Error(), "refused the API key") {
		t.Error(err)
	}
}

func TestNotRunning(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	c, _ := New(addr, "k", false)
	c.http.Timeout = 2 * time.Second
	if _, err := c.FolderOf(context.Background(), "/"); !errors.Is(err, ErrNotRunning) {
		t.Error(err)
	}
}

// the key is only sent to this computer
func TestOnlyHere(t *testing.T) {
	for _, a := range []string{"192.168.1.5:8384", "example.com:8384", "/run/st.sock"} {
		if _, err := New(a, "k", false); err == nil {
			t.Error(a)
		}
	}
	for _, a := range []string{"127.0.0.1:8384", "localhost:8384", "[::1]:8384", "0.0.0.0:8384"} {
		c, err := New(a, "k", true)
		if err != nil || !strings.HasPrefix(c.base, "https://") || strings.Contains(c.base, "0.0.0.0") {
			t.Error(a, err)
		}
	}
	if _, err := New("127.0.0.1:8384", "", false); err == nil {
		t.Error("no key")
	}
}

func TestConfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.xml")
	os.WriteFile(p, []byte(`<configuration version="37"><gui enabled="true" tls="false"><address>127.0.0.1:8384</address><apikey>made-up-key</apikey></gui></configuration>`), 0o600)
	c, err := FromConfig(p)
	if err != nil || c.base != "http://127.0.0.1:8384" || c.key != "made-up-key" {
		t.Error(c, err)
	}
	t.Setenv("STHOMEDIR", filepath.Dir(p))
	if ConfigPaths()[0] != p {
		t.Error(ConfigPaths())
	}
}
