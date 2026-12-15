// Package pics converts pictures (size, format, rotation) and reads the
// EXIF data of JPEG, HEIC/HEIF/AVIF, WebP and PNG files.
package pics

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// Exif is what a camera or phone wrote into a JPEG.
type Exif struct {
	Make, Model string
	// Taken is when the photo was taken: DateTimeOriginal, else
	// DateTimeDigitized. Changed is DateTime, when a program last saved
	// the file (an editor, a converter): not the time it was taken, so
	// never used in its place.
	Taken, Changed time.Time
	Orientation    int    // 1 normal … 8; 0 when not given
	Exposure       string // "1/125 s"
	FNumber        float64
	ISO            int
	FocalLength    float64 // mm
	Width, Height  int
	Lat, Lon       float64
	HasGPS         bool
	// more from the GPS (tag numbers as in ExifTool's GPS.pm): height
	// above the sea (negative below it), which way the camera faced
	// (degrees from north, "T" true or "M" magnetic), how far the fix
	// may be off (m), the fix's time in UTC, and the speed
	Altitude    float64
	HasAltitude bool
	Facing      float64
	HasFacing   bool
	FacingRef   string
	GPSError    float64
	GPSTime     time.Time
	Speed       float64
	SpeedUnit   string
	// Place is a place written by name in XMP or IPTC; nil when none.
	Place *Written
	// Offset is the time zone the camera wrote for Taken ("+03:00"):
	// OffsetTimeOriginal, or OffsetTimeDigitized for that date
	Offset         string
	Software, Lens string
	// what tells who took the photo: the camera's and the lens's serial
	// numbers, its owner, the author and the copyright line
	Serial, LensSerial, Owner, Artist, Copyright string
}

// ClockCheck compares the camera's clock with the GPS fix's time (UTC):
// with the camera's time zone, how far they differ; without it, the zone
// they imply. "" when either is missing. A phone's fix may be a few
// minutes older than the photo.
func (e *Exif) ClockCheck() string {
	f, args := e.Clock()
	if f == "" {
		return ""
	}
	return fmt.Sprintf(f, args...)
}

// Clock is ClockCheck as a format, one of a few fixed ones, and its
// values, for the interface to translate.
func (e *Exif) Clock() (string, []any) {
	if e.Taken.IsZero() || e.GPSTime.IsZero() {
		return "", nil
	}
	t := e.Taken
	local := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
	diff := local.Sub(e.GPSTime) // the zone, if the camera's clock is right
	off := func(d time.Duration) (string, []any) {
		d = d.Abs()
		switch {
		case d >= 48*time.Hour:
			return "The camera's clock differs from the GPS time by %g days: its clock was wrong.", []any{math.Round(d.Hours() / 24)}
		case d >= time.Hour:
			return "The camera's clock differs from the GPS time by %g hours: its clock was wrong, or the GPS fix is older than the photo.", []any{math.Round(d.Hours()*10) / 10}
		}
		return "The camera's clock differs from the GPS time by %g minutes: its clock was wrong, or the GPS fix is older than the photo.", []any{math.Round(d.Minutes())}
	}
	if e.Offset != "" {
		zone, _ := offsetDuration(e.Offset)
		if d := diff - zone; d.Abs() > 5*time.Minute {
			return off(d)
		}
		return "The camera's clock agrees with the GPS time (within 5 minutes).", nil
	}
	zone := diff.Round(15 * time.Minute)
	if zone.Abs() > 14*time.Hour {
		return off(diff)
	}
	name := "UTC" + formatOffset(zone)
	if r := (diff - zone).Abs(); r > 2*time.Minute {
		return "By the GPS time, the camera's clock was set to %s, and %g minutes off it (or the GPS fix is older than the photo).", []any{name, math.Round(r.Minutes())}
	}
	return "By the GPS time, the camera's clock was set to %s.", []any{name}
}

