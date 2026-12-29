package ui

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"math"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/picdiff"
	"twinfm/internal/pics"
	"twinfm/internal/vfs"
)

// Comparing two pictures (Ctrl+Shift+F3 on two pictures): side by side,
// one over the other with a dividing line to move, and the pixels that
// differ in red.

const (
	picDiffLimit = 300 << 20 // bytes of a file
	picDiffMost  = 40e6      // pixels compared at full size; bigger ones are made smaller
	picSlideMost = 1600      // the slider's picture, on its longer side
)

type picSide struct {
	name   string
	size   int64
	format string
	img    image.Image
	data   []byte
}

type picDiffView struct {
	a      *App
	frame  *docFrame
	l, r   picSide
	res    picdiff.Result
	sa, sb *image.NRGBA // the slider's copies
	at     float64
	mode   string

	body   *fyne.Container
	modes  *widget.RadioGroup
	slider *widget.Slider
	split  *canvas.Image
	info   *widget.Label
}

func readPicture(f vfs.FS, p string) (picSide, error) {
	r, err := f.Open(p)
	if err != nil {
		return picSide{}, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, picDiffLimit+1))
	if err != nil {
		return picSide{}, err
	}
	if len(b) > picDiffLimit {
		return picSide{}, fmt.Errorf(tr("%s is too large to compare (more than %s)"), vfs.Base(p), humanSize(picDiffLimit))
	}
	img, format, err := pics.DecodeShown(b)
	if err != nil {
		return picSide{}, fmt.Errorf("%s: %w", vfs.Base(p), err)
	}
	return picSide{name: vfs.Base(p), size: int64(len(b)), format: format, img: img, data: b}, nil
}

func (a *App) comparePictures(f0 vfs.FS, p0 string, f1 vfs.FS, p1 string) {
	a.runQuick(tr("Comparing the pictures…"), func() (func(), error) {
		l, err := readPicture(f0, p0)
		if err != nil {
			return nil, err
		}
		r, err := readPicture(f1, p1)
		if err != nil {
			return nil, err
		}
		if l.name == r.name {
			l.name = vfs.Base(f0.Parent(p0)) + "/" + l.name
			r.name = vfs.Base(f1.Parent(p1)) + "/" + r.name
		}
		v := &picDiffView{a: a, l: l, r: r, at: 0.5, mode: "split"}
		la, rb := l.img, r.img
		if w, h := la.Bounds().Dx(), la.Bounds().Dy(); float64(w)*float64(h) > picDiffMost {
			k := float64(w) * float64(h) / picDiffMost
			sw, sh := picdiff.Fit(w, h, int(float64(max(w, h))/math.Sqrt(k)))
			la, rb = picdiff.RGBA(la, sw, sh), picdiff.RGBA(rb, sw, sh)
		}
		v.res = picdiff.Compare(la, rb)
		sw, sh := picdiff.Fit(l.img.Bounds().Dx(), l.img.Bounds().Dy(), picSlideMost)
		v.sa, v.sb = picdiff.RGBA(l.img, sw, sh), picdiff.RGBA(r.img, sw, sh)
		return func() { v.show() }, nil
	})
}

func (v *picDiffView) show() {
	a := v.a
	fr := newDocFrame(a)
	fr.owner = v
	v.frame = fr
	closeB := widget.NewButtonWithIcon("", theme.CancelIcon(), fr.Close)
	closeB.Importance = widget.LowImportance
	names := map[string]string{tr("Side by side"): "side", tr("Slider"): "split", tr("Difference"): "diff"}
	v.modes = widget.NewRadioGroup([]string{tr("Side by side"), tr("Slider"), tr("Difference")}, func(s string) {
		if m, ok := names[s]; ok && m != v.mode {
			v.setMode(m)
		}
		fr.Unfocus()
	})
	v.modes.Horizontal = true
	v.modes.Required = true
	v.modes.SetSelected(tr("Slider"))
	header, _ := docHeader(fmt.Sprintf(tr("Pictures: %s and %s"), v.l.name, v.r.name), v.modes, closeB)
	v.slider = widget.NewSlider(0, 100)
	v.slider.Value = v.at * 100
	v.slider.OnChanged = func(f float64) { v.at = f / 100; v.drawSplit() }
	v.split = canvas.NewImageFromImage(nil)
	v.split.FillMode = canvas.ImageFillContain
	v.info = widget.NewLabel(v.describe())
	v.info.Wrapping = fyne.TextWrapWord
	v.body = container.NewStack()
	fr.SetContent(container.NewBorder(header, v.info, nil, nil, v.body))
	fr.onKey = func(ev *fyne.KeyEvent) {
		switch ev.Name {
		case fyne.KeyEscape, fyne.KeyF3, fyne.KeyF10:
			fr.Close()
		case fyne.KeyLeft:
			v.slider.SetValue(max(0, v.slider.Value-5))
		case fyne.KeyRight:
			v.slider.SetValue(min(100, v.slider.Value+5))
		}
	}
	fr.onRune = func(r rune) {
		if i := int(r - '1'); i >= 0 && i < 3 {
			v.modes.SetSelected(v.modes.Options[i])
		}
	}
	a.activePanel().other().openDoc(fr)
	fr.toggleMaximize() // two pictures need the width
	v.setMode("split")
	fr.focus()
}

