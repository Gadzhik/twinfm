package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/media"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// remoteMediaLimit is the largest remote file copied locally for a preview.
const remoteMediaLimit = 200 << 20

// mediaPane previews a PDF, video or audio file. It is prepared off the UI
// thread (prepareMedia) and turned into widgets with make.
type mediaPane struct {
	a     *App
	kind  string // pdf, video, audio
	path  string // local path
	entry vfs.Entry
	info  string

	pdf    *media.PDF
	first  image.Image // first PDF page
	av     media.Info
	avErr  error
	frames []image.Image

	obj     fyne.CanvasObject
	pv      *pdfView
	ap      *audioPlayer
	closed  bool
	closeMu sync.Mutex
}

// prepareMedia opens and probes the file; it runs off the UI thread.
func prepareMedia(ctx context.Context, a *App, f vfs.FS, full string, e vfs.Entry) (*mediaPane, error) {
	kind := media.Kind(e.Name)
	if kind == "" {
		return nil, errors.New(tr("not a media file"))
	}
	var lp string
	if l, ok := f.(vfs.LocalPather); ok {
		lp = l.LocalPath(full)
	} else {
		if e.Size > remoteMediaLimit {
			return nil, fmt.Errorf(tr("%s is too large to preview from %s (%s)"), e.Name, f.Scheme(), humanSize(e.Size))
		}
		var err error
		if lp, err = a.localCopy(f, full); err != nil {
			return nil, err
		}
	}
	m := &mediaPane{a: a, kind: kind, path: lp, entry: e}
	meta := fmt.Sprintf(tr("%s   %s"), humanSize(e.Size), e.ModTime.Format("2006-01-02 15:04"))
	switch kind {
	case "pdf":
		doc, err := media.OpenPDF(lp)
		if err != nil {
			return nil, err
		}
		m.pdf = doc
		if doc.Pages() > 0 {
			m.first, _ = doc.Render(0, 1000)
		}
		m.info = fmt.Sprintf(tr("%s   %d pages   %s"), strings.ToUpper(e.Ext()), doc.Pages(), meta)
	case "video", "audio":
		m.av, m.avErr = media.Probe(ctx, lp)
		var parts []string
		if m.av.Duration > 0 {
			parts = append(parts, media.FormatDuration(m.av.Duration))
		}
		if m.av.Width > 0 {
			parts = append(parts, fmt.Sprintf(tr("%d×%d"), m.av.Width, m.av.Height))
		}
		if m.av.Video != "" {
			parts = append(parts, m.av.Video)
		}
		if m.av.Audio != "" {
			parts = append(parts, m.av.Audio)
		}
		parts = append(parts, meta)
		m.info = strings.Join(parts, "   ")
		if kind == "video" && m.av.Duration > 0 && media.HaveFFmpeg() {
			m.frames = grabFrames(ctx, lp, m.av.Duration, 6)
		}
	}
	if ctx.Err() != nil {
		m.close()
		return nil, ctx.Err()
	}
	return m, nil
}

// grabFrames takes n frames spread over the video, a few at a time.
func grabFrames(ctx context.Context, path string, d time.Duration, n int) []image.Image {
	out := make([]image.Image, n)
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			t := time.Duration(float64(d) * (0.04 + 0.9*float64(i)/float64(n)))
			out[i], _ = media.Frame(ctx, path, t, 480)
		}(i)
	}
	wg.Wait()
	var res []image.Image
	for _, im := range out {
		if im != nil {
			res = append(res, im)
		}
	}
	return res
}

// make builds the widgets (UI thread).
func (m *mediaPane) make() fyne.CanvasObject {
	if m.obj != nil {
		return m.obj
	}
	switch m.kind {
	case "pdf":
		m.pv = newPDFView(m.pdf, m.first)
		m.obj = m.pv.root
	case "video":
		m.obj = m.videoCard()
	default:
		m.ap = newAudioPlayer(m)
		m.obj = m.ap.root
	}
	return m.obj
}

