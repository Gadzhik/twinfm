package pics

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"regexp"
	"strings"
)

// EditSigns are what a picture's own file says about having been changed
// since the camera made it. Each is a sign, not proof: an editor may
// have changed only the size or the colours, and a careful forger leaves
// none of them. The file's bytes are all read (a JPEG's thumbnail is
// compared with its picture).
func EditSigns(data []byte) []string {
	var signs []string
	e, _ := ReadExif(bytes.NewReader(data))
	if e != nil {
		if ed := editorName(e.Software); ed != "" {
			signs = append(signs, fmt.Sprintf("Saved by a picture editor: %s (it may have changed only the size or the colours).", ed))
		}
		if !e.Changed.IsZero() && !e.Taken.IsZero() {
			if d := e.Changed.Sub(e.Taken); d > 2*60e9 {
				signs = append(signs, fmt.Sprintf("Saved again %s after it was taken (EXIF's DateTime against DateTimeOriginal).", roughSpan(d.Hours())))
			}
		}
	}
	sw := ""
	if e != nil {
		sw = e.Software
	}
	signs = append(signs, xmpSigns(data, sw)...)
	signs = append(signs, c2paSigns(data)...)
	if t := thumbCheck(data); t != "" {
		signs = append(signs, t)
	}
	return signs
}

func roughSpan(h float64) string {
	switch {
	case h < 1:
		return fmt.Sprintf("%.0f minutes", h*60)
	case h < 48:
		return fmt.Sprintf("%.0f hours", h)
	case h < 24*60:
		return fmt.Sprintf("%.0f days", h/24)
	}
	return fmt.Sprintf("%.1f years", h/24/365.25)
}

// editors are names that picture editors write into EXIF's Software; a
// camera writes its firmware ("Ver.1.02") and a phone its system's version.
var editors = []string{"Photoshop", "Lightroom", "GIMP", "Affinity", "Pixelmator", "Capture One", "ACDSee", "Snapseed", "PicsArt", "Facetune",
	"Canva", "Paint.NET", "Luminar", "DxO", "darktable", "RawTherapee", "ViewNX", "Picasa", "Polarr", "VSCO", "Meitu", "Fotor", "PhotoScape",
	"Photopea", "Krita", "Paint Shop", "PaintShop", "Corel", "Digital Photo Professional", "Aperture", "Darkroom", "Lightroom Mobile", "Remini", "FaceApp"}

func editorName(sw string) string {
	l := strings.ToLower(sw)
	for _, n := range editors {
		if strings.Contains(l, strings.ToLower(n)) {
			return strings.TrimSpace(sw)
		}
	}
	return ""
}

var (
	xmpToolRe    = regexp.MustCompile(`(?:xmp:CreatorTool|stEvt:softwareAgent)(?:="|>)([^"<]{2,80})`)
	xmpActionRe  = regexp.MustCompile(`stEvt:action(?:="|>)([a-z ]{3,20})`)
	sourceTypeRe = regexp.MustCompile(`digitalsourcetype/(\w+)`)
)

// aiSource names the IPTC digital source types that say a generator made
// or changed the picture (cv.iptc.org/newscodes/digitalsourcetype).
var aiSource = map[string]string{
	"trainedAlgorithmicMedia":              "made by generative AI",
	"compositeWithTrainedAlgorithmicMedia": "partly made by generative AI",
	"algorithmicMedia":                     "made by a program, not a camera",
	"compositeSynthetic":                   "a composite with made-up parts",
	"algorithmicallyEnhanced":              "enhanced by a program",
	"composite":                            "a composite of several pictures",
}

// xmpSigns: the editing history and tools XMP lists, and a digital source
// type that marks a generated picture.
func xmpSigns(data []byte, software string) []string {
	i := bytes.Index(data, []byte("<x:xmpmeta"))
	if i < 0 {
		return nil
	}
	j := bytes.Index(data[i:], []byte("</x:xmpmeta>"))
	if j < 0 || j > 4<<20 {
		j = min(len(data)-i, 4<<20)
	}
	x := string(data[i : i+j])
	var out []string
	var tools []string
	seen := map[string]bool{}
	for _, m := range xmpToolRe.FindAllStringSubmatch(x, -1) {
		// a camera writes itself there too; the EXIF's editor is said already
		if t := strings.TrimSpace(m[1]); !seen[t] && editorName(t) != "" && t != strings.TrimSpace(software) {
			seen[t] = true
			tools = append(tools, t)
		}
	}
	var actions []string
	for _, m := range xmpActionRe.FindAllStringSubmatch(x, -1) {
		if a := strings.TrimSpace(m[1]); !seen["a:"+a] {
			seen["a:"+a] = true
			actions = append(actions, a)
		}
	}
	if len(actions) > 0 {
		out = append(out, fmt.Sprintf("XMP keeps an editing history: %s.", strings.Join(actions, ", ")))
	}
	if len(tools) > 0 {
		out = append(out, fmt.Sprintf("XMP names picture editors that saved it: %s.", strings.Join(tools, "; ")))
	}
	if strings.Contains(x, "DerivedFrom") || strings.Contains(x, "DocumentAncestors") {
		out = append(out, "XMP says it was made from another file (DerivedFrom, DocumentAncestors).")
	}
	for _, m := range sourceTypeRe.FindAllStringSubmatch(x, -1) {
		if w, ok := aiSource[m[1]]; ok && !seen["s:"+m[1]] {
			seen["s:"+m[1]] = true
			out = append(out, fmt.Sprintf("XMP marks it as %s (IPTC digital source type %s).", w, m[1]))
		}
	}
	return out
}

