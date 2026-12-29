// Package watermark puts a line of text on pictures and PDF pages: across
// the middle on the slant, or small in the bottom right corner. The text
// is drawn here with the Go font (Latin, Cyrillic, Greek), so it looks the
// same on a picture and in a PDF. Results go next to the file as
// "name (watermark).ext"; the original is never changed.
package watermark

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/math/fixed"

	"twinfm/internal/pdftools"
	"twinfm/internal/pics"
)

// Place is where the text goes.
type Place int

const (
	Across Place = iota // across the middle, on the slant
	Corner              // small, in the bottom right corner
)

// Tr translates the word put in a result's name; the UI sets it.
var Tr = func(s string) string { return s }

// TextImage draws text in white with a dark edge, size pixels high, on a
// clear background, opacity (0–1) applied.
func TextImage(text string, size float64, opacity float64) (*image.NRGBA, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New(Tr("no text for the watermark"))
	}
	f, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	defer face.Close()
	m := face.Metrics()
	edge := int(math.Max(1, size/24))
	w := font.MeasureString(face, text).Ceil() + 4*edge
	h := (m.Ascent + m.Descent).Ceil() + 4*edge
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	base := fixed.P(2*edge, 2*edge+m.Ascent.Ceil())
	dark := image.NewUniform(color.NRGBA{0, 0, 0, 255})
	light := image.NewUniform(color.NRGBA{255, 255, 255, 255})
	d := &font.Drawer{Dst: img, Face: face}
	for dx := -edge; dx <= edge; dx++ {
		for dy := -edge; dy <= edge; dy++ {
			if dx == 0 && dy == 0 {
				continue
			}
			d.Src, d.Dot = dark, base.Add(fixed.P(dx, dy))
			d.DrawString(text)
		}
	}
	d.Src, d.Dot = light, base
	d.DrawString(text)
	// opacity last: drawn see-through, the white would show the dark edge
	// under it and come out grey
	op := math.Max(0, math.Min(1, opacity))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = uint8(float64(img.Pix[i]) * op)
	}
	return img, nil
}

// Picture draws the text on a copy of src.
func Picture(src image.Image, text string, place Place, opacity float64) (*image.NRGBA, error) {
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	W, H := float64(b.Dx()), float64(b.Dy())
	short := math.Min(W, H)
	if place == Corner {
		size := math.Max(12, short*0.045)
		t, err := TextImage(text, size, opacity)
		if err != nil {
			return nil, err
		}
		tw, th := t.Bounds().Dx(), t.Bounds().Dy()
		if float64(tw) > W*0.9 { // a long text on a narrow picture
			t, _ = TextImage(text, size*W*0.9/float64(tw), opacity)
			tw, th = t.Bounds().Dx(), t.Bounds().Dy()
		}
		m := int(short * 0.025)
		at := image.Pt(b.Dx()-tw-m, b.Dy()-th-m)
		draw.Draw(out, image.Rectangle{at, at.Add(image.Pt(tw, th))}, t, image.Point{}, draw.Over)
		return out, nil
	}
	t, err := TextImage(text, 200, opacity)
	if err != nil {
		return nil, err
	}
	tw, th := float64(t.Bounds().Dx()), float64(t.Bounds().Dy())
	angle := math.Atan2(H, W) // along the diagonal, from bottom left to top right
	s := 0.75 * math.Hypot(W, H) / tw
	s = math.Min(s, 0.22*short/th)
	cos, sin := math.Cos(-angle)*s, math.Sin(-angle)*s
	// dst = centre + R(-angle)·S(s)·(src - text centre)
	cx, cy := W/2, H/2
	m := f64.Aff3{
		cos, -sin, cx - cos*tw/2 + sin*th/2,
		sin, cos, cy - sin*tw/2 - cos*th/2,
	}
	draw.BiLinear.Transform(out, m, t, t.Bounds(), draw.Over, nil)
	return out, nil
}

// Name is the result's path for in: "name (watermark).ext", free.
func Name(in string) string {
	ext := filepath.Ext(in)
	return pdftools.Free(strings.TrimSuffix(in, ext) + " (" + Tr("watermark") + ")" + ext)
}

// PictureFile writes a watermarked copy of a JPEG or PNG (turned upright
// as its EXIF says; the copy has no EXIF: no camera, place or time).
func PictureFile(ctx context.Context, in, text string, place Place, opacity float64) (string, error) {
	data, err := os.ReadFile(in)
	if err != nil {
		return "", err
	}
	src, format, err := pics.DecodeOriented(data)
	if err != nil {
		return "", fmt.Errorf("%s: %w", filepath.Base(in), err)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	img, err := Picture(src, text, place, opacity)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	ext := strings.ToLower(filepath.Ext(in))
	switch {
	case format == "png" || ext == ".png":
		err = png.Encode(&buf, img)
	case format == "jpeg" || ext == ".jpg" || ext == ".jpeg":
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92})
	default:
		return "", fmt.Errorf(Tr("%s: only JPEG and PNG pictures get a watermark"), filepath.Base(in))
	}
	if err != nil {
		return "", err
	}
	out := Name(in)
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	_, err = f.Write(buf.Bytes())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(out)
		return "", err
	}
	return out, nil
}

// PDFFile writes a copy of a PDF with the text on every page.
func PDFFile(ctx context.Context, in, text string, place Place, opacity float64) (string, error) {
	t, err := TextImage(text, 200, 1)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, t); err != nil {
		return "", err
	}
	desc := fmt.Sprintf("pos:c, rot:35, scale:0.8 rel, opacity:%.2f", opacity)
	if place == Corner {
		desc = fmt.Sprintf("pos:br, rot:0, scale:0.3 rel, offset:-20 20, opacity:%.2f", opacity)
	}
	ext := filepath.Ext(in)
	return pdftools.Stamp(ctx, in, buf.Bytes(), desc, strings.TrimSuffix(in, ext)+" ("+Tr("watermark")+")"+ext)
}

// Can says whether a file can get a watermark.
func Can(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".pdf":
		return true
	}
	return false
}