// offsetDuration reads "+03:00", "-05:30".
func offsetDuration(s string) (time.Duration, bool) {
	if zoneOffset(s) == "" {
		return 0, false
	}
	h, _ := strconv.Atoi(s[1:3])
	m, _ := strconv.Atoi(s[4:6])
	d := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute
	if s[0] == '-' {
		d = -d
	}
	return d, true
}

func formatOffset(d time.Duration) string {
	sign := "+"
	if d < 0 {
		sign, d = "-", -d
	}
	return fmt.Sprintf("%s%02d:%02d", sign, int(d.Hours()), int(d.Minutes())%60)
}

// Zone is the camera's time zone for Taken, when it wrote one.
func (e *Exif) Zone() *time.Location {
	if d, ok := offsetDuration(e.Offset); ok {
		return time.FixedZone("UTC"+e.Offset, int(d.Seconds()))
	}
	return nil
}

// Private lists what in the EXIF data tells where the photo was taken or
// whose it is, "" kinds left out.
func (e *Exif) Private() []string {
	var ls []string
	if e.HasGPS {
		ls = append(ls, fmt.Sprintf("place (GPS): %.5f, %.5f", e.Lat, e.Lon))
	}
	if !e.Place.Empty() {
		ls = append(ls, "place (written): "+e.Place.String())
	}
	for _, kv := range [][2]string{{"camera serial number", e.Serial}, {"lens serial number", e.LensSerial}, {"camera owner", e.Owner}, {"author", e.Artist}, {"copyright", e.Copyright}} {
		if kv[1] != "" {
			ls = append(ls, kv[0]+": "+kv[1])
		}
	}
	return ls
}

// ErrNoExif is returned for files without EXIF data.
var ErrNoExif = errors.New("no EXIF data")

// ReadExif reads the EXIF block of a JPEG.
func ReadExif(r io.Reader) (*Exif, error) {
	head := make([]byte, 12)
	n, _ := io.ReadFull(r, head)
	head = head[:n]
	if n < 2 || head[0] != 0xFF || head[1] != 0xD8 {
		// WebP, PNG, HEIC: their metadata may be anywhere, so all is read
		rest, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		return otherExif(append(head, rest...))
	}
	br := &byteReader{r: io.MultiReader(bytes.NewReader(head[2:]), r)}
	// EXIF, XMP and IPTC all come before the image data, in any order
	var e *Exif
	var xmp, iptc Written
	const xmpHead = "http://ns.adobe.com/xap/1.0/\x00"
	for {
		m, err := br.n(2)
		if err != nil || m[0] != 0xFF || m[1] == 0xDA || m[1] == 0xD9 { // image data: no more
			break
		}
		lb, err := br.n(2)
		if err != nil {
			break
		}
		n := int(binary.BigEndian.Uint16(lb)) - 2
		if n < 0 {
			break
		}
		seg, err := br.n(n)
		if err != nil {
			break
		}
		switch {
		case m[1] == 0xE1 && e == nil && len(seg) > 6 && string(seg[:6]) == "Exif\x00\x00":
			if x, err := parseTIFF(seg[6:]); err == nil {
				e = x
			}
		case m[1] == 0xE1 && len(seg) > len(xmpHead) && string(seg[:len(xmpHead)]) == xmpHead:
			xmp = xmpPlace(string(seg[len(xmpHead):]))
		case m[1] == 0xED:
			iptc = iptcPlace(seg)
		}
	}
	return finish(e, xmp, iptc)
}

// finish puts the place written in XMP and IPTC into what EXIF said.
func finish(e *Exif, xmp, iptc Written) (*Exif, error) {
	w := &Written{}
	w.fill(xmp)
	w.fill(iptc)
	var src []string
	if !xmp.Empty() {
		src = append(src, "XMP")
	}
	if !iptc.Empty() {
		src = append(src, "IPTC")
	}
	w.Source = strings.Join(src, ", ")
	if e == nil {
		if w.Empty() {
			return nil, ErrNoExif
		}
		e = &Exif{}
	}
	if !w.Empty() {
		e.Place = w
	}
	return e, nil
}

