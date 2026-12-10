package ui

import (
	"os"
	"strings"
	"testing"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/containers"
	"twinfm/internal/containers/containerstest"
)

// tapButton taps the button labelled text in the dialogs on top.
func tapButton(t *testing.T, a *App, text string) {
	t.Helper()
	var b *widget.Button
	waitFor(t, func() bool {
		uiDoWait(func() {
			for _, o := range a.win.Canvas().Overlays().List() {
				for _, c := range test.LaidOutObjects(o) {
					if x, ok := c.(*widget.Button); ok && x.Text == text {
						b = x
					}
				}
			}
		})
		return b != nil
	})
	uiDoWait(func() { b.OnTapped() })
}

func TestImagesView(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FAKE_DOCKER_DIR", dir)
	exe, _ := os.Executable()
	containers.TestPath = exe
	defer func() { containers.TestPath = "" }()
	if err := containerstest.Setup(dir, []containerstest.Ctr{
		{ID: "aaa111", Name: "web", Image: "nginx:1.27", State: "running", Volumes: []string{"webdata"}},
	}); err != nil {
		t.Fatal(err)
	}
	containerstest.SetupImages(dir, []containerstest.Img{
		{ID: "111aaa222bbb", Repo: "nginx", Tag: "1.27", Size: "190MB"},
		{ID: "777aaa888bbb", Repo: "alpine", Tag: "3.20", Size: "8MB"},
	}, []containerstest.Vol{{Name: "webdata"}, {Name: "old"}})

	a := duApp(t, t.TempDir())
	eng, _ := containers.Detect()
	var cv *ctrView
	uiDoWait(func() { cv = a.openContainers(eng) })
	panel := cv.frame.panel
	uiDoWait(func() { cv.frame.onRune('2') })
	var v *resView
	uiDoWait(func() { v, _ = panel.doc.owner.(*resView) })
	if v == nil || v.kind != "images" {
		t.Fatal("2 did not open the images")
	}
	waitFor(t, func() bool {
		n := 0
		uiDoWait(func() { n = len(v.images) })
		return n == 2
	})
	uiDoWait(func() {
		if v.images[0].Ref() != "nginx:1.27" || !strings.Contains(v.status.Text, "2 images, 1 not used") {
			t.Fatalf("%+v %q", v.images, v.status.Text)
		}
	})
	// an image in use is not removed; an unused one is, after asking
	uiDoWait(func() { v.remove() })
	uiDoWait(func() { dismissTop(a.win) })
	uiDoWait(func() { v.list.Select(1); v.remove() })
	tapButton(t, a, "Remove")
	waitFor(t, func() bool {
		n := 0
		uiDoWait(func() { n = len(v.images) })
		return n == 1
	})
	for _, c := range containerstest.Calls(dir) {
		if strings.HasPrefix(c, "image_rm_nginx") {
			t.Errorf("image in use removed: %s", c)
		}
	}
	// Claude gets the list with who uses what
	var ask *askView
	uiDoWait(func() { ask = v.askClaude() })
	if !strings.Contains(ask.context, "nginx:1.27\t190MB\t2 weeks ago\tweb") {
		t.Fatalf("material %q", ask.context)
	}
	uiDoWait(func() { ask.frame.Close() })

	// 3: volumes
	uiDoWait(func() { v.frame.onRune('3') })
	var vv *resView
	uiDoWait(func() { vv, _ = panel.doc.owner.(*resView) })
	waitFor(t, func() bool {
		n := 0
		uiDoWait(func() { n = len(vv.vols) })
		return n == 2
	})
	uiDoWait(func() {
		if vv.kind != "volumes" || vv.vols[0].Name != "webdata" || len(vv.vols[0].Users) != 1 {
			t.Fatalf("%+v", vv.vols)
		}
	})
	// 1: back to the containers
	uiDoWait(func() { vv.frame.onRune('1') })
	uiDoWait(func() {
		if _, ok := panel.doc.owner.(*ctrView); !ok {
			t.Fatal("1 did not go back to the containers")
		}
		panel.doc.Close()
	})
}