func (m *mediaPane) close() {
	m.closeMu.Lock()
	defer m.closeMu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	if m.ap != nil {
		m.ap.stop()
	}
	if m.pdf != nil {
		m.pdf.Close()
	}
}

// key handles navigation keys; it reports whether the key was used.
func (m *mediaPane) key(ev *fyne.KeyEvent) bool {
	switch {
	case m.pv != nil:
		return m.pv.key(ev)
	case m.ap != nil:
		return m.ap.key(ev)
	case m.kind == "video":
		if ev.Name == fyne.KeyReturn || ev.Name == fyne.KeyEnter {
			m.play()
			return true
		}
	}
	return false
}

func (m *mediaPane) rune(r rune) bool {
	if m.pv != nil && strings.ContainsRune("zZя", r) {
		m.pv.toggleFit()
		return true
	}
	return false
}

// help is the key summary for the status line.
func (m *mediaPane) help() string {
	switch m.kind {
	case "pdf":
		return "PgDn/PgUp ←/→: page   ↑/↓: scroll   Home/End   Z: fit page/width   T: text"
	case "video":
		return tr("Enter: play in the system player")
	}
	if media.CanPlay() {
		return tr("Space: play/pause   ←/→: −/+10 s   Enter: system player")
	}
	return tr("Enter: play in the system player")
}

func (m *mediaPane) play() {
	if err := platform.OpenDefault(m.path); err != nil {
		m.a.showError(err)
	}
}

// pdfText extracts the text of all pages (for the viewer's Text mode).
func (m *mediaPane) pdfText(limit int) string {
	if m.pdf == nil {
		return ""
	}
	var sb strings.Builder
	n := m.pdf.Pages()
	for i := 0; i < n && i < limit; i++ {
		t, err := m.pdf.Text(i)
		if err != nil {
			continue
		}
		fmt.Fprintf(&sb, "──── page %d ────\n%s\n", i+1, strings.TrimRight(t, "\n "))
	}
	if n > limit {
		fmt.Fprintf(&sb, tr("\n(first %d of %d pages)\n"), limit, n)
	}
	return sb.String()
}

// ---------------------------------------------------------------- video

func (m *mediaPane) videoCard() fyne.CanvasObject {
	in := m.av
	rows := [][2]string{}
	add := func(k, v string) {
		if v != "" {
			rows = append(rows, [2]string{k, v})
		}
	}
	if in.Duration > 0 {
		add(tr("Duration"), media.FormatDuration(in.Duration))
	}
	if in.Width > 0 {
		res := fmt.Sprintf(tr("%d × %d"), in.Width, in.Height)
		if in.FPS > 0 {
			res += fmt.Sprintf(tr(", %.3g fps"), in.FPS)
		}
		add(tr("Video"), in.Video+"  "+res)
	}
	add(tr("Audio"), in.Audio)
	add(tr("Format"), in.Format)
	if in.Bitrate > 0 {
		add(tr("Bitrate"), fmt.Sprintf(tr("%d kbit/s"), in.Bitrate/1000))
	}
	add(tr("Title"), in.Title)
	add(tr("Size"), humanSize(m.entry.Size))
	form := infoGrid(rows)
	play := widget.NewButtonWithIcon(tr("Play"), theme.MediaPlayIcon(), m.play)
	play.Importance = widget.HighImportance
	var top fyne.CanvasObject = container.NewVBox(form, container.NewHBox(play))
	var body fyne.CanvasObject
	switch {
	case len(m.frames) > 0:
		grid := container.NewGridWrap(fyne.NewSize(300, 170))
		for _, im := range m.frames {
			ci := canvas.NewImageFromImage(im)
			ci.FillMode = canvas.ImageFillContain
			ci.ScaleMode = canvas.ImageScaleSmooth
			grid.Add(ci)
		}
		body = grid
	case m.avErr != nil && !media.HaveFFmpeg():
		body = widget.NewLabel(tr("Install ffmpeg to see frames and details of videos."))
	default:
		body = widget.NewLabel("")
	}
	return container.NewVScroll(container.NewVBox(top, widget.NewSeparator(), body))
}

