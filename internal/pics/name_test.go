package pics

import (
	"testing"
	"time"
)

// The names are the ways checked on Wikimedia Commons (see NameTime);
// the first ones are real file names from there.
func TestTimeInName(t *testing.T) {
	for _, c := range []struct {
		name, want, note string
	}{
		{"PXL_20220104_182650882.jpg", "2022-01-04 18:26:50 UTC", NotePixel},
		{"IMG_20170609_161849_314.jpg", "2017-06-09 16:18:49", NoteCamera},
		{"Ba-Naja_Ribat_IMG_20200304_170158.jpg", "2020-03-04 17:01:58", NoteCamera},
		{"20200414_102412.jpg", "2020-04-14 10:24:12", NoteCamera},
		{"WIN_20140517_131929.JPG", "2014-05-17 13:19:29", NoteCamera}, // on Commons: 7 of 7 such names were EXIF's local time
		{"WIN_20140517_13_19_29_Pro.jpg", "2014-05-17 13:19:29", NoteCamera},
		{"IMG-20190102-WA0006.jpg", "2019-01-02", NoteWhatsApp},
		{"Signal-2019-04-04-175118.jpg", "2019-04-04 17:51:18", NoteSignal},
		{"Screenshot_20180618-003958.png", "2018-06-18 00:39:58", NoteScreenshot},
		{"VID_20251202_065023.mp4", "2025-12-02 06:50:23", NoteCamera},
		{"IMG_1234.HEIC", "", ""},
		{"IMG_20251302_065023.jpg", "", ""}, // month 13
		{"IMG_20250231_065023.jpg", "", ""}, // 31 February
		{"report_20250101_120000_final.pdf", "2025-01-01 12:00:00", NoteCamera},
		{"x120250101_120000.jpg", "", ""}, // digits glued on: not a date
	} {
		n, ok := TimeInName(c.name)
		got := ""
		if ok {
			got = n.String()
		}
		if got != c.want || (ok && n.Note != c.note) {
			t.Errorf("%s: %q %q, want %q", c.name, got, n.Note, c.want)
		}
	}
}

func TestNameDiffers(t *testing.T) {
	cam, _ := TimeInName("IMG_20251202_065023.jpg")
	at := func(s string) time.Time { x, _ := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); return x }
	for _, c := range []struct {
		taken  string
		offset string
		n      NameTime
		want   bool
	}{
		{"", "", cam, true},
		{"2025-12-02 06:50:21", "", cam, false},
		{"2025-12-02 06:58:00", "", cam, false},
		{"2025-12-02 07:10:00", "", cam, true},
	} {
		var e *Exif
		if c.taken != "" {
			e = &Exif{Taken: at(c.taken), Offset: c.offset}
		}
		if got := c.n.Differs(e); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	px, _ := TimeInName("PXL_20220104_182650882.jpg") // a real one: 12:26:50 at -06:00
	if px.Differs(&Exif{Taken: at("2022-01-04 12:26:50"), Offset: "-06:00"}) || !px.Differs(&Exif{Taken: at("2022-01-04 18:26:50"), Offset: "-06:00"}) {
		t.Error("a Pixel name is UTC")
	}
	if px.Differs(&Exif{Taken: at("2022-01-04 12:26:50")}) {
		t.Error("without a zone a UTC name cannot be compared")
	}
	wa, _ := TimeInName("IMG-20190102-WA0006.jpg")
	if wa.Differs(&Exif{Taken: at("2019-01-02 23:00:00")}) || !wa.Differs(&Exif{Taken: at("2019-01-01 23:00:00")}) {
		t.Error("WhatsApp: the day")
	}
}
