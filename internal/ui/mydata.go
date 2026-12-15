package ui

import (
	"context"
	"fmt"
	"io"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/osint"
	"twinfm/internal/pics"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// myDataView checks what one's own things give away: a password in the
// known leaks, photos that tell where they were taken or whose camera took
// them, and the pages where one's e-mail address and number can be
// checked or removed. It is about the user's own data only.
type myDataView struct {
	a        *App
	frame    *docFrame
	pass     *dlgEntry
	passNote *widget.Label
	photos   *fyne.Container
	status   *widget.Label
	fs       vfs.FS
	dir      string
	found    []photoLeak
	ctx      context.Context
	stop     context.CancelFunc
}

// photoLeak is a photo or a document and what in it is private.
type photoLeak struct {
	path string
	what []string
	doc  bool // a document (PDF, Office, OpenDocument), not a photo
}

// myDataMaxDoc is the biggest document read: metadata is read from the
// whole file.
const myDataMaxDoc = 100 << 20

// myDataMaxPhotos bounds a folder's check.
const myDataMaxPhotos = 5000

func (a *App) showMyData() {
	p := a.activePanel()
	t := p.tab()
	v := &myDataView{a: a, fs: t.fs, dir: t.path}
	v.ctx, v.stop = context.WithCancel(context.Background())
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	f.onClosed = v.stop
	low := func(icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon("", icon, fn)
		b.Importance = widget.LowImportance
		return b
	}
	header, _ := docHeader(tr("My data: what your own things give away"),
		low(theme.ViewFullScreenIcon(), func() { f.toggleMaximize() }),
		low(theme.CancelIcon(), f.Close))
	bold := func(s string) *widget.Label {
		l := widget.NewLabel(s)
		l.TextStyle.Bold = true
		return l
	}
	wrap := func(s string) *widget.Label {
		l := widget.NewLabel(s)
		l.Wrapping = fyne.TextWrapWord
		return l
	}

	// a password
	v.pass = newDlgPassword()
	v.pass.SetPlaceHolder(tr("a password of yours — Enter checks it"))
	v.pass.onEnter = v.checkPassword
	v.pass.onEsc = f.Close
	v.pass.keys = map[fyne.KeyName]func(){fyne.KeyF10: f.Close}
	check := widget.NewButtonWithIcon(tr("Check"), theme.SearchIcon(), v.checkPassword)
	check.Importance = widget.HighImportance
	v.passNote = wrap("")
	passWhat := wrap(tr("Is the password in the known leaks? Only the first 5 of the 40 characters of its SHA-1 hash go to Have I Been Pwned's password service; the match is made here, the password never leaves this computer and is not kept."))
	passWhat.Importance = widget.LowImportance

	// photos
	v.photos = container.NewVBox()
	scan := widget.NewButtonWithIcon(tr("Check the photos and documents"), theme.SearchIcon(), v.scanPhotos)
	photoWhat := wrap(fmt.Sprintf(tr("Photos in %s and its folders that tell where they were taken (GPS), carry the camera's serial number, its owner or an author's name; PDF, Office and OpenDocument files that name their author, who saved them, the company or the authors of changes and comments. They are read on this computer."), locDisplay(v.fs, v.dir)))
	photoWhat.Importance = widget.LowImportance

	// pages
	links := container.NewVBox()
	social := false
	for _, l := range osint.SelfLinks {
		if l.Social && !social {
			social = true
			links.Add(widget.NewSeparator())
			links.Add(bold(tr("Social networks and messengers: who sees you and who can find you by your number or e-mail")))
			names := wrap(tr("The steps are those of each service's help page (Open); apps change their menus, and in another language a menu may be named differently."))
			names.Importance = widget.LowImportance
			links.Add(names)
		}
		u := l.URL
		b := widget.NewButtonWithIcon(tr("Open"), theme.ComputerIcon(), func() {
			if err := platform.OpenDefault(u); err != nil {
				a.showError(err)
			}
		})
		b.Importance = widget.LowImportance
		what := wrap(tr(l.What))
		what.Importance = widget.LowImportance
		links.Add(container.NewBorder(nil, nil, nil, b, container.NewVBox(bold(l.Name), what)))
	}
	osintHint := wrap(tr("Where your e-mail address or user name is registered: type it in the OSINT panel (Alt+Shift+N); holehe, Sherlock and Maigret check the sites, the search engine queries show where it is published."))
	osintHint.Importance = widget.LowImportance

	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	col := container.NewVBox(
		bold(tr("Password")), passWhat, container.NewBorder(nil, nil, nil, check, v.pass), v.passNote,
		widget.NewSeparator(),
		bold(tr("Photos and documents")), photoWhat, container.NewHBox(scan), v.photos,
		widget.NewSeparator(),
		bold(tr("Your e-mail address, number and name")), osintHint, links,
	)
	f.SetContent(container.NewBorder(header, v.status, nil, nil, container.NewVScroll(col)))
	f.focusObj = v.pass
	p.other().openDoc(f)
	f.focus()
}

func (v *myDataView) checkPassword() {
	pw := v.pass.Text
	if pw == "" {
		return
	}
	v.pass.SetText("") // not kept in the field
	v.passNote.SetText(tr("Checking…"))
	ctx := v.ctx
	go func() {
		n, err := osint.PwnedCount(ctx, pw)
		uiDo(func() {
			if ctx.Err() != nil {
				return
			}
			switch {
			case err != nil:
				v.passNote.SetText(tr("No answer: ") + err.Error())
			case n > 0:
				v.passNote.SetText(fmt.Sprintf(tr("Found in the leaks %d times: change it wherever you use it, and do not use it again."), n))
			default:
				v.passNote.SetText(tr("Not in the known leaks. That does not make it strong: use a long one, a different one for every site."))
			}
		})
	}()
}

// scanPhotos reads the EXIF data of the folder's JPEG photos.
func (v *myDataView) scanPhotos() {
	v.photos.RemoveAll()
	v.found = nil
	v.status.SetText(tr("Reading the photos and documents…"))
	ctx, fsys, dir := v.ctx, v.fs, v.dir
	go func() {
		var found []photoLeak
		seen, docs := 0, 0
		var walk func(d string, depth int)
		walk = func(d string, depth int) {
			if ctx.Err() != nil || seen >= myDataMaxPhotos || depth > 20 {
				return
			}
			es, err := fsys.List(d)
			if err != nil {
				return
			}
			for _, e := range es {
				if e.Name == ".." || e.IsLink {
					continue
				}
				p := fsys.Join(d, e.Name)
				if e.IsDir {
					if !strings.HasPrefix(e.Name, ".") {
						walk(p, depth+1)
					}
					continue
				}
				n := strings.ToLower(e.Name)
				if osint.IsDocument(n) && e.Size <= myDataMaxDoc && docs < myDataMaxPhotos {
					docs++
					if w := docLeaks(fsys, p, e.Name); len(w) > 0 {
						found = append(found, photoLeak{p, w, true})
					}
					continue
				}
				if !myDataPhoto(n) {
					continue
				}
				seen++
				if seen > myDataMaxPhotos {
					return
				}
				rc, err := fsys.Open(p)
				if err != nil {
					continue
				}
				ex, err := pics.ReadExif(io.LimitReader(rc, 64<<20))
				rc.Close()
				if err == nil {
					if w := ex.Private(); len(w) > 0 {
						found = append(found, photoLeak{p, w, false})
					}
				}
			}
		}
		walk(dir, 0)
		uiDo(func() {
			if ctx.Err() != nil {
				return
			}
			v.found = found
			v.showPhotos(seen, docs)
		})
	}()
}

// docLeaks reads a document's metadata and keeps what names people.
func docLeaks(fsys vfs.FS, p, name string) []string {
	rc, err := fsys.Open(p)
	if err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(rc, myDataMaxDoc))
	rc.Close()
	if err != nil {
		return nil
	}
	fs, err := osint.DocMeta(name, data)
	if err != nil {
		return nil
	}
	var out []string
	for _, f := range fs {
		if f.Private {
			out = append(out, f.Name+": "+f.Value)
		}
	}
	return out
}