func infoGrid(rows [][2]string) fyne.CanvasObject {
	g := container.New(layout.NewFormLayout())
	for _, r := range rows {
		k := widget.NewLabel(r[0])
		k.TextStyle.Bold = true
		v := widget.NewLabel(r[1])
		v.Wrapping = fyne.TextWrapWord
		g.Add(k)
		g.Add(v)
	}
	return g
}

// ---------------------------------------------------------------- audio

type audioPlayer struct {
	m       *mediaPane
	root    fyne.CanvasObject
	btn     *widget.Button
	slider  *widget.Slider
	timeLbl *widget.Label
	pos     time.Duration // position when paused / when playback started
	started time.Time
	playing bool
	seeking bool
	ticker  *time.Ticker
	stopT   chan struct{}
}

func newAudioPlayer(m *mediaPane) *audioPlayer {
	p := &audioPlayer{m: m}
	in := m.av
	var cover fyne.CanvasObject
	if in.Cover != nil {
		ci := canvas.NewImageFromImage(in.Cover)
		ci.FillMode = canvas.ImageFillContain
		ci.ScaleMode = canvas.ImageScaleSmooth
		ci.SetMinSize(fyne.NewSize(260, 260))
		cover = ci
	} else {
		ic := widget.NewIcon(theme.MediaMusicIcon())
		cover = container.NewGridWrap(fyne.NewSize(160, 160), ic)
	}
	title := in.Title
	if title == "" {
		title = strings.TrimSuffix(m.entry.Name, "."+m.entry.Ext())
	}
	t := widget.NewLabel(title)
	t.TextStyle.Bold = true
	t.Wrapping = fyne.TextWrapWord
	t.Alignment = fyne.TextAlignCenter
	sub := []string{}
	for _, s := range []string{in.Artist, in.Album} {
		if s != "" {
			sub = append(sub, s)
		}
	}
	if in.Year > 0 {
		sub = append(sub, fmt.Sprint(in.Year))
	}
	artist := widget.NewLabel(strings.Join(sub, " · "))
	artist.Alignment = fyne.TextAlignCenter
	artist.Wrapping = fyne.TextWrapWord
	details := widget.NewLabel(strings.TrimSpace(in.Audio + "   " + in.Format))
	details.Alignment = fyne.TextAlignCenter
	details.Wrapping = fyne.TextWrapWord

	p.timeLbl = widget.NewLabel("0:00 / " + media.FormatDuration(in.Duration))
	p.slider = widget.NewSlider(0, max(1, in.Duration.Seconds()))
	p.slider.Step = 1
	p.slider.OnChangeEnded = func(v float64) {
		p.seek(time.Duration(v * float64(time.Second)))
	}
	p.btn = widget.NewButtonWithIcon(tr("Play"), theme.MediaPlayIcon(), p.toggle)
	p.btn.Importance = widget.HighImportance
	ext := widget.NewButtonWithIcon(tr("System player"), theme.ComputerIcon(), func() { p.stop(); m.play() })
	ext.Importance = widget.LowImportance
	controls := container.NewVBox(
		container.NewBorder(nil, nil, nil, p.timeLbl, p.slider),
		container.NewCenter(container.NewHBox(p.btn, ext)),
	)
	if !media.CanPlay() {
		p.btn.Disable()
		p.slider.Disable()
	}
	if in.Duration <= 0 {
		p.slider.Disable()
	}
	p.root = container.NewVScroll(container.NewVBox(
		container.NewCenter(cover), t, artist, details, controls,
	))
	return p
}

func (p *audioPlayer) now() time.Duration {
	if p.playing {
		return p.pos + time.Since(p.started)
	}
	return p.pos
}

func (p *audioPlayer) toggle() {
	if p.playing {
		p.pos = p.now()
		p.stop()
		return
	}
	p.start(p.pos)
}

