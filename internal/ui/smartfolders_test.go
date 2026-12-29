package ui

import (
	"errors"
	"path/filepath"
	"sort"
	"testing"

	"twinfm/internal/config"
	"twinfm/internal/tags"
	"twinfm/internal/vfs"
)

func tabNames(a *App, p *Panel) []string {
	var out []string
	uiDoWait(func() {
		for _, e := range p.tab().items {
			if e.Name != ".." {
				out = append(out, e.Name)
			}
		}
	})
	sort.Strings(out)
	return out
}

// A smart folder lists the files below its folder that meet its
// condition, again on each reload; Alt+B leaves it; the tab comes back
// after a restart.
func TestSmartFolder(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "2024", "a.jpg"), []byte("x"))
	put(t, filepath.Join(dir, "2025", "trip", "b.jpg"), []byte("x"))
	put(t, filepath.Join(dir, "2025", "c.png"), []byte("x"))
	put(t, filepath.Join(dir, "notes.txt"), []byte("x"))
	if err := tags.Set(filepath.Join(dir, "2024", "a.jpg"), []string{"red"}); errors.Is(err, tags.ErrUnsupported) {
		t.Skip("no tags on this drive")
	}
	tags.Set(filepath.Join(dir, "2025", "trip", "b.jpg"), []string{"red", "blue"})
	tags.Set(filepath.Join(dir, "notes.txt"), []string{"red"})
	a := duApp(t, dir)
	p := a.panels[0]
	sf := config.SmartFolder{Name: "Rejected photos", Root: vfs.FromOS(dir), Query: "#red type:photo"}
	a.cfg.SmartFolders = []config.SmartFolder{sf}
	uiDoWait(func() { a.openSmartFolder(sf) })
	waitLoaded(t, p)
	if got := tabNames(a, p); len(got) != 2 || got[0] != "2024/a.jpg" || got[1] != "2025/trip/b.jpg" {
		t.Fatalf("got %v", got)
	}
	uiDoWait(func() {
		if p.tab().item.Text != "⚲ Rejected photos" {
			t.Errorf("tab %q", p.tab().item.Text)
		}
		if got := p.tab().tags["2025/trip/b.jpg"]; len(got) != 2 {
			t.Errorf("dots: %v", got)
		}
	})
	// a new reject shows up on Ctrl+R
	tags.Set(filepath.Join(dir, "2025", "c.png"), []string{"red"})
	uiDoWait(func() { p.reload() })
	waitLoaded(t, p)
	if got := tabNames(a, p); len(got) != 3 {
		t.Fatalf("after the reload %v", got)
	}
	// saved with the tab, back after a restart
	var st config.PanelState
	uiDoWait(func() { st = a.panelState(p) })
	if len(st.Tabs) != 1 || st.Tabs[0].Smart != "Rejected photos" {
		t.Fatalf("state %+v", st)
	}
	// Alt+B leaves it, into the folder of the file under the cursor
	uiDoWait(func() {
		for i, e := range p.tab().items {
			if e.Name == "2025/trip/b.jpg" {
				p.tab().cursor = i
			}
		}
		a.toggleFlat()
	})
	waitLoaded(t, p)
	uiDoWait(func() {
		tb := p.tab()
		if tb.smart != nil || tb.flat || tb.path != vfs.FromOS(filepath.Join(dir, "2025", "trip")) {
			t.Errorf("left into %s smart=%v flat=%v", tb.path, tb.smart != nil, tb.flat)
		}
	})
}
