// Package media renders previews of PDF, audio and video files.
package media

import (
	"errors"
	"image"
	"sync"

	"github.com/gen2brain/go-fitz"
)

// PDF is an open PDF (or other MuPDF-supported) document.
// MuPDF is not thread safe: every call holds mu.
type PDF struct {
	mu  sync.Mutex
	doc *fitz.Document
}

var errClosed = errors.New("document closed")

func OpenPDF(path string) (*PDF, error) {
	d, err := fitz.New(path)
	if err != nil {
		return nil, err
	}
	return &PDF{doc: d}, nil
}

func (p *PDF) Pages() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.doc == nil {
		return 0
	}
	return p.doc.NumPage()
}

// PageSize returns page n's size in points (1/72 inch).
func (p *PDF) PageSize(n int) (w, h float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.doc == nil {
		return 612, 792
	}
	r, err := p.doc.Bound(n)
	if err != nil || r.Dx() <= 0 {
		return 612, 792
	}
	return float64(r.Dx()), float64(r.Dy())
}

// Render draws page n (0-based) so that it is about width pixels wide.
func (p *PDF) Render(n int, width int) (image.Image, error) {
	w, _ := p.PageSize(n)
	dpi := float64(width) / w * 72
	dpi = min(max(dpi, 24), 600)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.doc == nil {
		return nil, errClosed
	}
	return p.doc.ImageDPI(n, dpi)
}

// Text returns the text of page n.
func (p *PDF) Text(n int) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.doc == nil {
		return "", errClosed
	}
	return p.doc.Text(n)
}

// Title returns the document title from its metadata.
func (p *PDF) Title() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.doc == nil {
		return ""
	}
	return p.doc.Metadata()["title"]
}

func (p *PDF) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.doc == nil {
		return nil
	}
	err := p.doc.Close()
	p.doc = nil
	return err
}
