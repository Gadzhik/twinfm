package ui

import (
	"errors"
	"fmt"
	"image/color"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/carve"
)

// What hides inside a file: embedded files, data after its end, and its
// entropy along the way.

const carveLimit = 512 << 20

type carveView struct {
	a     *App
	from  *Panel
	frame *docFrame
	path  string
	size  int64
	items []carve.Found
	sel   int
	list  *docList
}

var carveExt = map[string]string{"PNG picture": ".png", "JPEG picture": ".jpg", "GIF picture": ".gif", "ZIP archive (also docx, xlsx, jar, apk)": ".zip",
	"gzip data": ".gz", "7-Zip archive": ".7z", "RAR archive": ".rar", "xz data": ".xz", "bzip2 data": ".bz2", "PDF document": ".pdf",
	"ELF program": ".elf", "Windows program (PE)": ".exe", "SQLite database": ".sqlite", "Ogg audio/video": ".ogg", "PEM block (a key or certificate)": ".pem", "tar archive": ".tar"}

func carveKind(k string) string {
	switch k {
	case "data after the end":
		return tr("data after the end")
	case "PNG picture":
		return tr("PNG picture")
	case "JPEG picture":
		return tr("JPEG picture")
	case "GIF picture":
		return tr("GIF picture")
	case "ZIP archive (also docx, xlsx, jar, apk)":
		return tr("ZIP archive (also docx, xlsx, jar, apk)")
	case "PDF document":
		return tr("PDF document")
	case "ELF program":
		return tr("ELF program")
	case "Windows program (PE)":
		return tr("Windows program (PE)")
	case "SQLite database":
		return tr("SQLite database")
	case "PEM block (a key or certificate)":
		return tr("PEM block (a key or certificate)")
	case "tar archive":
		return tr("tar archive")
	case "7-Zip archive":
		return tr("7-Zip archive")
	case "RAR archive":
		return tr("RAR archive")
	case "Ogg audio/video":
		return tr("Ogg audio/video")
	case "gzip data":
		return tr("gzip data")
	case "xz data":
		return tr("xz data")
	case "bzip2 data":
		return tr("bzip2 data")
	}
	return k
}

func (a *App) showCarve() {
	p := a.activePanel()
	t := p.tab()
	if t == nil {
		return
	}
	dir, ok := p.currentDirLocal()
	e, has := t.current()
	if !ok || !has || e.IsDir || e.Name == ".." {
		a.showError(errors.New(tr("Put the cursor on a file on this computer.")))
		return
	}
	path := filepath.Join(dir, e.Name)
	items, err := carve.Scan(path, carveLimit)
	if err != nil {
		a.showError(err)
		return
	}
	ent, size, err := carve.Entropy(path, 200, carveLimit)
	if err != nil {
		a.showError(err)
		return
	}
	v := &carveView{a: a, from: p, path: path, size: size, items: items}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	low := func(b *widget.Button) *widget.Button { b.Importance = widget.LowImportance; return b }
	header, _ := docHeader(tr("Inside — ")+e.Name,
		low(widget.NewButtonWithIcon(tr("Copy out"), theme.DownloadIcon(), v.extract)),
		low(widget.NewButtonWithIcon("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() })),
		low(widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close)))
	v.list = newDocList(f,
		func() int { return len(v.items) },
		func() fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			l := o.(*widget.Label)
			it := v.items[i]
			s := fmt.Sprintf("0x%08x  (%d)  %s", it.Offset, it.Offset, carveKind(it.Kind))
			if it.End > it.Offset {
				s += "  ·  " + humanSize(it.End-it.Offset)
			}
			if it.Kind == "data after the end" {
				s += "  ·  " + tr("viewers ignore these bytes: a common hiding place")
				l.Importance = widget.WarningImportance
			} else {
				l.Importance = widget.MediumImportance
			}
			l.SetText(s)
			l.Refresh()
		},
	)
	v.list.OnSelected = func(i widget.ListItemID) { v.sel = i; f.Unfocus() }
	high := 0
	for _, x := range ent {
		if x > 7.5 {
			high++
		}
	}
	note := widget.NewLabel(fmt.Sprintf(tr("Entropy along the file (%s), from 0 (empty) to 8 bits a byte; red parts above 7.5 are compressed or encrypted: %d of %d. Enter or \"Copy out\": the selected part into the other panel's folder."), humanSize(size), high, len(ent)))
	note.Wrapping = fyne.TextWrapWord
	var body fyne.CanvasObject = v.list
	if len(items) == 0 {
		body = centered(tr("No embedded files found."))
	}
	f.SetContent(container.NewBorder(container.NewVBox(header, entropyChart(ent), note), nil, nil, nil, body))
	f.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape:
			f.Close()
		case fyne.KeyReturn, fyne.KeyEnter:
			v.extract()
		case fyne.KeyUp, fyne.KeyDown:
			if len(v.items) == 0 {
				return
			}
			d := 1
			if ev.Name == fyne.KeyUp {
				d = -1
			}
			v.sel = max(0, min(len(v.items)-1, v.sel+d))
			v.list.Select(v.sel)
			v.list.ScrollTo(v.sel)
		}
	}
	p.other().openDoc(f)
	f.focus()
	if len(items) > 0 {
		v.list.Select(0)
	}
}

// entropyChart draws a bar a block.
func entropyChart(ent []float64) fyne.CanvasObject {
	const h = 60
	bars := make([]fyne.CanvasObject, len(ent))
	for i, e := range ent {
		c := color.NRGBA{R: 0x4a, G: 0x90, B: 0xd9, A: 0xff}
		if e > 7.5 {
			c = color.NRGBA{R: 0xd9, G: 0x4a, B: 0x4a, A: 0xff}
		}
		r := canvas.NewRectangle(c)
		bars[i] = r
	}
	lay := &entropyLayout{ent: ent, h: h}
	return container.New(lay, bars...)
}

type entropyLayout struct {
	ent []float64
	h   float32
}

func (l *entropyLayout) MinSize([]fyne.CanvasObject) fyne.Size { return fyne.NewSize(100, l.h) }

func (l *entropyLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	if len(objs) == 0 {
		return
	}
	w := size.Width / float32(len(objs))
	for i, o := range objs {
		bh := float32(l.ent[i]/8) * size.Height
		o.Move(fyne.NewPos(float32(i)*w, size.Height-bh))
		o.Resize(fyne.NewSize(max(w-1, 1), bh))
	}
}

func (v *carveView) extract() {
	if v.sel < 0 || v.sel >= len(v.items) {
		return
	}
	it := v.items[v.sel]
	other := v.from.other()
	dir, ok := other.currentDirLocal()
	if !ok {
		dir = filepath.Dir(v.path)
	}
	base := strings.TrimSuffix(filepath.Base(v.path), filepath.Ext(v.path))
	ext := carveExt[it.Kind]
	if ext == "" {
		ext = ".bin"
	}
	dst := filepath.Join(dir, fmt.Sprintf("%s.%x%s", base, it.Offset, ext))
	n, err := carve.Extract(v.path, it.Offset, it.End, dst)
	if err != nil {
		v.a.showError(err)
		return
	}
	v.a.setStatusNote(fmt.Sprintf(tr("Copied out %s: %s"), humanSize(n), filepath.Base(dst)))
	v.a.refreshBoth()
	v.frame.focus()
}
