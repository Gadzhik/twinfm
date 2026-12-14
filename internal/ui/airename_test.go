package ui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
	"twinfm/internal/vfs"
)

func TestAIBatchRename(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test")
	srv := aitest.New(`{"renames":[{"old":"IMG_0001.JPG","new":"Trip 01.jpg"},{"old":"IMG_0002.JPG","new":"Trip 02.jpg"},{"old":"notes.txt","new":"notes.txt"}],"note":"notes.txt is not a photo: kept."}`)
	defer srv.Close()
	ai.TestOptions = srv.Options()
	defer func() { ai.TestOptions = nil }()
	dir := t.TempDir()
	for _, n := range []string{"IMG_0001.JPG", "IMG_0002.JPG", "notes.txt"} {
		put(t, filepath.Join(dir, n), []byte(n))
	}
	a := duApp(t, dir)
	a.cfg.AISendOK = true
	p := a.panels[0]
	uiDoWait(func() {
		for _, e := range p.tab().items {
			if e.Name != ".." {
				p.tab().sel[e.Name] = true
			}
		}
		a.batchRename()
	})
	var describe *dlgEntry
	var mask *dlgEntry
	var preview *widget.List
	var errLbl []*widget.Label
	uiDoWait(func() {
		for _, o := range a.win.Canvas().Overlays().List() {
			for _, c := range test.LaidOutObjects(o) {
				switch x := c.(type) {
				case *dlgEntry:
					if strings.Contains(x.PlaceHolder, "describe the new names") {
						describe = x
					}
					if x.Text == "[N].[E]" {
						mask = x
					}
				case *widget.List:
					preview = x
				case *widget.Label:
					errLbl = append(errLbl, x)
				}
			}
		}
	})
	if describe == nil || mask == nil || preview == nil {
		t.Fatal("dialog parts not found")
	}
	uiDoWait(func() { describe.SetText("photos as Trip NN"); describe.onEnter() })
	waitFor(t, func() bool { return len(srv.Requests()) == 1 })
	req := srv.Requests()[0].Text()
	for _, want := range []string{"Description: photos as Trip NN", "IMG_0001.JPG\t12\t", "notes.txt\t9\t"} {
		if !strings.Contains(req, want) {
			t.Errorf("request lacks %q:\n%s", want, req)
		}
	}
	note := func() string {
		s := ""
		uiDoWait(func() {
			for _, l := range errLbl {
				if strings.Contains(l.Text, "Names by Claude") {
					s = l.Text
				}
			}
		})
		return s
	}
	waitFor(t, func() bool { return strings.Contains(note(), "not a photo") })
	// the mask goes back to the rules; Claude again, then Rename
	uiDoWait(func() { mask.SetText("[N]_x.[E]") })
	if note() != "" {
		t.Error("the rules did not take over again")
	}
	uiDoWait(func() { describe.onEnter() })
	waitFor(t, func() bool { return len(srv.Requests()) == 2 && note() != "" })
	tapButton(t, a, "Rename")
	waitFor(t, func() bool {
		es, _ := os.ReadDir(dir)
		var names []string
		for _, e := range es {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		return strings.Join(names, ",") == "Trip 01.jpg,Trip 02.jpg,notes.txt"
	})
}

func TestCopiedExamples(t *testing.T) {
	es := []vfs.Entry{{Name: "IMG_1.jpg"}, {Name: "IMG_2.jpg"}, {Name: "IMG_3.jpg"}}
	got := copiedExamples("date and town, then what it shows: 2025-07-14-Sochi-mountains.jpg", es,
		[]string{"2025-07-14-sochi-mountains.jpg", "cat.jpg", "IMG_3.jpg"})
	if strings.Join(got, ",") != "2025-07-14-sochi-mountains.jpg" {
		t.Fatal(got)
	}
}

func TestApplyAIRename(t *testing.T) {
	var ans aiRename
	ans.Renames = append(ans.Renames, aiRenameItem{Old: "a.txt", New: " b.txt "}, aiRenameItem{Old: "ghost", New: "x"},
		aiRenameItem{Old: "IMG_1.jpg", New: "red-apple"}, aiRenameItem{Old: "Docs", New: "papers"}, aiRenameItem{Old: "IMG_2.jpg", New: "cat.png"})
	es := []vfs.Entry{{Name: "a.txt"}, {Name: "c.txt"}, {Name: "IMG_1.jpg"}, {Name: "Docs", IsDir: true}, {Name: "IMG_2.jpg"}}
	got := applyAIRename(es, ans)
	// a name given without its extension keeps the old one; a folder,
	// and a name with another extension (the user may have asked), as given
	if strings.Join(got, ",") != "b.txt,c.txt,red-apple.jpg,papers,cat.png" {
		t.Fatal(got)
	}
}
