package pics

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"path"
	"strings"

	"golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // reading only
)

// Options says what Convert does.
type Options struct {
	MaxW, MaxH int    // fit inside (0: no limit); pictures are never enlarged
	Format     string // "" keeps the format; "jpg", "png", "gif", "bmp"
	Quality    int    // JPEG quality, 1–100 (0: 90)
	Rotate     int    // clockwise: 0, 90, 180, 270
	AutoOrient bool   // turn the picture as its EXIF orientation says
}

// Result is a converted picture.
type Result struct {
	Data          []byte
	Ext           string // "jpg", "png"…
	Width, Height int
}

// Exts are the extensions Convert reads.
var Exts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".bmp": true, ".webp": true,
	".heic": true, ".heif": true, ".avif": true} // with a program installed: see HEIFDecoder

// IsPicture tells whether Convert reads name.
func IsPicture(name string) bool { return Exts[strings.ToLower(path.Ext(name))] }

// Convert reads a picture and writes it as o says. Metadata (EXIF, GPS)
// does not survive: the picture is encoded again.
func Convert(r io.Reader, o Options) (*Result, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	img, format, err := image.Decode(bytes.NewReader(raw))
	heif := false
	if err != nil && IsHEIF(raw) {
		img, err = decodeHEIF(raw)
		format, heif = "jpg", true // written back as JPEG: Go has no HEIC encoder
	}
	if err != nil {
		return nil, err
	}
	if format == "jpeg" {
		format = "jpg"
	}
	if o.AutoOrient && !heif { // the decoder has turned it already
		if e, err := ReadExif(bytes.NewReader(raw)); err == nil && e.Orientation > 1 {
			img = Orient(img, e.Orientation)
		}
	}
	switch o.Rotate {
	case 0:
	case 90:
		img = Orient(img, 6)
	case 180:
		img = Orient(img, 3)
	case 270:
		img = Orient(img, 8)
	default:
		return nil, fmt.Errorf("rotation by %d degrees", o.Rotate)
	}
	img = Fit(img, o.MaxW, o.MaxH)
	out := o.Format
	if out == "" {
		out = format
	}
	if out == "jpeg" {
		out = "jpg"
	}
	var buf bytes.Buffer
	switch out {
	case "jpg":
		q := o.Quality
		if q <= 0 || q > 100 {
			q = 90
		}
		err = jpeg.Encode(&buf, flatten(img), &jpeg.Options{Quality: q})
	case "png", "webp": // no WebP encoder: PNG keeps the quality
		out = "png"
		err = png.Encode(&buf, img)
	case "gif":
		err = gif.Encode(&buf, img, nil)
	case "bmp":
		err = bmp.Encode(&buf, flatten(img))
	default:
		return nil, errors.New("unknown format " + out)
	}
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	return &Result{Data: buf.Bytes(), Ext: out, Width: b.Dx(), Height: b.Dy()}, nil
}

// Fit scales img down to fit w × h (a 0 is no limit), keeping its shape.
func Fit(img image.Image, w, h int) image.Image {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	scale := 1.0
	if w > 0 && sw > w {
		scale = float64(w) / float64(sw)
	}
	if h > 0 && float64(sh)*scale > float64(h) {
		scale = float64(h) / float64(sh)
	}
	if scale >= 1 {
		return img
	}
	nw, nh := max(1, int(float64(sw)*scale+0.5)), max(1, int(float64(sh)*scale+0.5))
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// Orient turns img as EXIF orientation o (2–8) describes, to show it the
// right way up.
func Orient(img image.Image, o int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			default:
				dx, dy = x, y
			}
			dst.SetNRGBA(dx, dy, src.NRGBAAt(x, y))
		}
	}
	return dst
}

// flatten puts img on white: JPEG and BMP have no transparency.
func flatten(img image.Image) image.Image {
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}

// Orientation is the EXIF orientation of a JPEG's bytes (1 when unknown).
func Orientation(data []byte) int {
	if e, err := ReadExif(bytes.NewReader(data)); err == nil && e.Orientation > 1 && e.Orientation <= 8 {
		return e.Orientation
	}
	return 1
}

// DecodeShown is DecodeOriented for one picture to show: a HEIC, HEIF or
// AVIF goes through the program HEIFDecoder names (it turns the picture
// itself). Not for many files at once: each one starts that program.
func DecodeShown(data []byte) (image.Image, string, error) {
	img, format, err := DecodeOriented(data)
	if err == nil || !IsHEIF(data) {
		return img, format, err
	}
	img, err = decodeHEIF(data)
	if err != nil {
		return nil, "", err
	}
	return img, "heif", nil
}

// DecodeOriented decodes a picture and turns it the right way up.
func DecodeOriented(data []byte) (image.Image, string, error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	if o := Orientation(data); o > 1 {
		img = Orient(img, o)
	}
	return img, format, nil
}
