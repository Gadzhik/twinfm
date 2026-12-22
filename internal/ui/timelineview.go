package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/timeline"
	"twinfm/internal/vfs"
)

// A forensic timeline of a folder: when files were modified, read,
// changed and created, filtered to a window, with the bursts shown.

type timelineView struct {
	a      *App
	from   *Panel
	frame  *docFrame
	r      *timeline.Result
	evs    []timeline.Event
	list   *docList
	sel    int
	start  *dlgEntry
	end    *dlgEntry
	kinds  [4]*widget.Check
	odd    *widget.Check
	chart  *fyne.Container
	status *widget.Label
}

func (a *App) showTimeline() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	if !ok {
		a.showError(errors.New(tr("Open a folder on this computer: the timeline reads its files.")))
		return
	}
	if e, has := t.current(); has && e.IsDir && e.Name != ".." {
		dir = filepath.Join(dir, e.Name)
	}
	a.runQuick(fmt.Sprintf(tr("Reading the times of the files in %s…"), dir), func() (func(), error) {
		r, err := timeline.Walk(context.Background(), dir, timeline.Options{})
		if err != nil && r == nil {
			return nil, err
		}
		return func() { a.timelineDoc(p, r) }, nil
	})
}

func parseWhen(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	for _, l := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf(tr("%q: write the time as 2026-12-21 or 2026-12-21 14:30"), s)
}

func (a *App) timelineDoc(p *Panel, r *timeline.Result) {
	v := &timelineView{a: a, from: p, r: r}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	v.start, v.end = newDlgEntry(), newDlgEntry()
	v.start.onEsc, v.end.onEsc = f.Close, f.Close // Escape closes the view from a field too
	v.start.SetPlaceHolder(tr("from: 2026-12-21 14:00"))
	v.end.SetPlaceHolder(tr("to: 2026-12-21 15:00"))
	labels := [4]string{tr("modified (m)"), tr("read (a)"), tr("metadata changed (c)"), tr("created (b)")}
	for i := range v.kinds {
		v.kinds[i] = widget.NewCheck(labels[i], func(bool) { v.apply() })
		v.kinds[i].SetChecked(i != 1) // the read times mostly mean nothing (relatime)
	}
	v.odd = widget.NewCheck(tr("only stamps that look set by hand"), func(bool) { v.apply() })
	v.start.OnSubmitted = func(string) { v.apply() }
	v.end.OnSubmitted = func(string) { v.apply() }
	v.status = widget.NewLabel("")
	v.status.Wrapping = fyne.TextWrapWord
	v.chart = container.New(&barsLayout{h: 50})
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Timeline — ")+r.Root,
		low(widget.NewButtonWithIcon(tr("Show"), theme.SearchIcon(), v.apply)),
		low(widget.NewButtonWithIcon(tr("Save CSV"), theme.DocumentSaveIcon(), func() { v.save("csv") })),
		low(widget.NewButtonWithIcon(tr("Save body file"), theme.DocumentSaveIcon(), func() { v.save("body") })),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.list = newDocList(f,
		func() int { return len(v.evs) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			e := v.evs[i]
			s := fmt.Sprintf("%s  %s  %8s  %s", e.Time.Local().Format("2006-01-02 15:04:05"), e.Flags, humanSize(e.File.Size), e.File.Path)
			l.Importance = widget.MediumImportance
			if e.File.Odd != "" {
				s += "  ·  " + tr(e.File.Odd)
				l.Importance = widget.WarningImportance
			}
			l.SetText(s)
		})
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	controls := container.NewVBox(
		container.NewGridWithColumns(2, v.start, v.end),
		container.NewHBox(v.kinds[0], v.kinds[1], v.kinds[2], v.kinds[3], v.odd),
		v.chart, v.status)
	f.SetContent(container.NewBorder(container.NewVBox(header, controls), nil, nil, nil, v.list))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			if v.sel >= 0 && v.sel < len(v.evs) {
				fp := v.evs[v.sel].File.Path
				p.navigate(a.local, vfs.FromOS(filepath.Dir(fp)), nil, filepath.Base(fp))
				p.showFiles()
			}
		case fyne.KeyUp, fyne.KeyDown:
			if len(v.evs) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			v.sel = max(0, min(len(v.evs)-1, v.sel+d))
			v.list.Select(v.sel)
			v.list.ScrollTo(v.sel)
		}
	}
	p.other().openDoc(f)
	v.apply()
	f.focus()
}