func (v *myDataView) showPhotos(seen, docs int) {
	v.photos.RemoveAll()
	more := ""
	if seen > myDataMaxPhotos {
		more = fmt.Sprintf(tr(" (stopped after %d)"), myDataMaxPhotos)
	}
	v.status.SetText(fmt.Sprintf(tr("%d JPEG photos%s and %d documents read; %d give something away"), min(seen, myDataMaxPhotos), more, docs, len(v.found)))
	if len(v.found) == 0 {
		v.photos.Add(widget.NewLabel(tr("None of the photos or documents tells where it was made or whose it is.")))
		return
	}
	for _, l := range v.found {
		name := widget.NewLabel(strings.TrimPrefix(strings.TrimPrefix(l.path, v.dir), "/"))
		name.TextStyle.Bold = true
		name.Truncation = fyne.TextTruncateEllipsis
		var ws []string
		for _, w := range l.what {
			k, val, _ := strings.Cut(w, ": ")
			ws = append(ws, tr(k)+": "+val)
		}
		what := widget.NewLabel(strings.Join(ws, "; "))
		what.Wrapping = fyne.TextWrapWord
		what.Importance = widget.LowImportance
		v.photos.Add(container.NewVBox(name, what))
	}
	if v.fs.ReadOnly() {
		v.photos.Add(widget.NewLabel(tr("This place cannot be written to: copy the photos somewhere else to clean them.")))
		return
	}
	clean := widget.NewButtonWithIcon(tr("Save copies without the metadata"), theme.DocumentSaveIcon(), v.saveClean)
	clean.Importance = widget.HighImportance
	note := widget.NewLabel(tr("Each copy is saved next to the photo as name_clean.jpg: no place, camera, serial numbers, owner or dates; the picture is not encoded again and stays upright. The photos themselves are not changed.") + "\n" +
		tr("An Office or OpenDocument copy (name_clean.docx and so on) loses its author, who saved it, the company, the comments field and the custom properties; the text stays as it is, so the authors of tracked changes and comments stay: accept the changes and delete the comments in the program first. A PDF is not cleaned here: remove the author in the document it was made from and export it again."))
	note.Wrapping = fyne.TextWrapWord
	note.Importance = widget.LowImportance
	v.photos.Add(container.NewVBox(note, container.NewHBox(clean)))
}

