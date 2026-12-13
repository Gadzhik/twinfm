package ui

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"fyne.io/fyne/v2"

	"twinfm/internal/containers"
	"twinfm/internal/containers/containerstest"
)

func TestContainers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FAKE_DOCKER_DIR", dir)
	exe, _ := os.Executable()
	containers.TestPath = exe
	defer func() { containers.TestPath = "" }()
	if err := containerstest.Setup(dir, []containerstest.Ctr{
		{ID: "aaa111", Name: "web", Image: "nginx:1.27", State: "running", Log: []string{"started", "ERROR upstream timed out"}},
		{ID: "bbb222", Name: "db", Image: "postgres:17", State: "exited", Log: []string{"ready", "ERROR: relation missing"}},
	}); err != nil {
		t.Fatal(err)
	}
	a := duApp(t, t.TempDir())
	eng, _ := containers.Detect()
	var v *ctrView
	uiDoWait(func() { v = a.openContainers(eng) })
	items := func() (names []string) {
		uiDoWait(func() {
			for _, c := range v.items {
				names = append(names, c.Name+":"+c.State)
			}
		})
		return
	}
	waitFor(t, func() bool { return strings.Join(items(), ",") == "web:running,db:exited" })

	// S on db (Down) starts it; the cursor stays on db
	uiDoWait(func() { v.key(&fyne.KeyEvent{Name: fyne.KeyDown}); v.frame.onRune('s') })
	waitFor(t, func() bool { return strings.Join(items(), ",") == "db:running,web:running" })
	var cur string
	uiDoWait(func() { c, _ := v.current(); cur = c.Name })
	if cur != "db" {
		t.Errorf("cursor on %s", cur)
	}
	// a running container is not removed
	uiDoWait(func() { v.remove() })
	for _, c := range containerstest.Calls(dir) {
		if strings.HasPrefix(c, "rm_") {
			t.Errorf("rm called: %s", c)
		}
	}
	uiDoWait(func() { dismissTop(a.win) })

	// Enter follows the log: old lines, then new ones
	var lv *logView
	uiDoWait(func() { lv = v.logs() })
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() {
			for _, l := range lv.lines {
				s += l.text + "\n"
			}
		})
		return strings.Contains(s, "tick 2")
	})
	uiDoWait(func() {
		if lv.lines[0].text != "ready" || lv.errs != 1 || !strings.Contains(lv.title, "logs db") {
			t.Errorf("log %q errs %d title %q", lv.lines[0].text, lv.errs, lv.title)
		}
	})
	uiDoWait(func() {
		lv.frame.Close()
		v.frame.Close()
	})
	if v.ctx.Err() == nil {
		t.Error("view still polling after close")
	}
}

func TestWithoutEnv(t *testing.T) {
	js := `[{"Id":"a","Env":["X=1"],"Config":{"Image":"nginx","Env":["POSTGRES_PASSWORD=secret"]}}]`
	out := withoutEnv(js)
	if strings.Contains(out, "secret") || strings.Contains(out, "X=1") || !strings.Contains(out, "nginx") {
		t.Fatal(out)
	}
	if withoutEnv("garbage PASSWORD=1") != "(not shown)" {
		t.Fatal("unreadable inspect sent")
	}
}

func TestContainerFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake container runs sh and stat")
	}
	dir := t.TempDir()
	t.Setenv("FAKE_DOCKER_DIR", dir)
	exe, _ := os.Executable()
	containers.TestPath = exe
	defer func() { containers.TestPath = "" }()
	if err := containerstest.Setup(dir, []containerstest.Ctr{{ID: "aaa111", Name: "web", Image: "nginx:1.27", State: "running"}}); err != nil {
		t.Fatal(err)
	}
	root := containerstest.Root(dir, "web")
	put(t, filepath.Join(root, "etc", "app.conf"), []byte("port 80\n"))

	a := duApp(t, t.TempDir())
	eng, _ := containers.Detect()
	var v *ctrView
	uiDoWait(func() { v = a.openContainers(eng) })
	waitFor(t, func() bool {
		n := 0
		uiDoWait(func() { n = len(v.items) })
		return n == 1
	})
	uiDoWait(func() { v.frame.onRune('f') })
	p := a.panels[0]
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if p.tab().fs.Scheme() == "container" {
				for _, e := range p.tab().items {
					ok = ok || e.Name == "etc"
				}
			}
		})
		return ok
	})
	if a.activePanel() != p {
		t.Error("the files' panel is not active")
	}
	// the files are a folder like any other: copy one out
	f := p.tab().fs
	r, err := f.Open("/etc/app.conf")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if string(b) != "port 80\n" {
		t.Fatalf("%q", b)
	}
}

// A tap on a row, even the selected one, focuses the list; the keys of the
// view must still work (Esc closed nothing on Windows before docList).
func TestContainersKeysAfterRowTap(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FAKE_DOCKER_DIR", dir)
	exe, _ := os.Executable()
	containers.TestPath = exe
	defer func() { containers.TestPath = "" }()
	if err := containerstest.Setup(dir, []containerstest.Ctr{{ID: "aaa111", Name: "web", Image: "nginx", State: "running"}}); err != nil {
		t.Fatal(err)
	}
	a := duApp(t, t.TempDir())
	eng, _ := containers.Detect()
	var v *ctrView
	uiDoWait(func() { v = a.openContainers(eng) })
	waitFor(t, func() bool { n := 0; uiDoWait(func() { n = len(v.items) }); return n == 1 })
	uiDoWait(func() {
		a.win.Canvas().Focus(v.list) // what the list does when a row is tapped
		if f := a.win.Canvas().Focused(); f != v.frame {
			t.Errorf("focused %T, want the view", f)
		}
	})
	key(a, fyne.KeyEscape)
	uiDoWait(func() {
		if !v.frame.closed {
			t.Error("Esc after a row tap did not close the view")
		}
	})
}

// docker://name/a/file typed in the address bar opens the file's folder
// with the cursor on it, as a local path does (it failed with "cd: Not a
// directory").
func TestContainerAddressFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake container runs sh and stat")
	}
	dir := t.TempDir()
	t.Setenv("FAKE_DOCKER_DIR", dir)
	exe, _ := os.Executable()
	containers.TestPath = exe
	defer func() { containers.TestPath = "" }()
	if err := containerstest.Setup(dir, []containerstest.Ctr{{ID: "aaa111", Name: "web", Image: "nginx:1.27", State: "running"}}); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(containerstest.Root(dir, "web"), "etc", "app.conf"), []byte("port 80\n"))
	a := duApp(t, t.TempDir())
	p := a.panels[0]
	uiDoWait(func() { a.navigateAddress(p, "docker://web/etc/app.conf") })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			if e, has := p.tab().current(); has && p.tab().fs.Scheme() == "container" {
				ok = p.tab().path == "/etc" && e.Name == "app.conf"
			}
		})
		return ok
	})
}