func (v *picDiffView) setMode(m string) {
	v.mode = m
	pic := func(img image.Image, label string) fyne.CanvasObject {
		c := canvas.NewImageFromImage(img)
		c.FillMode = canvas.ImageFillContain
		c.ScaleMode = canvas.ImageScaleFastest
		l := widget.NewLabel(label)
		l.Alignment = fyne.TextAlignCenter
		l.Truncation = fyne.TextTruncateEllipsis
		return container.NewBorder(l, nil, nil, nil, c)
	}
	var o fyne.CanvasObject
	switch m {
	case "side":
		o = container.NewGridWithColumns(2, pic(v.l.img, v.l.name), pic(v.r.img, v.r.name))
	case "diff":
		o = pic(v.res.Picture, tr("Red: changed areas; faint yellow: changed a little or in specks (compression); grey: the same"))
	default:
		v.drawSplit()
		names := widget.NewLabel(fmt.Sprintf(tr("← %s   |   %s →   (← → or the slider moves the line; 1 2 3 switch the view)"), v.l.name, v.r.name))
		names.Alignment = fyne.TextAlignCenter
		names.Truncation = fyne.TextTruncateEllipsis
		o = container.NewBorder(names, v.slider, nil, nil, v.split)
	}
	v.body.Objects = []fyne.CanvasObject{o}
	v.body.Refresh()
}

func (v *picDiffView) drawSplit() {
	v.split.Image = picdiff.Split(v.sa, v.sb, v.at)
	v.split.Refresh()
}

func (v *picDiffView) describe() string {
	side := func(s picSide) string {
		b := s.img.Bounds()
		return fmt.Sprintf("%s: %d×%d %s, %s", s.name, b.Dx(), b.Dy(), s.format, humanSize(s.size))
	}
	r := v.res
	total := r.W * r.H
	var what string
	switch {
	case bytes.Equal(v.l.data, v.r.data):
		what = tr("The two files are the same, byte for byte.")
	case r.Differ == 0:
		what = tr("Every pixel is the same; the files differ only in how they are kept (format, compression, metadata).")
	case r.Visibly == 0:
		what = fmt.Sprintf(tr("No changed area: %d pixels (%.2f%%) differ, by at most %d of 255, or only in specks, as compression does."), r.Differ, 100*float64(r.Differ)/float64(total), r.MaxDelta)
	default:
		what = fmt.Sprintf(tr("%d pixels (%.2f%%) changed visibly, in %s; the largest at x %d–%d, y %d–%d. %d differ at all, most a little (compression)."),
			r.Visibly, 100*float64(r.Visibly)/float64(total), plural(r.Areas, "area"), r.Biggest.Min.X, r.Biggest.Max.X-1, r.Biggest.Min.Y, r.Biggest.Max.Y-1, r.Differ)
	}
	if r.W != v.l.img.Bounds().Dx() {
		what += " " + fmt.Sprintf(tr("(Compared at %d×%d: the pictures are very large.)"), r.W, r.H)
	}
	if r.Scaled {
		what += " " + tr("The sizes differ: the right one was scaled to the left one's size to compare.")
	}
	return tr("Left") + " " + side(v.l) + "   " + tr("Right") + " " + side(v.r) + "\n" + what
}
