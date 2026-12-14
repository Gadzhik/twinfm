package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2/widget"

	"twinfm/internal/vfs"
)

// mdPictures is what a Markdown view shows for its pictures: their
// addresses, and the links standing for those it did not load.
func mdPictures(segs []widget.RichTextSegment) (shown []string, held []*widget.HyperlinkSegment) {
	var walk func([]widget.RichTextSegment)
	walk = func(segs []widget.RichTextSegment) {
		for _, s := range segs {
			switch t := s.(type) {
			case *widget.ImageSegment:
				shown = append(shown, t.Source.String())
			case *widget.HyperlinkSegment:
				if strings.HasPrefix(t.Text, "[picture from ") {
					held = append(held, t)
				}
			case *widget.ParagraphSegment:
				walk(t.Texts)
			case *widget.ListSegment:
				walk(t.Items)
			}
		}
	}
	walk(segs)
	return shown, held
}

// TestMarkdownPicturesFromElsewhere: a document's pictures from the web or
// a network share wait until the reader asks; its own are shown.
func TestMarkdownPicturesFromElsewhere(t *testing.T) {
	dir := t.TempDir()
	m := newMDView(vfs.NewLocal(), dir)
	doc := "# Read me\n\n![badge](https://evil.example/track.png)\n\n![share](//evil-host/share/x.png)\n\n![own](pics/a.png)\n\n- ![in a list](http://evil.example/l.png)\n"
	var shown []string
	var held []*widget.HyperlinkSegment
	uiDoWait(func() {
		m.SetText(doc, false)
		shown, held = mdPictures(m.rt.Segments)
	})
	if len(shown) != 1 || !strings.HasSuffix(strings.ReplaceAll(shown[0], "\\", "/"), "/pics/a.png") || len(held) != 3 {
		t.Fatalf("shown %v, held %d", shown, len(held))
	}
	if !strings.Contains(held[0].Text, "https://evil.example/track.png") {
		t.Error(held[0].Text)
	}
	uiDoWait(func() {
		held[0].OnTapped() // the reader asks
		shown, held = mdPictures(m.rt.Segments)
	})
	if len(shown) != 4 || len(held) != 0 {
		t.Fatalf("after asking: shown %v, held %d", shown, len(held))
	}
	// another document is asked about anew
	uiDoWait(func() {
		m.SetText("![x](https://evil.example/2.png)", false)
		shown, held = mdPictures(m.rt.Segments)
	})
	if len(shown) != 0 || len(held) != 1 {
		t.Fatalf("next document: shown %v, held %d", shown, len(held))
	}
}