type byteReader struct{ r io.Reader }

func (b *byteReader) n(k int) ([]byte, error) {
	buf := make([]byte, k)
	_, err := io.ReadFull(b.r, buf)
	return buf, err
}

type tiff struct {
	b  []byte
	bo binary.ByteOrder
}

func (t *tiff) u16(o int) int {
	if o+2 > len(t.b) || o < 0 {
		return 0
	}
	return int(t.bo.Uint16(t.b[o:]))
}

func (t *tiff) u32(o int) int {
	if o+4 > len(t.b) || o < 0 {
		return 0
	}
	return int(t.bo.Uint32(t.b[o:]))
}

type tag struct {
	id, typ, count int
	val            int // offset of the value (inline or pointed to)
}

var typeSize = map[int]int{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1, 9: 4, 10: 8}

// ifd reads the entries of the directory at o.
func (t *tiff) ifd(o int) map[int]tag {
	tags := map[int]tag{}
	n := t.u16(o)
	if n > 1000 {
		return tags
	}
	for i := 0; i < n; i++ {
		e := o + 2 + 12*i
		tg := tag{id: t.u16(e), typ: t.u16(e + 2), count: t.u32(e + 4), val: e + 8}
		if typeSize[tg.typ]*tg.count > 4 {
			tg.val = t.u32(e + 8)
		}
		tags[tg.id] = tg
	}
	return tags
}

// zoneOffset checks an EXIF time zone ("+03:00", "-05:30"); "" when it
// is not one.
func zoneOffset(s string) string {
	s = strings.TrimSpace(s)
	if len(s) != 6 || (s[0] != '+' && s[0] != '-') || s[3] != ':' {
		return ""
	}
	h, err1 := strconv.Atoi(s[1:3])
	m, err2 := strconv.Atoi(s[4:6])
	if err1 != nil || err2 != nil || h > 14 || m >= 60 {
		return ""
	}
	return s
}

func (t *tiff) str(tg tag) string {
	if tg.typ != 2 || tg.val+tg.count > len(t.b) || tg.val < 0 {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(string(t.b[tg.val:tg.val+tg.count]), "\x00"))
}

func (t *tiff) int(tg tag) int {
	switch tg.typ {
	case 1, 7: // byte, undefined
		if tg.val >= 0 && tg.val < len(t.b) {
			return int(t.b[tg.val])
		}
		return 0
	case 3:
		return t.u16(tg.val)
	case 4, 9:
		return t.u32(tg.val)
	}
	return 0
}

func (t *tiff) rat(tg tag, i int) (num, den int) {
	if tg.typ != 5 && tg.typ != 10 {
		return 0, 0
	}
	o := tg.val + 8*i
	return t.u32(o), t.u32(o + 4)
}

func (t *tiff) ratf(tg tag, i int) float64 {
	n, d := t.rat(tg, i)
	if d == 0 {
		return 0
	}
	return float64(n) / float64(d)
}