// c2paSigns: Content Credentials (C2PA): a signed record of how the
// picture was made, in JUMBF boxes (APP11 in a JPEG). TwinFM reads the
// actions and the source type written there but does not check the
// signature.
func c2paSigns(data []byte) []string {
	if j := jpegJUMBF(data); j != nil {
		data = j
	}
	if !bytes.Contains(data, []byte("c2pa")) || !bytes.Contains(data, []byte("jumb")) {
		return nil
	}
	var acts []string
	seen := map[string]bool{}
	for _, a := range cborTexts(data, "action") {
		if a = strings.TrimPrefix(a, "c2pa."); !seen[a] {
			seen[a] = true
			acts = append(acts, a)
		}
	}
	s := "It has Content Credentials (C2PA), a signed record of how it was made; TwinFM does not check the signature: open it at contentcredentials.org/verify."
	if len(acts) > 0 {
		s += " Actions written there: " + strings.Join(acts, ", ") + "."
	}
	if g := cborTexts(data, "claim_generator"); len(g) > 0 {
		s += " Made by: " + g[0] + "."
	}
	out := []string{s}
	for _, m := range sourceTypeRe.FindAllSubmatch(data, -1) {
		if w, ok := aiSource[string(m[1])]; ok && !seen["s:"+string(m[1])] {
			seen["s:"+string(m[1])] = true
			out = append(out, fmt.Sprintf("Its Content Credentials mark it as %s (%s).", w, m[1]))
		}
	}
	return out
}

// jpegJUMBF joins a JPEG's APP11 segments into the JUMBF they carry: a
// big C2PA record is split over several, each with its own header
// ("JP", box instance, sequence number, then the box's 8-byte header
// again), which would cut its strings apart. nil when there are none.
func jpegJUMBF(data []byte) []byte {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil
	}
	var out []byte
	for p := 2; p+4 <= len(data); {
		if data[p] != 0xFF || data[p+1] == 0xDA || data[p+1] == 0xD9 {
			break
		}
		n := int(binary.BigEndian.Uint16(data[p+2:]))
		if n < 2 || p+2+n > len(data) {
			break
		}
		seg := data[p+4 : p+2+n]
		if data[p+1] == 0xEB && len(seg) > 16 && string(seg[:2]) == "JP" {
			body := seg[8:] // JP, En, Z
			if binary.BigEndian.Uint32(seg[4:8]) > 1 {
				body = body[8:] // the box header, repeated
			}
			out = append(out, body...)
		}
		p += 2 + n
	}
	return out
}

// cborTexts are the text strings that follow the CBOR key key, in
// order (a CBOR text is its length, then the bytes: nothing ends it).
func cborTexts(data []byte, key string) []string {
	if len(key) >= 24 {
		return nil
	}
	k := append([]byte{byte(0x60 + len(key))}, key...)
	var out []string
	for at := 0; ; {
		i := bytes.Index(data[at:], k)
		if i < 0 {
			return out
		}
		p := at + i + len(k)
		at = p
		if p >= len(data) {
			return out
		}
		n, h := 0, data[p]
		switch {
		case h >= 0x60 && h < 0x78:
			n, p = int(h-0x60), p+1
		case h == 0x78 && p+1 < len(data):
			n, p = int(data[p+1]), p+2
		default:
			continue
		}
		if p+n <= len(data) && n <= 200 {
			if s := string(data[p : p+n]); isPrintable(s) {
				out = append(out, s)
			}
		}
	}
}

func isPrintable(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0xFFFD {
			return false
		}
	}
	return s != ""
}