func (p *audioPlayer) start(at time.Duration) {
	if !media.CanPlay() || p.m.closed {
		return
	}
	d := p.m.av.Duration
	if d > 0 && at >= d {
		at = 0
	}
	err := media.Play(p.m.path, at, func() {
		uiDo(func() { // reached the end
			p.halt()
			p.pos = 0
			p.update()
		})
	})
	if err != nil {
		p.m.a.showError(err)
		return
	}
	p.pos, p.started, p.playing = at, time.Now(), true
	p.btn.SetText(tr("Pause"))
	p.btn.SetIcon(theme.MediaPauseIcon())
	p.ticker = time.NewTicker(500 * time.Millisecond)
	p.stopT = make(chan struct{})
	tk, stop := p.ticker, p.stopT
	go func() {
		for {
			select {
			case <-tk.C:
				uiDo(p.update)
			case <-stop:
				return
			}
		}
	}()
	p.update()
}

// halt stops the ticker and resets the button (playback already ended).
func (p *audioPlayer) halt() {
	if p.ticker != nil {
		p.ticker.Stop()
		close(p.stopT)
		p.ticker = nil
	}
	p.playing = false
	p.btn.SetText(tr("Play"))
	p.btn.SetIcon(theme.MediaPlayIcon())
}

func (p *audioPlayer) stop() {
	if p.playing {
		p.pos = p.now()
		if media.Playing() == p.m.path {
			media.Stop()
		}
	}
	p.halt()
	p.update()
}

func (p *audioPlayer) seek(at time.Duration) {
	at = max(0, at)
	if d := p.m.av.Duration; d > 0 {
		at = min(at, d)
	}
	if p.playing {
		p.start(at)
	} else {
		p.pos = at
		p.update()
	}
}

func (p *audioPlayer) update() {
	cur := p.now()
	p.timeLbl.SetText(media.FormatDuration(cur) + " / " + media.FormatDuration(p.m.av.Duration))
	p.slider.Value = cur.Seconds()
	p.slider.Refresh()
}

func (p *audioPlayer) key(ev *fyne.KeyEvent) bool {
	switch ev.Name {
	case fyne.KeySpace:
		p.toggle()
	case fyne.KeyLeft:
		p.seek(p.now() - 10*time.Second)
	case fyne.KeyRight:
		p.seek(p.now() + 10*time.Second)
	case fyne.KeyHome:
		p.seek(0)
	case fyne.KeyReturn, fyne.KeyEnter:
		p.stop()
		p.m.play()
	default:
		return false
	}
	return true
}

// ---------------------------------------------------------------- PDF

type pdfView struct {
	doc    *media.PDF
	page   int
	pages  int
	img    *canvas.Image
	ratio  float32 // page height / width
	holder *fyne.Container
	scroll *container.Scroll
	label  *widget.Label
	root   fyne.CanvasObject
	fit    bool    // whole page instead of fit width
	viewW  float32 // width the content was laid out at
	px     int     // width of the rendered image in pixels
	gen    int
}

func newPDFView(doc *media.PDF, first image.Image) *pdfView {
	v := &pdfView{doc: doc, pages: doc.Pages(), ratio: 1.414}
	v.img = canvas.NewImageFromImage(first)
	v.img.FillMode = canvas.ImageFillContain
	v.img.ScaleMode = canvas.ImageScaleSmooth
	if first != nil {
		b := first.Bounds()
		v.ratio = float32(b.Dy()) / float32(b.Dx())
		v.px = b.Dx()
	}
	v.holder = container.New(&pdfLayout{v: v}, v.img)
	v.scroll = container.NewVScroll(v.holder)
	v.label = widget.NewLabel("")
	prev := widget.NewButtonWithIcon("", theme.NavigateBackIcon(), func() { v.goTo(v.page - 1) })
	next := widget.NewButtonWithIcon("", theme.NavigateNextIcon(), func() { v.goTo(v.page + 1) })
	fit := widget.NewButtonWithIcon("", theme.ZoomFitIcon(), v.toggleFit)
	for _, b := range []*widget.Button{prev, next, fit} {
		b.Importance = widget.LowImportance
	}
	bar := container.NewHBox(layout.NewSpacer(), prev, v.label, next, fit, layout.NewSpacer())
	v.root = container.NewBorder(nil, bar, nil, nil, v.scroll)
	v.updateLabel()
	return v
}

