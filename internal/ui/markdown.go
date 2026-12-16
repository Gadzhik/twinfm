package ui

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

func isMarkdownName(n string) bool {
	switch strings.ToLower(filepath.Ext(n)) {
	case ".md", ".markdown", ".mdown", ".mkd", ".mkdn":
		return true
	}
	return false
}

// mdView shows rendered Markdown in a scroll area.
type mdView struct {
	onRendered func() // after the text is made anew
	fs         vfs.FS
	dir        string // folder of the document, for relative links and images
	scroll     *container.Scroll
	rt         *widget.RichText
	onLink     func(target string) // relative links (other documents)

	src    string // the document shown, to show it again with its pictures
	remote bool   // pictures from elsewhere are loaded: the reader asked
}

// remoteImage says a picture would be fetched from another machine: a
// web address, or (on Windows) a network path "//server/share/x.png",
// to which Windows sends the user's NTLM password hash by itself. A
// document from elsewhere could so learn who reads it, when, and from
// where; such pictures wait until the reader asks.
func remoteImage(u fyne.URI) bool {
	switch u.Scheme() {
	case "file":
		p := u.Path()
		return u.Authority() != "" || strings.HasPrefix(p, "//") || strings.HasPrefix(p, `\\`)
	case "res", "data":
		return false
	}
	return true // http, https, and any other a repository could open
}

func newMDView(f vfs.FS, dir string) *mdView {
	m := &mdView{fs: f, dir: dir}
	m.rt = widget.NewRichText()
	m.rt.Wrapping = fyne.TextWrapWord
	m.scroll = container.NewVScroll(container.NewPadded(m.rt))
	return m
}

// SetText renders src, keeping the scroll position if keep is set.
func (m *mdView) SetText(src string, keep bool) {
	off := m.scroll.Offset
	if !keep {
		m.remote = false // another document: asked anew
	}
	m.src = src
	rt := widget.NewRichTextFromMarkdown(src) // not shown: its pictures are not loaded
	m.fixSegments(rt.Segments)
	m.rt.Segments = rt.Segments
	m.rt.Refresh()
	if m.onRendered != nil {
		m.onRendered() // lists' and quotes' own texts are made now: they take the view's theme
	}
	if keep {
		m.scroll.Offset = off
		m.scroll.Refresh()
	} else {
		m.scroll.ScrollToTop()
	}
}

// ScrollToRatio scrolls to a relative position (0 = top, 1 = bottom).
func (m *mdView) ScrollToRatio(r float32) {
	h := m.scroll.Content.MinSize().Height - m.scroll.Size().Height
	if h <= 0 {
		return
	}
	m.scroll.Offset.Y = max(0, min(h, r*h))
	m.scroll.Refresh()
}

func (m *mdView) Scroll(dy float32) {
	h := max(0, m.scroll.Content.MinSize().Height-m.scroll.Size().Height)
	m.scroll.Offset.Y = max(0, min(h, m.scroll.Offset.Y+dy))
	m.scroll.Refresh()
}

func (m *mdView) Page(dir int) { m.Scroll(float32(dir) * (m.scroll.Size().Height - 40)) }

// localDir returns the document folder as an OS path, if it is on local disk.
func (m *mdView) localDir() (string, bool) {
	if m.fs == nil {
		return "", false
	}
	lp, ok := m.fs.(vfs.LocalPather)
	if !ok {
		return "", false
	}
	return lp.LocalPath(m.dir), true
}

// fixSegments resolves relative images against the document folder and
// routes relative links to onLink instead of the system browser.
func (m *mdView) fixSegments(segs []widget.RichTextSegment) {
	for i, s := range segs {
		switch t := s.(type) {
		case *widget.ImageSegment:
			if t.Source == nil {
				continue
			}
			if !m.remote && remoteImage(t.Source) {
				segs[i] = m.loadLink(t.Source)
				continue
			}
			if t.Source.Scheme() == "file" && !filepath.IsAbs(t.Source.Path()) && !strings.HasPrefix(t.Source.Path(), "/") {
				if d, ok := m.localDir(); ok {
					t.Source = storage.NewFileURI(filepath.Join(d, filepath.FromSlash(t.Source.Path())))
				} else {
					segs[i] = &widget.TextSegment{Text: "[image: " + t.Source.Path() + "]", Style: widget.RichTextStyleInline}
				}
			}
		case *widget.HyperlinkSegment:
			if t.URL == nil || t.URL.Scheme != "" {
				continue
			}
			target := t.URL.Path
			if target == "" { // in-page anchor (#section)
				t.OnTapped = func() {}
				continue
			}
			t.OnTapped = func() {
				if m.onLink != nil {
					m.onLink(target)
				}
			}
		case *widget.ParagraphSegment:
			m.fixSegments(t.Texts)
		case *widget.ListSegment:
			m.fixSegments(t.Items)
		case *widget.TableSegment:
			for _, h := range t.Headers {
				m.fixSegments(h)
			}
			for _, r := range t.Rows {
				for _, c := range r {
					m.fixSegments(c)
				}
			}
		}
	}
}

// loadLink stands for a picture from elsewhere: its address, and a click
// shows the document again with every such picture loaded.
func (m *mdView) loadLink(src fyne.URI) widget.RichTextSegment {
	l := &widget.HyperlinkSegment{Text: fmt.Sprintf(tr("[picture from %s: click to load the pictures from elsewhere]"), src.String())}
	l.OnTapped = func() {
		m.remote = true
		m.SetText(m.src, true)
	}
	return l
}

// resolveLink turns a link relative to the document into a path on its FS.
func (m *mdView) resolveLink(target string) string {
	if u, err := url.PathUnescape(target); err == nil {
		target = u
	}
	if strings.HasPrefix(target, "/") {
		return target
	}
	p := m.dir
	for _, part := range strings.Split(target, "/") {
		switch part {
		case "", ".":
		case "..":
			p = m.fs.Parent(p)
		default:
			p = m.fs.Join(p, part)
		}
	}
	return p
}