// thumbCheck compares a JPEG's EXIF thumbnail with the picture. A camera
// makes both at once; an editor that crops or paints over the picture
// and keeps the old thumbnail leaves them different. Calibrated on
// 2026-12-21: four real photos (a camera's own, after Photoshop,
// Lightroom and a perspective fix) differ by at most 0.36 in their worst
// spot; the same photos cropped, mirrored or with a sixth painted over,
// the thumbnail kept, by 1.3 to 3.1. A small painted spot (1/25) gave
// 0.52: missed, rather than calling a real photo changed.
func thumbCheck(data []byte) string {
	thumb := exifThumb(data)
	if thumb == nil {
		return ""
	}
	t, err := jpeg.Decode(bytes.NewReader(thumb))
	if err != nil {
		return ""
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width*cfg.Height > 80e6 {
		return ""
	}
	m, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	tr := trimDark(t)
	if tr.Dx() < 16 || tr.Dy() < 16 {
		return ""
	}
	ma := float64(m.Bounds().Dx()) / float64(m.Bounds().Dy())
	ta := float64(tr.Dx()) / float64(tr.Dy())
	if math.Abs(ta-ma)/ma > 0.06 {
		return fmt.Sprintf("The EXIF thumbnail has another shape (%d×%d against %d×%d): the picture was cropped or turned after the thumbnail was made.", tr.Dx(), tr.Dy(), m.Bounds().Dx(), m.Bounds().Dy())
	}
	const w, h = 32, 24
	a, b := cells(m, m.Bounds(), w, h), cells(t, tr, w, h)
	worst := 0.0
	for y := 0; y+3 <= h; y++ {
		for x := 0; x+3 <= w; x++ {
			d := 0.0
			for yy := y; yy < y+3; yy++ {
				for xx := x; xx < x+3; xx++ {
					d += math.Abs(a[yy*w+xx] - b[yy*w+xx])
				}
			}
			worst = max(worst, d/9)
		}
	}
	if worst >= 1.0 {
		return "The EXIF thumbnail shows something else than the picture: it was changed after the thumbnail was made (cropped, painted over, mirrored), and the program kept the old thumbnail. Open both to compare (exiftool -b -ThumbnailImage)."
	}
	return ""
}

// exifThumb is the JPEG thumbnail in a JPEG's EXIF (IFD1), nil when none.
func exifThumb(data []byte) []byte {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil
	}
	for p := 2; p+4 <= len(data); {
		if data[p] != 0xFF || data[p+1] == 0xDA || data[p+1] == 0xD9 {
			return nil
		}
		n := int(binary.BigEndian.Uint16(data[p+2:]))
		if n < 2 || p+2+n > len(data) {
			return nil
		}
		seg := data[p+4 : p+2+n]
		if data[p+1] == 0xE1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			b := seg[6:]
			t := &tiff{b: b}
			switch string(b[:2]) {
			case "II":
				t.bo = binary.LittleEndian
			case "MM":
				t.bo = binary.BigEndian
			default:
				return nil
			}
			ifd0 := t.u32(4)
			next := t.u32(ifd0 + 2 + 12*t.u16(ifd0))
			if next <= 0 {
				return nil
			}
			ifd1 := t.ifd(next)
			off, ok1 := ifd1[0x0201]
			ln, ok2 := ifd1[0x0202]
			if !ok1 || !ok2 {
				return nil
			}
			o, l := t.int(off), t.int(ln)
			if o <= 0 || l <= 0 || o+l > len(b) {
				return nil
			}
			return b[o : o+l]
		}
		p += 2 + n
	}
	return nil
}

// trimDark is the thumbnail without the black bars a camera adds to fit
// it to 4:3.
func trimDark(img image.Image) image.Rectangle {
	dark := func(x0, y0, x1, y1 int) bool {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				if r>>8 > 24 || g>>8 > 24 || b>>8 > 24 {
					return false
				}
			}
		}
		return true
	}
	r := img.Bounds()
	for r.Dy() > 4 && dark(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+1) {
		r.Min.Y++
	}
	for r.Dy() > 4 && dark(r.Min.X, r.Max.Y-1, r.Max.X, r.Max.Y) {
		r.Max.Y--
	}
	for r.Dx() > 4 && dark(r.Min.X, r.Min.Y, r.Min.X+1, r.Max.Y) {
		r.Min.X++
	}
	for r.Dx() > 4 && dark(r.Max.X-1, r.Min.Y, r.Max.X, r.Max.Y) {
		r.Max.X--
	}
	return r
}

// cells is the brightness of w×h cells of r, normalised (mean 0, spread
// 1), so a thumbnail made with other brightness still compares.
func cells(img image.Image, r image.Rectangle, w, h int) []float64 {
	out := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			x0, x1 := r.Min.X+x*r.Dx()/w, r.Min.X+(x+1)*r.Dx()/w
			y0, y1 := r.Min.Y+y*r.Dy()/h, r.Min.Y+(y+1)*r.Dy()/h
			sx, sy := max(1, (x1-x0)/8), max(1, (y1-y0)/8)
			s, n := 0.0, 0
			for yy := y0; yy < y1; yy += sy {
				for xx := x0; xx < x1; xx += sx {
					cr, cg, cb, _ := img.At(xx, yy).RGBA()
					s += 0.299*float64(cr>>8) + 0.587*float64(cg>>8) + 0.114*float64(cb>>8)
					n++
				}
			}
			if n > 0 {
				out[y*w+x] = s / float64(n)
			}
		}
	}
	var m, sd float64
	for _, v := range out {
		m += v
	}
	m /= float64(len(out))
	for _, v := range out {
		sd += (v - m) * (v - m)
	}
	sd = math.Sqrt(sd / float64(len(out)))
	for i := range out {
		out[i] = (out[i] - m) / (sd + 1e-9)
	}
	return out
}
