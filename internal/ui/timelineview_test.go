package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/vfs"
)

func TestTimelineView(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	put(t, filepath.Join(dir, "case", "a.txt"), []byte("a"))
	put(t, filepath.Join(dir, "case", "b.txt"), []byte("b"))
	back := time.Date(2020, 1, 2, 3, 4, 5, 0, time.Local)
	os.Chtimes(filepath.Join(dir, "case", "b.txt"), back, back)
	app := duApp(t, dir)
	uiDoWait(func() { app.panels[1].navigate(app.local, vfs.FromOS(out), nil, "") })
	cursorOn(t, app.panels[0], "case")
	uiDoWait(func() { app.runAction("timeline") })
	var v *timelineView
	waitFor(t, func() bool {
		if d := app.panels[1].doc; d != nil {
			v, _ = d.owner.(*timelineView)
		}
		return v != nil
	})
	uiDoWait(func() {
		if v.r.Root != filepath.Join(dir, "case") || len(v.r.Files) != 3 {
			t.Errorf("%s %d", v.r.Root, len(v.r.Files))
		}
		if v.evs[0].File.Path != filepath.Join(dir, "case", "b.txt") || !v.evs[0].Time.Equal(back) {
			t.Errorf("%+v", v.evs[0])
		}
		v.start.SetText("2020-01-02")
		v.end.SetText("2020-01-02")
		v.apply()
		if len(v.evs) != 1 || v.evs[0].Flags[0] != 'm' {
			t.Errorf("window: %d %+v", len(v.evs), v.evs)
		}
		v.start.SetText("yesterday")
		v.apply()
		if !strings.Contains(v.status.Text, "write the time as") {
			t.Errorf("%q", v.status.Text)
		}
		v.start.SetText("")
		v.end.SetText("")
		v.apply()
		v.save("csv")
	})
	ms, _ := filepath.Glob(filepath.Join(out, "timeline-*.csv"))
	if len(ms) != 1 {
		t.Fatalf("%v", ms)
	}
	b, _ := os.ReadFile(ms[0])
	if !strings.HasPrefix(string(b), "time,macb,size,mode,uid,gid,inode,path,note\n") || !strings.Contains(string(b), "b.txt") {
		t.Errorf("%s", b)
	}
}
