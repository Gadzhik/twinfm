package ui

import (
	"os"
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
