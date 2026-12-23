package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/geo"
	"twinfm/internal/pics"
	"twinfm/internal/vfs"
)

// showExif shows the EXIF data of the picture in the viewer.
func (v *viewer) showExif() {
	e, err := pics.ReadExif(bytes.NewReader(v.data))
	msg := tr("This picture has no EXIF data.")
	if err == nil {
		if ls := e.Lines(); len(ls) > 0 {
			for i, l := range ls {
				k, val, _ := strings.Cut(l, ": ")
				ls[i] = tr(k) + ": " + val
			}
			if e.HasGPS {
				if n, ok := geo.Nearest(e.Lat, e.Lon); ok {
					ls = append(ls, tr("Place")+": "+placeText(n))
				}
			}
			if e.HasGPS && !e.Place.Empty() {
				if f, args := geo.CheckWritten(e.Lat, e.Lon, e.Place.City, e.Place.Country, e.Place.CountryCode); f != "" {
					ls = append(ls, tr("Written and GPS")+": "+fmt.Sprintf(tr(f), args...))
				}
			}
			if f, args := e.Clock(); f != "" {
				ls = append(ls, tr("Clock")+": "+fmt.Sprintf(tr(f), args...))
			}
			msg = strings.Join(ls, "\n")
		}
	}
	var ex *pics.Exif
	if err == nil {
		ex = e
	}
	if l := nameTimeLine(vfs.Base(v.path), ex, true); l != "" {
		msg += "\n" + l
	}
	message(v.a.win, "EXIF — "+vfs.Base(v.path), msg, nil)
}

// picFormats are the choices of the format select, as Options.Format.
var picFormats = []string{"", "jpg", "png", "gif", "bmp"}

// convertPictures resizes, turns or converts the selected pictures into
// the other panel's folder.
func (a *App) convertPictures() {
	p := a.activePanel()
	t := p.tab()
	var items []vfs.Entry
	for _, it := range p.selectedItems() {
		if !it.Entry.IsDir && pics.IsPicture(it.Entry.Name) {
			items = append(items, it.Entry)
		}
	}
	if len(items) == 0 {
		a.info(tr("Pictures"), tr("Select pictures first (JPEG, PNG, GIF, BMP, WebP)."))
		return
	}
	dst := p.other().tab()
	if dst.fs.ReadOnly() {
		a.showError(vfs.ErrReadOnly)
		return
	}
	maxW, maxH := newDlgEntry(), newDlgEntry()
	maxW.SetPlaceHolder(tr("any"))
	maxH.SetPlaceHolder(tr("any"))
	format := widget.NewSelect([]string{tr("Same as the original"), "JPEG", "PNG", "GIF", "BMP"}, nil)
	format.SetSelectedIndex(0)
	quality := newDlgEntry()
	quality.SetText("90")
	rotate := widget.NewSelect([]string{tr("No"), tr("90° clockwise"), "180°", tr("90° counterclockwise")}, nil)
	rotate.SetSelectedIndex(0)
	orient := widget.NewCheck(tr("Turn as the camera recorded it (EXIF orientation)"), nil)
	orient.SetChecked(true)
	sameDir := dst.fs.ID() == t.fs.ID() && vfs.SamePath(t.fs, dst.path, t.path)
	where := fmt.Sprintf(tr("Into %s; files that are there already are skipped. The originals stay as they are. EXIF data (camera, GPS) is not copied."), dst.Display())
	if sameDir {
		where = tr("Into this folder, with “_converted” added to the names; files that are there already are skipped. EXIF data (camera, GPS) is not copied.")
	}
	note := widget.NewLabel(where)
	note.Wrapping = fyne.TextWrapWord
	form := widget.NewForm(
		widget.NewFormItem(tr("Max width, px"), maxW),
		widget.NewFormItem(tr("Max height, px"), maxH),
		widget.NewFormItem(tr("Format"), format),
		widget.NewFormItem(tr("JPEG quality"), quality),
		widget.NewFormItem(tr("Rotate"), rotate),
		widget.NewFormItem("", orient),
	)
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(fmt.Sprintf(tr("Convert %d pictures"), len(items)), tr("Convert"), tr("Cancel"),
		container.NewVBox(form, note), func(ok bool) {
			if !ok {
				a.focusActive()
				return
			}
			w, _ := strconv.Atoi(strings.TrimSpace(maxW.Text))
			h, _ := strconv.Atoi(strings.TrimSpace(maxH.Text))
			q, _ := strconv.Atoi(strings.TrimSpace(quality.Text))
			o := pics.Options{MaxW: w, MaxH: h, Format: picFormats[max(0, format.SelectedIndex())], Quality: q,
				Rotate: []int{0, 90, 180, 270}[max(0, rotate.SelectedIndex())], AutoOrient: orient.Checked}
			a.runPictures(t.fs, t.path, items, dst.fs, dst.path, sameDir, o, p.other())
		}, a.win)
	d.Resize(fyne.NewSize(560, 0))
	for _, e := range []*dlgEntry{maxW, maxH, quality} {
		e.onEnter, e.onEsc = d.Confirm, d.Dismiss
	}
	showDialog(a.win, d)
	a.win.Canvas().Focus(maxW)
}

