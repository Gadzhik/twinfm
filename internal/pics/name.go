package pics

import (
	"regexp"
	"strconv"
	"time"
)

// NameTime is a date and time read from a picture's file name, for a
// picture whose EXIF has none. What it means depends on who named the
// file; checked on Wikimedia Commons (2026-12-15) against the EXIF of
// the same files: of 483 "IMG_20170609_161849" names with an EXIF date,
// 396 were its local time to 2 s and 47 more within 10 minutes; of 447
// Samsung "20200304_170158" names, 429 to 2 s; of 391 Pixel
// "PXL_20220104_182650882" names, 386 were UTC (the time zone read from
// four originals: name = local time - offset); 7 of 7 "WIN_" names from
// Windows' Camera were local. WhatsApp's and Signal's files mostly have
// no EXIF (313 of 357, 50 of 50): their names say when the app saved
// the file.
type NameTime struct {
	At    time.Time // as named; in UTC when UTC
	Timed bool      // a time, not only a day
	UTC   bool
	// Note says what the time is, in English (translated by the caller)
	Note string
}

// The notes NameTime gives.
const (
	NoteCamera     = "local time, as phone cameras name photos; not proof: a copy may be named when a program saved it"
	NotePixel      = "UTC: a Pixel camera names photos by UTC"
	NoteWhatsApp   = "the day WhatsApp saved the file, not when the photo was taken"
	NoteSignal     = "when Signal saved the file, not when the photo was taken"
	NoteScreenshot = "when the screenshot was taken, local time"
)

var nameTimes = []struct {
	re    *regexp.Regexp
	utc   bool
	timed bool
	note  string
}{
	{regexp.MustCompile(`^PXL_(\d{4})(\d\d)(\d\d)_(\d\d)(\d\d)(\d\d)\d{3}`), true, true, NotePixel},
	{regexp.MustCompile(`(?i)^IMG-(\d{4})(\d\d)(\d\d)-WA\d+`), false, false, NoteWhatsApp},
	{regexp.MustCompile(`(?i)^signal-(\d{4})-(\d\d)-(\d\d)-(\d\d)(\d\d)(\d\d)`), false, true, NoteSignal},
	{regexp.MustCompile(`(?i)^Screenshot[_ -](\d{4})(\d\d)(\d\d)[-_](\d\d)(\d\d)(\d\d)`), false, true, NoteScreenshot},
	{regexp.MustCompile(`^WIN_(\d{4})(\d\d)(\d\d)_(\d\d)_(\d\d)_(\d\d)`), false, true, NoteCamera},
	// IMG_20251202_065023.jpg, VID_…, PANO_…, 20200304_170158.jpg,
	// IMG_20261213_161455_652.jpg
	{regexp.MustCompile(`(?i)(?:^|[^0-9a-z])(?:IMG|VID|PANO|MVIMG|BURST\d*)?_?(\d{4})(\d\d)(\d\d)_(\d\d)(\d\d)(\d\d)(?:_\d{1,3})?(?:[^0-9]|$)`), false, true, NoteCamera},
}

// TimeInName reads a date and time from a picture's file name: the ways
// phones, Windows' Camera, WhatsApp and Signal name files.
func TimeInName(name string) (NameTime, bool) {
	for _, n := range nameTimes {
		m := n.re.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		v := make([]int, 6)
		for i := 1; i < len(m) && i <= 6; i++ {
			v[i-1], _ = strconv.Atoi(m[i])
		}
		if v[0] < 1990 || v[0] > 2100 || v[1] < 1 || v[1] > 12 || v[2] < 1 || v[2] > 31 || v[3] > 23 || v[4] > 59 || v[5] > 59 {
			return NameTime{}, false
		}
		t := time.Date(v[0], time.Month(v[1]), v[2], v[3], v[4], v[5], 0, time.UTC)
		if t.Day() != v[2] {
			return NameTime{}, false
		}
		return NameTime{At: t, Timed: n.timed, UTC: n.utc, Note: n.note}, true
	}
	return NameTime{}, false
}

// String is the time as named: "2025-12-02 06:50:23", "2022-01-04
// 18:26:50 UTC", "2019-01-02".
func (n NameTime) String() string {
	if !n.Timed {
		return n.At.Format("2006-01-02")
	}
	s := n.At.Format("2006-01-02 15:04:05")
	if n.UTC {
		s += " UTC"
	}
	return s
}

// Differs tells whether the name's time is not EXIF's (by more than ten
// minutes; a camera may name the file a little after the shot): worth
// showing beside it. A UTC name is compared through the camera's zone,
// not at all without one.
func (n NameTime) Differs(e *Exif) bool {
	if e == nil || e.Taken.IsZero() {
		return true
	}
	taken := time.Date(e.Taken.Year(), e.Taken.Month(), e.Taken.Day(), e.Taken.Hour(), e.Taken.Minute(), e.Taken.Second(), 0, time.UTC)
	if !n.Timed {
		return n.At.Format("2006-01-02") != taken.Format("2006-01-02")
	}
	if n.UTC {
		off, ok := offsetDuration(e.Offset)
		if !ok {
			return false
		}
		taken = taken.Add(-off)
	}
	d := n.At.Sub(taken)
	return d > 10*time.Minute || d < -10*time.Minute
}
