// Package picdiff compares two pictures pixel by pixel: how many pixels
// differ at all, how many visibly, where, and a picture of it; and puts
// them together with a dividing line (the left part of one, the right of
// the other) to look at them in turn.
package picdiff

import (
	"image"
	"image/color"
	"image/draw"

	xdraw "golang.org/x/image/draw"
)

// Visible is how far apart a pixel's colour must be (of 255, in the
// channel that differs most) to count as visibly changed: below it, the
// noise of JPEG compression and the like.
const Visible = 24

// Patch is how many visibly changed pixels touching each other make a
// change, not noise: a changed letter of text has more.
const Patch = 8

// Result is what differs.
type Result struct {
	W, H     int             // the size compared (the first picture's)
	Scaled   bool            // the second was of another size and was scaled to it
	Differ   int             // pixels not exactly the same
	Visibly  int             // pixels apart by Visible or more, in patches of Patch or more touching ones
	Specks   int             // pixels apart by Visible or more in smaller groups (noise)
	Box      image.Rectangle // around all the changed areas
	Areas    int             // changed areas (patches)
	Biggest  image.Rectangle // around the largest of them
	MaxDelta int             // the largest difference in a channel
	Picture  *image.NRGBA
}

// RGBA gives the picture as NRGBA of the size w×h (scaled if it is not).
func RGBA(img image.Image, w, h int) *image.NRGBA {
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	if b.Dx() == w && b.Dy() == h {
		draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
		return out
	}
	xdraw.CatmullRom.Scale(out, out.Bounds(), img, b, draw.Src, nil)
	return out
}

// Compare compares b with a (b scaled to a's size if it is not), and
// draws a's pixels faded to grey, the changed patches red, and pixels
// changed a little or alone (compression noise) faintly yellow.
func Compare(a, b image.Image) Result {
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	r := Result{W: w, H: h, Scaled: b.Bounds().Dx() != w || b.Bounds().Dy() != h}
	pa, pb := RGBA(a, w, h), RGBA(b, w, h)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	seen := make([]bool, w*h) // apart by Visible or more
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*pa.Stride + x*4
			d := 0
			for c := 0; c < 4; c++ {
				v := int(pa.Pix[i+c]) - int(pb.Pix[i+c])
				if v < 0 {
					v = -v
				}
				d = max(d, v)
			}
			g := uint8((299*int(pa.Pix[i]) + 587*int(pa.Pix[i+1]) + 114*int(pa.Pix[i+2])) / 1000)
			g = 150 + g/4 // faded: what is the same steps back
			o := out.Pix[i : i+4 : i+4]
			o[0], o[1], o[2], o[3] = g, g, g, 255
			if d == 0 {
				continue
			}
			o[0], o[2] = min(255, g+45), g-60 // a faint yellow
			r.Differ++
			r.MaxDelta = max(r.MaxDelta, d)
			seen[y*w+x] = d >= Visible
		}
	}
	// groups of touching pixels (8 ways), each taken out of seen as found
	minX, minY, maxX, maxY := w, h, -1, -1
	var group, stack []int
	biggest := 0
	for start := range seen {
		if !seen[start] {
			continue
		}
		seen[start] = false
		group, stack = group[:0], append(stack[:0], start)
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			group = append(group, p)
			x, y := p%w, p/w
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if xx, yy := x+dx, y+dy; xx >= 0 && yy >= 0 && xx < w && yy < h && seen[yy*w+xx] {
						seen[yy*w+xx] = false
						stack = append(stack, yy*w+xx)
					}
				}
			}
		}
		if len(group) < Patch {
			r.Specks += len(group)
			continue
		}
		r.Visibly += len(group)
		r.Areas++
		gx0, gy0, gx1, gy1 := w, h, -1, -1
		for _, p := range group {
			x, y := p%w, p/w
			gx0, gy0, gx1, gy1 = min(gx0, x), min(gy0, y), max(gx1, x), max(gy1, y)
			i := y*out.Stride + x*4
			out.Pix[i], out.Pix[i+1], out.Pix[i+2] = 230, 20, 40
			minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
		}
		if len(group) > biggest {
			biggest, r.Biggest = len(group), image.Rect(gx0, gy0, gx1+1, gy1+1)
		}
	}
	if maxX >= 0 {
		r.Box = image.Rect(minX, minY, maxX+1, maxY+1)
	}
	r.Picture = out
	return r
}

// Split puts a's part left of x (0..1 of the width) and b's right of
// it, with a thin line between; both of size w×h already.
func Split(a, b *image.NRGBA, x float64) *image.NRGBA {
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	out := image.NewNRGBA(a.Bounds())
	cut := int(x * float64(w))
	cut = max(0, min(cut, w))
	for y := 0; y < h; y++ {
		row := y * a.Stride
		copy(out.Pix[row:row+cut*4], a.Pix[row:row+cut*4])
		copy(out.Pix[row+cut*4:row+w*4], b.Pix[row+cut*4:row+w*4])
	}
	line := color.NRGBA{255, 255, 255, 255}
	for y := 0; y < h; y++ {
		for dx := -1; dx <= 0; dx++ {
			if c := cut + dx; c >= 0 && c < w {
				out.SetNRGBA(c, y, line)
			}
		}
	}
	return out
}

// Fit gives the size of a picture of w×h made no larger than max on its
// longer side.
func Fit(w, h, most int) (int, int) {
	if w <= most && h <= most {
		return w, h
	}
	if w >= h {
		return most, max(1, h*most/w)
	}
	return max(1, w*most/h), most
}
