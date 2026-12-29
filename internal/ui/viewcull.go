package ui

import (
	"fmt"
	"strings"
	"time"

	"twinfm/internal/ops"
	"twinfm/internal/tags"
	"twinfm/internal/vfs"
)

// Culling in the picture viewer: P keeps (green), X rejects (red),
// Ctrl+Alt+1…7 any colour, all on the picture shown; Del moves it to the
// trash after the question and shows the next; S plays a slideshow, + and
// - change its pace.

var showPaces = []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 5 * time.Second, 8 * time.Second, 15 * time.Second}

// cullPath is the picture shown, on this computer ("" elsewhere).
func (v *viewer) cullPath() string {
	lp, ok := v.fs.(vfs.LocalPather)
	if !ok {
		return ""
	}
	return lp.LocalPath(v.path)
}

func (v *viewer) imageTags() []string {
	if p := v.cullPath(); p != "" {
		l, _ := tags.Get(p)
		return l
	}
	return nil
}

// toggleImageTag puts or takes a colour on the picture shown, and on its
// row when a panel shows its folder.
func (v *viewer) toggleImageTag(colour string) {
	path := v.cullPath()
	if path == "" {
		v.status.SetText(tr("Tags are kept on files on this computer's drives, not on servers or in archives."))
		return
	}
	change := func(l []string) []string {
		if tags.Has(l, colour) {
			return tags.Without(l, colour)
		}
		return tags.With(l, colour)
	}
	dir := v.fs.Parent(v.path)
	for _, p := range v.a.panels {
		if t := p.tab(); t != nil && t.fs == v.fs && t.path == dir && len(t.stack) == 0 {
			v.a.applyTags(p, []string{path}, []string{v.entry.Name}, change)
			v.updateTitle()
			return
		}
	}
	old, err := tags.Get(path)
	if err == nil {
		err = tags.Set(path, change(old))
	}
	if err != nil {
		v.status.SetText(err.Error())
		return
	}
	v.updateTitle()
}

// tagsText is the picture's tags for the title: "  ● Red · Green".
func (v *viewer) tagsText() string {
	l := v.imageTags()
	if len(l) == 0 {
		return ""
	}
	var ws []string
	for _, t := range l {
		ws = append(ws, tagLabel(t))
	}
	return "   ● " + strings.Join(ws, " · ")
}

// deleteImage moves the picture shown to the trash (after the question)
// and shows the next one.
func (v *viewer) deleteImage() {
	e, path, idx := v.entry, v.path, v.imgIdx
	v.a.deleteItemsThen(v.fs, []ops.Item{{Path: path, Entry: e}}, false, true, func() {
		if _, err := v.fs.Stat(path); err == nil {
			v.w.focus()
			return // not deleted
		}
		v.a.refreshBoth()
		if v.w.closed {
			return
		}
		if len(v.images) <= 1 {
			v.w.Close()
			return
		}
		v.images = append(v.images[:idx:idx], v.images[idx+1:]...)
		next := min(idx, len(v.images)-1)
		v.imgIdx = -1 // gotoImage loads even the same index
		v.gotoImage(next)
		v.w.focus()
	}, func() { v.w.focus() })
}

// toggleShow starts or stops the slideshow.
func (v *viewer) toggleShow() {
	if v.showStop != nil {
		close(v.showStop)
		v.showStop = nil
		v.updateTitle()
		return
	}
	if len(v.images) < 2 {
		return
	}
	stop := make(chan struct{})
	v.showStop = stop
	pace := v.pace
	go func() {
		t := time.NewTimer(showPaces[pace])
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				uiDo(func() {
					if v.showStop == stop && !v.w.closed {
						v.stepImage(1)
					}
				})
				pace = v.pace
				t.Reset(showPaces[pace])
			}
		}
	}()
	v.updateTitle()
}

func (v *viewer) stopShow() {
	if v.showStop != nil {
		close(v.showStop)
		v.showStop = nil
	}
}

func (v *viewer) changePace(d int) {
	v.pace = max(0, min(len(showPaces)-1, v.pace+d))
	v.updateTitle()
}

func (v *viewer) showText() string {
	if v.showStop == nil {
		return ""
	}
	return fmt.Sprintf(tr("   ▶ slideshow, %d s"), int(showPaces[v.pace]/time.Second))
}

// cullKeys sets the viewer's Ctrl+Alt+1…7 to the picture shown.
func (v *viewer) cullKeys() {
	for i, c := range tags.Colours {
		c := c
		v.w.shortcuts[fmt.Sprintf("Ctrl+Alt+%d", i+1)] = func() {
			if v.mode == "image" && v.fontInfo == "" {
				v.toggleImageTag(c)
			}
		}
	}
}