func (v *timelineView) apply() {
	if v.list == nil {
		return
	}
	from, err := parseWhen(v.start.Text)
	if err == nil {
		var to time.Time
		if to, err = parseWhen(v.end.Text); err == nil {
			if len(strings.TrimSpace(v.end.Text)) == len("2006-01-02") {
				to = to.Add(24*time.Hour - time.Nanosecond) // the whole day
			}
			kinds := ""
			for i, c := range v.kinds {
				if c.Checked {
					kinds += string("macb"[i])
				}
			}
			if kinds == "" {
				kinds = "m"
			}
			evs := v.r.Events(from, to, kinds)
			if v.odd.Checked {
				var o []timeline.Event
				for _, e := range evs {
					if e.File.Odd != "" {
						o = append(o, e)
					}
				}
				evs = o
			}
			v.evs = evs
		}
	}
	if err != nil {
		v.status.SetText(err.Error())
		return
	}
	v.fillChart()
	odd := 0
	for _, f := range v.r.Files {
		if f.Odd != "" {
			odd++
		}
	}
	s := fmt.Sprintf(tr("%d files, %d moments shown, %d with stamps that look set by hand."), len(v.r.Files), len(v.evs), odd)
	if !v.r.Birth {
		s += " " + tr("This file system keeps no creation times.")
	}
	if v.r.Truncated {
		s += " " + tr("Only the first 2 million files were read.")
	}
	if v.r.Errors > 0 {
		s += " " + fmt.Sprintf(tr("%d could not be read."), v.r.Errors)
	}
	s += " " + tr("The bars count moments by day (by hour within three days): a burst is worth a look. Enter shows the file.")
	v.status.SetText(s)
	v.sel = 0
	v.list.Refresh()
	if len(v.evs) > 0 {
		v.list.Select(0)
		v.list.ScrollTo(0)
	}
}

func (v *timelineView) fillChart() {
	v.chart.Objects = nil
	if len(v.evs) == 0 {
		v.chart.Refresh()
		return
	}
	step := 24 * time.Hour
	if v.evs[len(v.evs)-1].Time.Sub(v.evs[0].Time) <= 72*time.Hour {
		step = time.Hour
	}
	bs := timeline.Histogram(v.evs, step)
	if len(bs) > 300 { // keep the busiest stretches readable: merge neighbours
		k := (len(bs) + 299) / 300
		var m []timeline.Bucket
		for i := 0; i < len(bs); i += k {
			b := bs[i]
			for j := i + 1; j < min(i+k, len(bs)); j++ {
				b.Count += bs[j].Count
			}
			m = append(m, b)
		}
		bs = m
	}
	most := 1
	for _, b := range bs {
		most = max(most, b.Count)
	}
	l := v.chart.Layout.(*barsLayout)
	l.vals = nil
	for _, b := range bs {
		l.vals = append(l.vals, float32(b.Count)/float32(most))
		v.chart.Objects = append(v.chart.Objects, canvas.NewRectangle(color.NRGBA{R: 0x4a, G: 0x90, B: 0xd9, A: 0xff}))
	}
	v.chart.Refresh()
}

type barsLayout struct {
	vals []float32
	h    float32
}

func (l *barsLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(100, l.h) }

func (l *barsLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	if len(objs) == 0 {
		return
	}
	w := size.Width / float32(len(objs))
	for i, o := range objs {
		bh := max(l.vals[i]*size.Height, 1)
		o.Move(fyne.NewPos(float32(i)*w, size.Height-bh))
		o.Resize(fyne.NewSize(max(w-1, 1), bh))
	}
}

func (v *timelineView) save(kind string) {
	dir, ok := v.from.other().currentDirLocal()
	if !ok {
		dir = v.r.Root
	}
	var b bytes.Buffer
	name := "timeline-" + time.Now().Format("20060102-150405")
	if kind == "csv" {
		timeline.WriteCSV(&b, v.evs)
		name += ".csv"
	} else {
		timeline.WriteBody(&b, v.r.Files)
		name += ".body"
	}
	dst := filepath.Join(dir, name)
	fh, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err == nil {
		_, err = fh.Write(b.Bytes())
		if cerr := fh.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		v.a.showError(err)
		return
	}
	v.a.setStatusNote(fmt.Sprintf(tr("Saved %s: %s"), humanSize(int64(b.Len())), name))
	v.a.refreshBoth()
}
