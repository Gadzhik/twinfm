package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/videotools"
)

// Alt+V on a video: the dialog lists the tools; a cut piece is written
// next to it under the cursor, the video itself is not changed.
func TestVideoTools(t *testing.T) {
	if !videotools.Have() {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	v := filepath.Join(dir, "clip.mp4")
	c := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=160x120:rate=25:duration=3",
		"-c:v", "libx264", "-g", "25", "-pix_fmt", "yuv420p", v)
	if out, err := c.CombinedOutput(); err != nil {
		t.Skip("ffmpeg cannot make the test video:", string(out))
	}
	before, _ := os.ReadFile(v)
	a := duApp(t, dir)
	p := a.panels[0]
	cursorOn(t, p, "clip.mp4")
	uiDoWait(func() { a.runAction("video_tools") })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "Video tools") })
	tapButton(t, a, "Cancel")
	uiDoWait(func() { a.runVideo(p, videoOps[0], []string{v}, 0, 2*time.Second) })
	waitFor(t, func() bool {
		var name string
		uiDoWait(func() {
			if e, ok := p.tab().current(); ok {
				name = e.Name
			}
		})
		return name == "clip (0-00–0-02).mp4"
	})
	if after, _ := os.ReadFile(v); string(after) != string(before) {
		t.Fatal("the video itself changed")
	}
	// the sound of a video without sound: said, no file
	uiDoWait(func() { a.runVideo(p, videoOps[1], []string{v}, 0, 0) })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "has no sound") })
	if m, _ := filepath.Glob(filepath.Join(dir, "*sound*")); len(m) != 0 {
		t.Fatal(m)
	}
}
