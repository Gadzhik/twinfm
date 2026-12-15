package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/geo"
)

// setPlacesDir names the folder of the detailed place lists: beside the
// cache, so that they can be downloaded again if it is cleaned.
func setPlacesDir() {
	if d, err := os.UserCacheDir(); err == nil {
		geo.SetDetailDir(filepath.Join(d, "twinfm", "geonames"))
	}
}

// placesView downloads and removes the detailed lists of places that
// name where a photo was taken.
type placesView struct {
	a      *App
	frame  *docFrame
	lists  *fyne.Container
	status *widget.Label
	bar    *widget.ProgressBar
	run    *fyne.Container // the bar and Cancel, shown while busy
	cancel context.CancelFunc
	busy   []fyne.Disableable
}

func (a *App) showPlaces() {
	v := &placesView{a: a, lists: container.NewVBox(), status: widget.NewLabel(""), bar: widget.NewProgressBar()}
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	v.status.Wrapping = fyne.TextWrapWord
	about := widget.NewLabel(tr("A photo's place is named from a list built into TwinFM: 172,000 towns and villages of the world with 1,000 people or more (GeoNames). A detailed list adds every village, hamlet and city district GeoNames has, for a country or for the world: downloaded from download.geonames.org (only the list is asked for, nothing about your photos is sent), kept in the cache folder, and read a few map cells at a time, so it takes little memory."))
	about.Wrapping = fyne.TextWrapWord
	codes := geo.Countries()
	names := make([]string, len(codes))
	byName := map[string]string{}
	for i, c := range codes {
		names[i] = c[1] + " (" + c[0] + ")"
		byName[names[i]] = c[0]
	}
	country := widget.NewSelect(names, nil)
	country.PlaceHolder = tr("Choose a country")
	one := widget.NewButtonWithIcon(tr("Download the country"), theme.DownloadIcon(), func() {
		if c := byName[country.Selected]; c != "" {
			v.install(c, country.Selected)
		}
	})
	world := widget.NewButtonWithIcon(tr("Download the whole world (423 MB)"), theme.DownloadIcon(), func() {
		confirm(a.win, tr("The whole world"), tr("GeoNames' allCountries.zip is 423 MB. Making the list from it takes about half a GB of memory for a minute or so, and the list takes about 66 MB on disk: 5.2 million places. Download it?"), tr("Download"), func(ok bool) {
			if ok {
				v.install("all", tr("the whole world"))
			}
		})
	})
	stop := widget.NewButtonWithIcon(tr("Cancel"), theme.CancelIcon(), func() {
		if v.cancel != nil {
			v.cancel()
		}
	})
	v.busy = []fyne.Disableable{one, world, country}
	v.run = container.NewBorder(nil, nil, nil, stop, v.bar)
	v.run.Hide()
	header, _ := docHeader(tr("Places for photos"), widget.NewButtonWithIcon("", theme.CancelIcon(), f.Close))
	body := container.NewVBox(about,
		widget.NewLabelWithStyle(tr("Downloaded lists"), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), v.lists,
		widget.NewLabelWithStyle(tr("Download"), fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		container.NewBorder(nil, nil, nil, one, country), world,
		v.run, v.status,
		lowLabel(tr("Place data: GeoNames (geonames.org), Creative Commons Attribution 4.0.")))
	f.SetContent(container.NewBorder(header, nil, nil, nil, container.NewVScroll(container.NewPadded(body))))
	f.onKey = func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			f.Close()
		}
	}
	f.onClosed = func() {
		if v.cancel != nil {
			v.cancel()
		}
	}
	v.rebuild()
	a.activePanel().other().openDoc(f)
	f.focus()
}

func lowLabel(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Wrapping = fyne.TextWrapWord
	l.Importance = widget.LowImportance
	return l
}

// rebuild lists the downloaded lists, each with a Remove button.
func (v *placesView) rebuild() {
	v.lists.RemoveAll()
	ds := geo.Details()
	if len(ds) == 0 {
		v.lists.Add(lowLabel(tr("None: only the built-in list is used.")))
	}
	for _, d := range ds {
		name := d.Name
		if name == "all" {
			name = tr("the whole world")
		} else if n := countryOf(d.Name); n != "" {
			name = n + " (" + d.Name + ")"
		}
		path := d.Path
		rm := widget.NewButtonWithIcon(tr("Remove"), theme.DeleteIcon(), func() {
			if err := os.Remove(path); err != nil {
				v.status.SetText(err.Error())
			}
			v.rebuild()
		})
		v.lists.Add(container.NewBorder(nil, nil, nil, rm, widget.NewLabel(name+", "+humanSize(d.Size))))
	}
	v.lists.Refresh()
}

func countryOf(code string) string {
	for _, c := range geo.Countries() {
		if c[0] == code {
			return c[1]
		}
	}
	return ""
}

func (v *placesView) install(code, label string) {
	if v.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.cancel = cancel
	for _, b := range v.busy {
		b.Disable()
	}
	v.bar.SetValue(0)
	v.run.Show()
	v.status.SetText(fmt.Sprintf(tr("Downloading %s…"), label))
	t0 := time.Now()
	var last time.Time
	go func() {
		n, err := geo.InstallDetail(ctx, "", code, func(done, total int64) {
			if done < 0 {
				uiDo(func() {
					v.bar.SetValue(1)
					v.status.SetText(fmt.Sprintf(tr("Making the list of %s…"), label))
				})
				return
			}
			if time.Since(last) < 200*time.Millisecond || total <= 0 {
				return
			}
			last = time.Now()
			uiDo(func() { v.bar.SetValue(float64(done) / float64(total)) })
		})
		uiDo(func() {
			v.cancel = nil
			cancel()
			for _, b := range v.busy {
				b.Enable()
			}
			v.run.Hide()
			switch {
			case err != nil && ctx.Err() != nil:
				v.status.SetText(tr("Cancelled."))
			case err != nil:
				v.status.SetText(fmt.Sprintf(tr("Could not make the list of %s: %v"), label, err))
			default:
				v.status.SetText(fmt.Sprintf(tr("The list of %s is ready: %d places, in %s."), label, n, time.Since(t0).Round(time.Second)))
			}
			v.rebuild()
		})
	}()
}
