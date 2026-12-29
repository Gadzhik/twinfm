package subtitles

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
)

const srt = "\xef\xbb\xbf1\r\n00:00:01,500 --> 00:00:03,000\r\nHello\r\nthere\r\n\r\n2\r\n00:01:02,250 --> 00:01:04,000\r\n<i>Bye</i>\r\n\r\n"

func TestSubtitles(t *testing.T) {
	text, enc := Text([]byte(srt))
	cues, err := Parse(text)
	if err != nil || enc != "UTF-8" || len(cues) != 2 || cues[0].Start != 1500*time.Millisecond || cues[0].Text != "Hello\nthere" || cues[1].End != 64*time.Second {
		t.Fatalf("%+v %v %s", cues, err, enc)
	}
	vtt := string(VTT(cues))
	if !strings.HasPrefix(vtt, "WEBVTT\n\n00:00:01.500 --> 00:00:03.000\nHello\nthere\n\n") {
		t.Fatal(vtt)
	}
	back, err := Parse("WEBVTT\nKind: captions\n\nNOTE a note\n\n" + strings.TrimPrefix(vtt, "WEBVTT\n\n") + "01:05.000 --> 01:06.000 align:start position:10%\nShort time\n")
	if err != nil || len(back) != 3 || back[2].Start != 65*time.Second || back[2].End != 66*time.Second {
		t.Fatalf("vtt back: %+v %v", back, err)
	}
	if got := string(SRT(cues)); got != "1\n00:00:01,500 --> 00:00:03,000\nHello\nthere\n\n2\n00:01:02,250 --> 00:01:04,000\n<i>Bye</i>\n\n" {
		t.Fatal(got)
	}
	moved, dropped := Shift(cues, -2*time.Second)
	if dropped != 0 || moved[0].Start != 0 || moved[0].End != time.Second || moved[1].Start != 60250*time.Millisecond {
		t.Fatalf("shift: %+v", moved)
	}
	if moved, dropped := Shift(cues, -4*time.Second); dropped != 1 || len(moved) != 1 {
		t.Fatal("dropped:", dropped)
	}
	cp, _ := charmap.Windows1251.NewEncoder().String("1\n00:00:01,000 --> 00:00:02,000\nПривет, мир\n")
	text, enc = Text([]byte(cp))
	if c, _ := Parse(text); enc != "Windows-1251" || c[0].Text != "Привет, мир" {
		t.Fatal("cp1251:", enc, text)
	}
	if _, err := Parse("just text\n"); err == nil {
		t.Fatal("not subtitles")
	}
	for in, want := range map[string]time.Duration{"+2": 2 * time.Second, "-1.5": -1500 * time.Millisecond, "+0:01.250": 1250 * time.Millisecond, "-1:02:03": -(time.Hour + 2*time.Minute + 3*time.Second), "0,5": 500 * time.Millisecond} {
		if d, err := ParseShift(in); err != nil || d != want {
			t.Errorf("%q: %v %v", in, d, err)
		}
	}
	if _, err := ParseShift("abc"); err == nil {
		t.Error("abc")
	}
}
