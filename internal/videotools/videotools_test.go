package videotools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseStamp(t *testing.T) {
	for in, want := range map[string]time.Duration{"90": 90 * time.Second, "1:30": 90 * time.Second, "01:02:03": time.Hour + 2*time.Minute + 3*time.Second, "0:01.5": 1500 * time.Millisecond} {
		if got, err := ParseTime(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "1:75", "x", "1:2:3:4", "-5"} {
		if _, err := ParseTime(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if Stamp(90*time.Second) != "1-30" || Stamp(time.Hour+5*time.Second) != "1-00-05" {
		t.Error(Stamp(90*time.Second), Stamp(time.Hour+5*time.Second))
	}
}

// makeVideo writes a 4 s test video with sound (ffmpeg's own patterns).
func makeVideo(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	c := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25:duration=4",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4", "-c:v", "libx264", "-g", "25", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", p)
	if out, err := c.CombinedOutput(); err != nil {
		t.Skip("ffmpeg cannot make the test video:", string(out))
	}
	return p
}

func TestTools(t *testing.T) {
	if !Have() {
		t.Skip("no ffmpeg")
	}
	ctx := context.Background()
	dir := t.TempDir()
	a := makeVideo(t, dir, "a.mp4")
	b := makeVideo(t, dir, "b.mp4")
	v, err := Probe(ctx, a)
	if err != nil || v.Width != 320 || v.AudioCodec != "aac" || v.Duration < 3*time.Second {
		t.Fatal(v, err)
	}
	var last float64
	cut, err := Cut(ctx, a, time.Second, 3*time.Second, func(f float64) { last = f })
	if err != nil || filepath.Base(cut) != "a (0-01–0-03).mp4" {
		t.Fatal(cut, err)
	}
	if cv, _ := Probe(ctx, cut); cv.Duration < 1500*time.Millisecond || cv.Duration > 2600*time.Millisecond {
		t.Errorf("cut is %v long", cv.Duration)
	}
	if last == 0 {
		t.Error("no progress")
	}
	if again, _ := Cut(ctx, a, time.Second, 3*time.Second, nil); filepath.Base(again) != "a (0-01–0-03) (2).mp4" {
		t.Error("not a free name:", again)
	}
	snd, err := Sound(ctx, a, v, nil)
	if err != nil || filepath.Ext(snd) != ".m4a" {
		t.Fatal(snd, err)
	}
	gif, err := GIF(ctx, a, 0, time.Second, 160, nil)
	if err != nil || !strings.HasSuffix(gif, ".gif") {
		t.Fatal(gif, err)
	}
	if b, _ := os.ReadFile(gif); !strings.HasPrefix(string(b), "GIF8") {
		t.Error("not a GIF")
	}
	sm, err := Smaller(ctx, a, v, 120, nil)
	if sv, _ := Probe(ctx, sm); err != nil || sv.Height != 120 || sv.VideoCodec != "h264" {
		t.Fatal(sm, sv, err)
	}
	vb, _ := Probe(ctx, b)
	j, err := Join(ctx, []string{a, b}, []Video{v, vb}, nil)
	if jv, _ := Probe(ctx, j); err != nil || jv.Duration < 7*time.Second {
		t.Fatal(j, jv, err)
	}
	if _, err := Join(ctx, []string{a, sm}, []Video{v, {VideoCodec: "h264", Width: 160, Height: 120, AudioCodec: "aac"}}, nil); err == nil {
		t.Error("joined unlike videos")
	}
	sh, err := Sheet(ctx, a, v, 2, 2, nil)
	if err != nil || !strings.HasSuffix(sh, "(frames).jpg") {
		t.Fatal(sh, err)
	}
	// stopped: nothing left
	c, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Smaller(c, a, v, 120, nil); err == nil {
		t.Error("stopped")
	}
	if _, err := os.Stat(filepath.Join(dir, "a (smaller) (2).mp4")); err == nil {
		t.Error("a stopped job left its file")
	}
}
