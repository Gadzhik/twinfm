// Package fontview draws a sample of a font file (TrueType, OpenType, a
// collection's first font): its name, the alphabets it has, digits and
// signs, and a sentence at several sizes, as one picture.
package fontview

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"path/filepath"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// Is says whether a name is a font file this draws.
func Is(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ttf", ".otf", ".ttc", ".otc":
		return true
	}
	return false
}

// Info is what the font says of itself.
type Info struct {
	Family, Style, Version string
	Glyphs                 int
	Cyrillic, Greek        bool
	Fonts                  int // in a collection; 1 otherwise
}

func parse(data []byte) (*sfnt.Font, int, error) {
	if c, err := opentype.ParseCollection(data); err == nil && c.NumFonts() > 0 {
		f, err := c.Font(0)
		return f, c.NumFonts(), err
	}
	f, err := opentype.Parse(data)
	return f, 1, err
}

func has(f *sfnt.Font, buf *sfnt.Buffer, s string) bool {
	for _, r := range s {
		if i, err := f.GlyphIndex(buf, r); err != nil || i == 0 {
			return false
		}
	}
	return true
}

// Read reads a font's names and what it covers.
func Read(data []byte) (*sfnt.Font, Info, error) {
	f, n, err := parse(data)
	if err != nil {
		return nil, Info{}, errors.New("not a font TwinFM can read (TrueType or OpenType)")
	}
	var buf sfnt.Buffer
	in := Info{Glyphs: f.NumGlyphs(), Fonts: n}
	in.Family, _ = f.Name(&buf, sfnt.NameIDTypographicFamily)
	if in.Family == "" {
		in.Family, _ = f.Name(&buf, sfnt.NameIDFamily)
	}
	in.Style, _ = f.Name(&buf, sfnt.NameIDTypographicSubfamily)
	if in.Style == "" {
		in.Style, _ = f.Name(&buf, sfnt.NameIDSubfamily)
	}
	in.Version, _ = f.Name(&buf, sfnt.NameIDVersion)
	in.Cyrillic = has(f, &buf, "АБВЖЯабвжя")
	in.Greek = has(f, &buf, "ΑΒΓΩαβγω")
	return f, in, nil
}

// Tr translates the few words drawn in the Go font; the UI sets it.
var Tr = func(s string) string { return s }

// Render draws the sample width pixels wide.
func Render(data []byte, width int) (image.Image, Info, error) {
	f, in, err := Read(data)
	if err != nil {
		return nil, in, err
	}
	gf, _ := opentype.Parse(goregular.TTF)
	type line struct {
		f    *sfnt.Font
		size float64
		text string
		gray bool
	}
	var lines []line
	title := strings.TrimSpace(in.Family + " " + in.Style)
	if title == "" {
		title = "?"
	}
	lines = append(lines, line{f, 40, title, false})
	about := fmt.Sprintf(Tr("%d glyphs"), in.Glyphs)
	if in.Version != "" {
		about += " · " + in.Version
	}
	if in.Fonts > 1 {
		about += " · " + fmt.Sprintf(Tr("the first of %d fonts in the file"), in.Fonts)
	}
	if !in.Cyrillic {
		about += " · " + Tr("no Cyrillic")
	}
	lines = append(lines, line{gf, 15, about, true}, line{nil, 12, "", false})
	lines = append(lines,
		line{f, 26, "ABCDEFGHIJKLMNOPQRSTUVWXYZ", false},
		line{f, 26, "abcdefghijklmnopqrstuvwxyz", false})
	if in.Cyrillic {
		lines = append(lines,
			line{f, 26, "АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЪЫЬЭЮЯ", false},
			line{f, 26, "абвгдеёжзийклмнопрстуфхцчшщъыьэюя", false})
	}
	if in.Greek {
		lines = append(lines, line{f, 26, "ΑΒΓΔΕΖΗΘΙΚΛΜΝΞΟΠΡΣΤΥΦΧΨΩ αβγδεζηθικλμνξοπρστυφχψω", false})
	}
	lines = append(lines, line{f, 26, "0123456789 .,:;!?«»\"'()[]{}<>@#$%&*+-=/\\|~ €£₽", false}, line{nil, 12, "", false})
	latin, cyr := "The quick brown fox jumps over the lazy dog.", "Съешь же ещё этих мягких французских булок."
	for _, s := range []float64{12, 16, 20, 28, 40, 56, 72} {
		lines = append(lines, line{gf, 12, fmt.Sprintf("%g pt", s), true})
		switch {
		case !in.Cyrillic:
			lines = append(lines, line{f, s, latin, false})
		case s < 28: // small: both fit on one line
			lines = append(lines, line{f, s, latin + " " + cyr, false})
		default:
			lines = append(lines, line{f, s, latin, false}, line{f, s, cyr, false})
		}
	}
	const pad = 24
	h := pad
	type placed struct {
		line
		face font.Face
		y    int
	}
	var ps []placed
	for _, l := range lines {
		if l.f == nil {
			h += int(l.size)
			continue
		}
		face, err := opentype.NewFace(l.f, &opentype.FaceOptions{Size: l.size, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			return nil, in, err
		}
		m := face.Metrics()
		h += m.Ascent.Ceil()
		ps = append(ps, placed{l, face, h})
		h += m.Descent.Ceil() + int(l.size*0.35)
	}
	h += pad
	img := image.NewRGBA(image.Rect(0, 0, width, h))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	ink := image.NewUniform(color.RGBA{0x18, 0x18, 0x18, 0xff})
	grey := image.NewUniform(color.RGBA{0x70, 0x70, 0x70, 0xff})
	for _, p := range ps {
		src := ink
		if p.gray {
			src = grey
		}
		d := &font.Drawer{Dst: img, Src: src, Face: p.face, Dot: fixed.P(pad, p.y)}
		d.DrawString(clip(p.face, p.text, fixed.I(width-2*pad)))
		p.face.Close()
	}
	return img, in, nil
}

// clip cuts s to fit w, with "…".
func clip(face font.Face, s string, w fixed.Int26_6) string {
	if font.MeasureString(face, s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && font.MeasureString(face, string(r)+"…") > w {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}