func parseTIFF(b []byte) (*Exif, error) {
	if len(b) < 8 {
		return nil, ErrNoExif
	}
	t := &tiff{b: b}
	switch string(b[:2]) {
	case "II":
		t.bo = binary.LittleEndian
	case "MM":
		t.bo = binary.BigEndian
	default:
		return nil, ErrNoExif
	}
	ifd0 := t.ifd(t.u32(4))
	e := &Exif{}
	if tg, ok := ifd0[0x010F]; ok {
		e.Make = t.str(tg)
	}
	if tg, ok := ifd0[0x0110]; ok {
		e.Model = t.str(tg)
	}
	if tg, ok := ifd0[0x0131]; ok {
		e.Software = t.str(tg)
	}
	if tg, ok := ifd0[0x0112]; ok {
		e.Orientation = t.int(tg)
	}
	if tg, ok := ifd0[0x013B]; ok {
		e.Artist = t.str(tg)
	}
	if tg, ok := ifd0[0x8298]; ok {
		e.Copyright = t.str(tg)
	}
	date, changed := "", ""
	if tg, ok := ifd0[0x0132]; ok {
		changed = t.str(tg)
	}
	if tg, ok := ifd0[0x8769]; ok { // Exif sub-IFD
		sub := t.ifd(t.int(tg))
		for _, id := range []int{0x9003, 0x9004} { // original, digitized
			if tg, ok := sub[id]; ok && date == "" {
				date = strings.TrimSpace(t.str(tg))
				if date != "" {
					// its zone: OffsetTimeOriginal, OffsetTimeDigitized
					if z, ok := sub[id+0xE]; ok {
						e.Offset = zoneOffset(t.str(z))
					}
				}
			}
		}
		if tg, ok := sub[0x829A]; ok {
			n, d := t.rat(tg, 0)
			switch {
			case d == 0:
			case n < d && n > 0:
				e.Exposure = fmt.Sprintf("1/%d s", int(math.Round(float64(d)/float64(n))))
			default:
				e.Exposure = fmt.Sprintf("%g s", float64(n)/float64(d))
			}
		}
		if tg, ok := sub[0x829D]; ok {
			e.FNumber = t.ratf(tg, 0)
		}
		if tg, ok := sub[0x8827]; ok {
			e.ISO = t.int(tg)
		}
		if tg, ok := sub[0x920A]; ok {
			e.FocalLength = t.ratf(tg, 0)
		}
		if tg, ok := sub[0xA002]; ok {
			e.Width = t.int(tg)
		}
		if tg, ok := sub[0xA003]; ok {
			e.Height = t.int(tg)
		}
		if tg, ok := sub[0xA434]; ok {
			e.Lens = t.str(tg)
		}
		if tg, ok := sub[0xA430]; ok {
			e.Owner = t.str(tg)
		}
		if tg, ok := sub[0xA431]; ok {
			e.Serial = t.str(tg)
		}
		if tg, ok := sub[0xA435]; ok {
			e.LensSerial = t.str(tg)
		}
	}
	// a camera without a set clock writes 0000:00:00 or its epoch: no date
	exifTime := func(s string) time.Time {
		if tm, err := time.ParseInLocation("2006:01:02 15:04:05", s, time.Local); err == nil && tm.Year() >= 1980 {
			return tm
		}
		return time.Time{}
	}
	e.Taken, e.Changed = exifTime(date), exifTime(changed)
	if tg, ok := ifd0[0x8825]; ok { // GPS
		g := t.ifd(t.int(tg))
		// a phone with its location off may write the GPS fields with
		// zeros and empty references (a Samsung SM-G975F did): no fix, not
		// a position at 0°, 0°
		coord := func(ref, val int, pos, neg string) (float64, bool) {
			r, ok1 := g[ref]
			v, ok2 := g[val]
			if !ok1 || !ok2 || v.count < 3 {
				return 0, false
			}
			s := strings.ToUpper(strings.TrimSpace(t.str(r)))
			if s != pos && s != neg {
				return 0, false
			}
			x := t.ratf(v, 0) + t.ratf(v, 1)/60 + t.ratf(v, 2)/3600
			if s == neg {
				x = -x
			}
			return x, true
		}
		lat, ok1 := coord(1, 2, "N", "S")
		lon, ok2 := coord(3, 4, "E", "W")
		if ok1 && ok2 {
			e.Lat, e.Lon, e.HasGPS = lat, lon, true
		}
		if v, ok := g[0x06]; ok {
			if n, d := t.rat(v, 0); d != 0 {
				e.Altitude, e.HasAltitude = float64(n)/float64(d), true
				if r, ok := g[0x05]; ok && (t.int(r) == 1 || t.int(r) == 3) {
					e.Altitude = -e.Altitude
				}
			}
		}
		if v, ok := g[0x11]; ok {
			if n, d := t.rat(v, 0); d != 0 && float64(n)/float64(d) <= 360 {
				e.Facing, e.HasFacing = math.Mod(float64(n)/float64(d), 360), true
				if r, ok := g[0x10]; ok {
					e.FacingRef = t.str(r)
				}
			}
		}
		if v, ok := g[0x1F]; ok {
			e.GPSError = t.ratf(v, 0)
		}
		if v, ok := g[0x0D]; ok {
			if n, d := t.rat(v, 0); d != 0 {
				e.Speed = float64(n) / float64(d)
				e.SpeedUnit = map[string]string{"K": "km/h", "M": "mph", "N": "kn", "": "km/h"}[t.str(g[0x0C])]
			}
		}
		if ds, ok := g[0x1D]; ok {
			if ts, ok := g[0x07]; ok && ts.count >= 3 {
				if d, err := time.Parse("2006:01:02", t.str(ds)); err == nil && d.Year() >= 1980 {
					secs := t.ratf(ts, 0)*3600 + t.ratf(ts, 1)*60 + t.ratf(ts, 2)
					if secs >= 0 && secs < 86400 {
						e.GPSTime = d.Add(time.Duration(secs * float64(time.Second))).Truncate(time.Second)
					}
				}
			}
		}
	}
	return e, nil
}