func (v *pdfView) updateLabel() {
	if v.pages == 0 {
		v.label.SetText(tr("no pages"))
		return
	}
	v.label.SetText(fmt.Sprintf(tr("%d / %d"), v.page+1, v.pages))
}

func (v *pdfView) toggleFit() {
	v.fit = !v.fit
	v.holder.Refresh()
	v.scroll.Refresh()
}

func (v *pdfView) goTo(n int) {
	if n < 0 || n >= v.pages || n == v.page {
		return
	}
	v.page = n
	v.updateLabel()
	v.scroll.ScrollToTop()
	v.render()
}

// render draws the current page at the width it is shown at.
func (v *pdfView) render() {
	v.gen++
	gen, page := v.gen, v.page
	px := int(v.viewW * canvasScale(v.scroll))
	px = max(px, 800)
	go func() {
		im, err := v.doc.Render(page, px)
		if err != nil {
			return
		}
		uiDo(func() {
			if gen != v.gen {
				return
			}
			b := im.Bounds()
			v.ratio = float32(b.Dy()) / float32(b.Dx())
			v.px = b.Dx()
			v.img.Image = im
			v.img.Refresh()
			v.holder.Refresh()
			v.scroll.Refresh()
		})
	}()
}

func canvasScale(o fyne.CanvasObject) float32 {
	if c := fyne.CurrentApp().Driver().CanvasForObject(o); c != nil && c.Scale() > 0 {
		return c.Scale()
	}
	return 1
}

func (v *pdfView) key(ev *fyne.KeyEvent) bool {
	off := v.scroll.Offset
	maxY := v.holder.MinSize().Height - v.scroll.Size().Height
	switch ev.Name {
	case fyne.KeyPageDown, fyne.KeyRight, fyne.KeySpace:
		if ev.Name == fyne.KeySpace && off.Y < maxY-1 { // read the page first
			v.scroll.ScrollToOffset(fyne.NewPos(0, min(maxY, off.Y+v.scroll.Size().Height*0.9)))
			return true
		}
		v.goTo(v.page + 1)
	case fyne.KeyPageUp, fyne.KeyLeft, fyne.KeyBackspace:
		v.goTo(v.page - 1)
	case fyne.KeyDown:
		v.scroll.ScrollToOffset(fyne.NewPos(0, min(max(maxY, 0), off.Y+60)))
	case fyne.KeyUp:
		v.scroll.ScrollToOffset(fyne.NewPos(0, max(0, off.Y-60)))
	case fyne.KeyHome:
		v.goTo(0)
	case fyne.KeyEnd:
		v.goTo(v.pages - 1)
	default:
		return false
	}
	return true
}

// pdfLayout sizes the page: full width (scrolling down) or the whole page.
type pdfLayout struct{ v *pdfView }

func (l *pdfLayout) MinSize([]fyne.CanvasObject) fyne.Size {
	if l.v.fit || l.v.viewW <= 0 {
		return fyne.NewSize(0, 0)
	}
	return fyne.NewSize(0, l.v.viewW*l.v.ratio)
}

func (l *pdfLayout) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	v := l.v
	if size.Width != v.viewW && size.Width > 0 {
		grow := size.Width*canvasScale(v.scroll) > float32(v.px)*1.15
		v.viewW = size.Width
		uiDo(func() {
			v.holder.Refresh()
			v.scroll.Refresh()
			if grow {
				v.render()
			}
		})
	}
	for _, o := range objs {
		if v.fit {
			o.Move(fyne.NewPos(0, 0))
			o.Resize(size)
		} else {
			o.Move(fyne.NewPos(0, 0))
			o.Resize(fyne.NewSize(size.Width, size.Width*v.ratio))
		}
	}
}
