package media

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPDF(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.pdf")
	if err := WriteTestPDF(p, []string{"Hello page one", "Second page"}); err != nil {
		t.Fatal(err)
	}
	d, err := OpenPDF(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Pages() != 2 {
		t.Fatalf("pages %d", d.Pages())
	}
	if w, h := d.PageSize(0); w != 300 || h != 400 {
		t.Fatalf("size %v %v", w, h)
	}
	im, err := d.Render(1, 600)
	if err != nil || im.Bounds().Dx() < 590 || im.Bounds().Dx() > 610 {
		t.Fatalf("render %v %v", im.Bounds(), err)
	}
	if txt, _ := d.Text(0); !strings.Contains(txt, "Hello page one") {
		t.Fatalf("text %q", txt)
	}
	d.Close()
	if _, err := d.Render(0, 100); err == nil {
		t.Fatal("render after close")
	}
}

func TestKind(t *testing.T) {
	for n, k := range map[string]string{"a.PDF": "pdf", "b.mkv": "video", "c.flac": "audio", "d.txt": "", "mp3": ""} {
		if Kind(n) != k {
			t.Errorf("%s: %q", n, Kind(n))
		}
	}
	if FormatDuration(3723*time.Second) != "1:02:03" || FormatDuration(65*time.Second) != "1:05" {
		t.Fatal("duration")
	}
}

func TestProbeAndFrames(t *testing.T) {
	if !HaveFFmpeg() {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	vid := filepath.Join(dir, "v.mp4")
	aud := filepath.Join(dir, "a.mp3")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=10:duration=3",
		"-f", "lavfi", "-i", "sine=duration=3", "-shortest", "-pix_fmt", "yuv420p", vid).CombinedOutput(); err != nil {
		t.Skip("ffmpeg cannot encode: ", string(out))
	}
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=2",
		"-metadata", "title=Beep", "-metadata", "artist=Tester", aud).CombinedOutput(); err != nil {
		t.Skip("ffmpeg cannot encode mp3: ", string(out))
	}
	ctx := context.Background()
	in, err := Probe(ctx, vid)
	if err != nil || in.Width != 320 || in.Height != 240 || in.Duration < 2*time.Second || in.Video == "" || in.Audio == "" {
		t.Fatalf("%+v %v", in, err)
	}
	im, err := Frame(ctx, vid, time.Second, 160)
	if err != nil || im.Bounds().Dx() != 160 {
		t.Fatalf("frame %v", err)
	}
	in, err = Probe(ctx, aud)
	if err != nil || in.Title != "Beep" || in.Artist != "Tester" || in.Width != 0 {
		t.Fatalf("%+v %v", in, err)
	}
}