// cleanName is where a photo's clean copy goes.
func cleanName(name string) string {
	i := strings.LastIndex(name, ".")
	if i <= 0 {
		return name + "_clean"
	}
	return name[:i] + "_clean" + name[i:]
}

func (v *myDataView) saveClean() {
	found, fsys, ctx := v.found, v.fs, v.ctx
	v.status.SetText(tr("Saving the copies…"))
	go func() {
		done, skipped := 0, 0
		var errs []string
		for _, l := range found {
			if ctx.Err() != nil {
				return
			}
			dst := cleanName(l.path)
			if _, err := fsys.Stat(dst); err == nil {
				skipped++ // never over a file that is there
				continue
			}
			if l.doc && !osint.CanClean(l.path) {
				continue // a PDF: the note says what to do
			}
			clean := stripTo
			if l.doc {
				clean = cleanDocTo
			}
			if err := clean(fsys, l.path, dst); err != nil {
				errs = append(errs, vfs.Base(l.path)+": "+err.Error())
				fsys.Remove(dst)
				continue
			}
			done++
		}
		uiDo(func() {
			if ctx.Err() != nil {
				return
			}
			msg := fmt.Sprintf(tr("%d clean copies saved"), done)
			if skipped > 0 {
				msg += fmt.Sprintf(tr("; %d already had one"), skipped)
			}
			if len(errs) > 0 {
				msg += "; " + tr("not saved: ") + strings.Join(errs, "; ")
			}
			v.status.SetText(msg)
			v.a.refreshBoth()
		})
	}()
}

func stripTo(fsys vfs.FS, src, dst string) error {
	r, err := fsys.Open(src)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := fsys.Create(dst)
	if err != nil {
		return err
	}
	if err := pics.Strip(r, w); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

func cleanDocTo(fsys vfs.FS, src, dst string) error {
	r, err := fsys.Open(src)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(r, myDataMaxDoc+1))
	r.Close()
	if err != nil {
		return err
	}
	if len(data) > myDataMaxDoc {
		return fmt.Errorf("bigger than %d MB", myDataMaxDoc>>20)
	}
	out, err := osint.CleanDoc(vfs.Base(src), data)
	if err != nil {
		return err
	}
	w, err := fsys.Create(dst)
	if err != nil {
		return err
	}
	if _, err := w.Write(out); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// myDataPhoto tells the photos a phone keeps its position in: JPEG, and
// HEIC (iPhones since iOS 11), HEIF, AVIF, WebP.
func myDataPhoto(lowerName string) bool {
	for _, x := range []string{".jpg", ".jpeg", ".heic", ".heif", ".avif", ".webp"} {
		if strings.HasSuffix(lowerName, x) {
			return true
		}
	}
	return false
}
