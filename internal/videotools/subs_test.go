package videotools

import (
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func TestSubs(t *testing.T) {
	if !Have() {
		t.Skip("no ffmpeg")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "it's a: folder") // a name filters would need to escape
	os.MkdirAll(dir, 0o755)
	a := makeVideo(t, dir, "a.mp4")
	srt := filepath.Join(dir, "a.ru.srt")
	cp, _ := charmap.Windows1251.NewEncoder().String("1\r\n00:00:00,500 --> 00:00:03,500\r\nПривет\r\n\r\n")
	os.WriteFile(srt, []byte(cp), 0o644)
	if got := SubFiles(a); len(got) != 1 || got[0] != srt {
		t.Fatal("sub files:", got)
	}
	v, _ := Probe(ctx, a)
	mkv, err := AddSub(ctx, a, []string{srt}, v, nil)
	if err != nil || filepath.Base(mkv) != "a (subtitles).mkv" {
		t.Fatal(mkv, err)
	}
	mv, err := Probe(ctx, mkv)
	if err != nil || len(mv.Subs) != 1 || mv.Subs[0].Codec != "subrip" || mv.Subs[0].Lang == "" || !mv.Subs[0].Text() {
		t.Fatalf("added: %+v %v", mv.Subs, err)
	}
	out, err := TakeSub(ctx, mkv, mv.Subs[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if !strings.Contains(string(b), "Привет") || !strings.Contains(string(b), "00:00:00,500 --> 00:00:03,500") {
		t.Fatalf("%s: %q", out, b)
	}
	t.Log("taken out as", filepath.Base(out), "language", mv.Subs[0].Lang)
	burnt, err := Burn(ctx, a, srt, Sub{}, v, nil)
	if err != nil || filepath.Base(burnt) != "a (subtitles).mp4" {
		t.Fatal(burnt, err)
	}
	burnt2, err := Burn(ctx, mkv, "", mv.Subs[0], mv, nil)
	if err != nil {
		t.Fatal("from the track:", err)
	}
	// the burnt picture differs from the plain one at 2 s (where the words are)
	frame := func(p string) image.Image {
		f := filepath.Join(t.TempDir(), "f.png")
		if o, err := exec.Command("ffmpeg", "-v", "error", "-ss", "2", "-i", p, "-frames:v", "1", f).CombinedOutput(); err != nil {
			t.Fatal(string(o))
		}
		r, _ := os.Open(f)
		defer r.Close()
		img, _ := png.Decode(r)
		return img
	}
	plain, withSubs, fromTrack := frame(a), frame(burnt), frame(burnt2)
	if diff(plain, withSubs) < 300 || diff(plain, fromTrack) < 300 {
		t.Fatalf("no subtitles drawn: %d %d pixels differ", diff(plain, withSubs), diff(plain, fromTrack))
	}
	if os.Getenv("KEEP_FRAME") != "" {
		f, _ := os.Create(os.Getenv("KEEP_FRAME"))
		png.Encode(f, withSubs)
		f.Close()
	}
}

func diff(a, b image.Image) int {
	n := 0
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			d := func(p, q uint32) bool { return p > q+0x3000 || q > p+0x3000 }
			if d(r1, r2) || d(g1, g2) || d(b1, b2) {
				n++
			}
		}
	}
	return n
}

// "film.ru.srt" makes a track of language "rus": Matroska's track
// language is a three-letter code, and ffmpeg writes "ru" as it is.
func TestTrackLang(t *testing.T) {
	for in, want := range map[string]string{"ru": "rus", "en": "eng", "de": "deu", "rus": "rus", "": "", "zz": ""} {
		if got := trackLang(in); got != want {
			t.Errorf("trackLang(%q) = %q, want %q", in, got, want)
		}
	}
}
