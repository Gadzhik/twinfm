package osint

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseISO6709(t *testing.T) {
	for _, c := range []struct {
		in       string
		lat, lon float64
		ok       bool
	}{
		{"+48.8584+002.2945+035.000/", 48.8584, 2.2945, true},
		{"-33.8568+151.2153/", -33.8568, 151.2153, true},
		{"+00.0000+000.0000/", 0, 0, false},
		{"+91.0+010.0/", 0, 0, false},
		{"Paris", 0, 0, false},
	} {
		lat, lon, ok := ParseISO6709(c.in)
		if ok != c.ok || ok && (lat != c.lat || lon != c.lon) {
			t.Errorf("%q: %v %v %v", c.in, lat, lon, ok)
		}
	}
}

// TestVideoFromProbe: a phone's video as ffprobe shows it, made up.
func TestVideoFromProbe(t *testing.T) {
	probe := `{"streams":[
	 {"codec_type":"video","codec_name":"hevc","width":1920,"height":1080,"avg_frame_rate":"30/1",
	  "tags":{"creation_time":"2026-05-01T09:30:00.000000Z","handler_name":"Core Media Video"},
	  "side_data_list":[{"side_data_type":"Display Matrix","rotation":-90}]},
	 {"codec_type":"audio","codec_name":"aac"}],
	 "format":{"format_long_name":"QuickTime / MOV","duration":"12.5",
	  "tags":{"com.apple.quicktime.make":"Apple","com.apple.quicktime.model":"iPhone 15",
	   "com.apple.quicktime.software":"18.4","com.apple.quicktime.creationdate":"2026-05-01T11:30:00+0200",
	   "com.apple.quicktime.location.ISO6709":"+48.8584+002.2945+035.000/"}}}`
	v, err := videoFromProbe([]byte(probe))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(v.Lines, "\n")
	for _, want := range []string{
		"duration: 13s, QuickTime / MOV",
		"picture: 1920×1080 hevc, 30 fps",
		"rotated: -90°",
		"sound: aac",
		"created: 2026-05-01T11:30:00+0200",
		"camera: Apple iPhone 15",
		"software: 18.4",
		"written by: Core Media Video",
		"position: 48.85840, 2.29450",
		"Place (nearest town",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if !v.HasGPS || v.Duration != 12500*time.Millisecond {
		t.Errorf("%+v", v)
	}
	// ffprobe joins a time the file keeps twice with ";"
	for in, want := range map[string]string{
		"2025-07-14T16:05:00.000000Z;2025-07-14T16:05:00Z": "2025-07-14T16:05:00.000000Z",
		"2025-07-14T16:05:00Z;2025-07-14T18:05:00+0200":    "2025-07-14T16:05:00Z",
		"2025-07-14T16:05:00Z;2025-07-15T09:00:00Z":        "2025-07-14T16:05:00Z; 2025-07-15T09:00:00Z",
		"2025-07-14T16:05:00Z":                             "2025-07-14T16:05:00Z",
		"not a time;not a time":                            "not a time",
	} {
		if got := sameMoments(in); got != want {
			t.Errorf("sameMoments(%q) = %q, want %q", in, got, want)
		}
	}
	bare, _ := videoFromProbe([]byte(`{"streams":[],"format":{"duration":"3"}}`))
	if !strings.Contains(strings.Join(bare.Lines, "\n"), "no position in the file") {
		t.Errorf("bare: %q", bare.Lines)
	}
}

// TestVideoFFmpeg: a test pattern made by ffmpeg, with a made-up place,
// read back, and its key frames saved (skipped without ffmpeg).
func TestVideoFFmpeg(t *testing.T) {
	if !HaveFFmpeg() {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "clip.mp4")
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=duration=4:size=320x240:rate=10",
		"-metadata", "location=+48.8584+002.2945/", "-movflags", "use_metadata_tags", "-pix_fmt", "yuv420p", src).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg cannot make the clip: %v %s", err, out)
	}
	ctx := context.Background()
	v, err := VideoInfo(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if !v.HasGPS || v.Duration < 3*time.Second {
		t.Errorf("%+v", v)
	}
	names, err := KeyFrames(ctx, src, v.Duration, 4, filepath.Join(dir, "frames"))
	if err != nil || len(names) != 4 || names[0] != "frame-01-0m00s.jpg" {
		t.Fatalf("%v %q", err, names)
	}
	for _, n := range names {
		if st, err := os.Stat(filepath.Join(dir, "frames", n)); err != nil || st.Size() < 500 {
			t.Errorf("%s: %v", n, err)
		}
	}
}
