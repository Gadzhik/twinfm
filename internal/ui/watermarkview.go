package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/watermark"
)

// Watermark (Files menu): a line of text on the selected JPEG / PNG
// pictures and PDFs, each a copy next to it.

func init() { watermark.Tr = func(s string) string { return tr(s) } }

var watermarkOpacity = []string{"20%", "35%", "50%", "70%"}

func (a *App) showWatermark() {
	p, files, err := a.docFiles(watermark.Can, "Put the cursor on a JPEG or PNG picture or a PDF, or select some.")
	if err != nil {
		a.showError(err)
		return
	}
	text := newDlgEntry()
	text.SetText(a.cfg.WatermarkText)
	text.SetPlaceHolder(tr("e.g. © Anna Petrova 2026 or Draft"))
	place := widget.NewRadioGroup([]string{tr("Across the middle, on the slant"), tr("Small, bottom right corner")}, nil)
	place.SetSelected(tr("Across the middle, on the slant"))
	opacity := widget.NewSelect(watermarkOpacity, nil)
	opacity.SetSelected("35%")
	info := widget.NewLabel(fmt.Sprintf(tr("%s; each gets a copy next to it, \"name (%s)\". A picture's copy has no EXIF (camera, place, time)."), plural(len(files), "file"), tr("watermark")))
	info.Wrapping = fyne.TextWrapWord
	form := widget.NewForm(
		widget.NewFormItem(tr("Text"), text),
		widget.NewFormItem(tr("Where"), place),
		widget.NewFormItem(tr("Opacity"), opacity),
	)
	var d *dialog.ConfirmDialog
	run := func() {
		t := strings.TrimSpace(text.Text)
		if t == "" {
			a.showError(errors.New(tr("Write the text of the watermark.")))
			return
		}
		pl := watermark.Across
		if place.Selected == tr("Small, bottom right corner") {
			pl = watermark.Corner
		}
		var op float64
		fmt.Sscanf(opacity.Selected, "%g%%", &op)
		a.cfg.WatermarkText = t
		_ = a.cfg.Save()
		d.Hide()
		a.runDocJob(p, tr("Watermark"), files, func(ctx context.Context, in string) (string, error) {
			if strings.HasSuffix(strings.ToLower(in), ".pdf") {
				return watermark.PDFFile(ctx, in, t, pl, op/100)
			}
			return watermark.PictureFile(ctx, in, t, pl, op/100)
		})
	}
	text.onEnter = run
	text.onEsc = func() { d.Hide(); a.focusActive() }
	keysBack(a.win, place, func() fyne.Focusable { return text })
	d = dialog.NewCustomConfirm(tr("Watermark"), tr("Put it on"), tr("Cancel"), container.NewVBox(form, info), func(ok bool) {
		if ok {
			run()
		} else {
			a.focusActive()
		}
	}, a.win)
	d.Resize(fyne.NewSize(620, 340))
	showDialog(a.win, d)
	a.win.Canvas().Focus(text)
}