// Lines describes the EXIF data for a person, one fact a line.
func (e *Exif) Lines() []string {
	var ls []string
	add := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			ls = append(ls, k+": "+v)
		}
	}
	cam := strings.TrimSpace(e.Model)
	if e.Make != "" && !strings.HasPrefix(strings.ToLower(cam), strings.ToLower(e.Make)) {
		cam = strings.TrimSpace(e.Make + " " + cam)
	}
	add("Camera", cam)
	add("Lens", e.Lens)
	if !e.Taken.IsZero() {
		add("Taken", e.Taken.Format("2006-01-02 15:04:05"))
	}
	add("Time zone", e.Offset)
	if !e.Changed.IsZero() && !e.Changed.Equal(e.Taken) {
		add("Saved by a program", e.Changed.Format("2006-01-02 15:04:05"))
	}
	var shot []string
	if e.Exposure != "" {
		shot = append(shot, e.Exposure)
	}
	if e.FNumber > 0 {
		shot = append(shot, fmt.Sprintf("f/%g", math.Round(e.FNumber*10)/10))
	}
	if e.ISO > 0 {
		shot = append(shot, fmt.Sprintf("ISO %d", e.ISO))
	}
	if e.FocalLength > 0 {
		shot = append(shot, fmt.Sprintf("%g mm", math.Round(e.FocalLength*10)/10))
	}
	add("Exposure", strings.Join(shot, ", "))
	if e.Width > 0 && e.Height > 0 {
		add("Size", fmt.Sprintf("%d × %d", e.Width, e.Height))
	}
	if e.Orientation > 1 {
		add("Orientation", fmt.Sprint(e.Orientation))
	}
	if e.HasGPS {
		add("GPS", fmt.Sprintf("%.6f, %.6f", e.Lat, e.Lon))
	}
	if !e.Place.Empty() {
		add("Place written ("+e.Place.Source+")", e.Place.String())
	}
	if e.GPSError > 0 {
		add("GPS accuracy", fmt.Sprintf("±%g m", math.Round(e.GPSError*10)/10))
	}
	if e.HasAltitude {
		add("Altitude", fmt.Sprintf("%.0f m", e.Altitude))
	}
	if e.HasFacing {
		k := "Camera facing"
		switch e.FacingRef {
		case "T":
			k = "Camera facing (from true north)"
		case "M":
			k = "Camera facing (from magnetic north)"
		}
		add(k, fmt.Sprintf("%.0f°", e.Facing))
	}
	if e.Speed > 0 {
		add("Speed", fmt.Sprintf("%g %s", math.Round(e.Speed*10)/10, e.SpeedUnit))
	}
	if !e.GPSTime.IsZero() {
		add("GPS time (UTC)", e.GPSTime.Format("2006-01-02 15:04:05"))
	}
	add("Software", e.Software)
	return ls
}