// convertTarget is the name a converted picture gets.
func convertTarget(name, ext string, sameDir bool) string {
	base := strings.TrimSuffix(name, pathExt(name))
	if sameDir {
		base += "_converted"
	}
	return base + "." + ext
}

func pathExt(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[i:]
	}
	return ""
}

// runPictures converts items with a progress dialog that can stop it.
func (a *App) runPictures(sf vfs.FS, sdir string, items []vfs.Entry, df vfs.FS, ddir string, sameDir bool, o pics.Options, show *Panel) {
	ctx, cancel := context.WithCancel(context.Background())
	bar := widget.NewProgressBar()
	cur := widget.NewLabel("")
	cur.Truncation = fyne.TextTruncateEllipsis
	stop := widget.NewButton(tr("Stop"), cancel)
	d := dialog.NewCustomWithoutButtons(tr("Converting pictures"), container.NewVBox(cur, bar, stop), a.win)
	d.Resize(fyne.NewSize(460, 0))
	showDialog(a.win, d)
	var done, skipped atomic.Int32
	go func() {
		var errs []string
		for i, e := range items {
			if ctx.Err() != nil {
				break
			}
			uiDo(func() { cur.SetText(e.Name); bar.SetValue(float64(i) / float64(len(items))) })
			err := convertOne(sf, sf.Join(sdir, e.Name), df, ddir, e.Name, sameDir, o)
			switch {
			case errors.Is(err, errExists):
				skipped.Add(1)
			case err != nil:
				errs = append(errs, e.Name+": "+err.Error())
			default:
				done.Add(1)
			}
		}
		uiDo(func() {
			d.Hide()
			msg := fmt.Sprintf(tr("Converted: %d, skipped (already there): %d"), done.Load(), skipped.Load())
			if ctx.Err() != nil {
				msg += "   " + tr("(stopped)")
			}
			show.reload()
			if len(errs) > 0 {
				a.showError(errors.New(msg + "\n\n" + strings.Join(errs, "\n")))
				return
			}
			a.setStatusNote(msg)
			a.focusActive()
		})
	}()
}

var errExists = errors.New("exists")

func convertOne(sf vfs.FS, src string, df vfs.FS, ddir, name string, sameDir bool, o pics.Options) error {
	r, err := sf.Open(src)
	if err != nil {
		return err
	}
	res, err := pics.Convert(r, o)
	r.Close()
	if err != nil {
		return err
	}
	target := df.Join(ddir, convertTarget(name, res.Ext, sameDir))
	if _, err := df.Stat(target); err == nil {
		return errExists
	}
	w, err := df.Create(target)
	if err != nil {
		return err
	}
	if _, err := w.Write(res.Data); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// placeText says where in the interface language: "Химки, Moscow Oblast,
// Russia (3 км); крупный город рядом: Moscow (19 км)". The names stay as
// the list has them.
func placeText(n geo.Near) string {
	t := n.Town.Name
	if n.Town.Region != "" && n.Town.Region != n.Town.Name {
		t += ", " + n.Town.Region
	}
	t += ", " + n.Town.Country + " (" + kmText(n.Km, n.Dir) + ")"
	if n.TooFar {
		t = tr("far from towns; the nearest: ") + t
	}
	if n.City != nil {
		t += "; " + tr("the nearest big city: ") + n.City.Name + " (" + kmText(n.CityKm, n.CityDir) + ")"
	}
	return t
}

func kmText(d float64, dir string) string {
	if d < 1 {
		return tr("under 1 km")
	}
	if dir != "" {
		return fmt.Sprintf(tr("%.0f km to the "+dir), d)
	}
	return fmt.Sprintf(tr("%.0f km"), d)
}
