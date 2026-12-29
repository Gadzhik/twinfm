package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"

	"twinfm/internal/videotools"
)

// Alt+V on a .srt: the subtitle tools; a shift writes a new file next to
// it, the file itself unchanged; converting makes the .vtt.
func TestSubtitleTools(t *testing.T) {
	dir := t.TempDir()
	srt := filepath.Join(dir, "film.srt")
	orig := "1\n00:00:01,000 --> 00:00:02,000\nOne\n\n2\n00:00:05,000 --> 00:00:06,000\nTwo\n\n"
	put(t, srt, []byte(orig))
	a := duApp(t, dir)
	p := a.panels[0]
	cursorOn(t, p, "film.srt")
	uiDoWait(func() { a.runAction("video_tools") })
	waitFor(t, func() bool {
		return strings.Contains(overlayText(a), "in UTF-8 (an old file in Windows-1251 is read right)")
	})
	var e *dlgEntry
	uiDoWait(func() { e, _ = a.win.Canvas().Focused().(*dlgEntry) })
	if e == nil {
		t.Fatal("the shift is not focused")
	}
	uiDoWait(func() { e.SetText("+1.5"); e.onEnter() })
	out := filepath.Join(dir, "film (+1.5 s).srt")
	waitFor(t, func() bool { _, err := os.Stat(out); return err == nil })
	b, _ := os.ReadFile(out)
	if !strings.Contains(string(b), "00:00:02,500 --> 00:00:03,500\nOne") {
		t.Fatal(string(b))
	}
	if now, _ := os.ReadFile(srt); string(now) != orig {
		t.Fatal("the file itself changed")
	}
	made, _, err := subsJob([]string{srt}, "", true)
	if err != nil || filepath.Base(made[0]) != "film.vtt" {
		t.Fatal(made, err)
	}
	if b, _ := os.ReadFile(made[0]); !strings.HasPrefix(string(b), "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nOne") {
		t.Fatal(string(b))
	}
	if _, note, _ := subsJob([]string{srt}, "-2.5", false); !strings.Contains(note, "1 subtitles left out") {
		t.Fatal("dropped:", note)
	}
}

// Down picks "Make WebVTT" and Enter then makes it: the keys are not left
// on the turned-off field or on a radio button that ignores Enter.
func TestSubtitleToolsVTTByKeys(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "film.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nOne\n\n"))
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "film.srt")
	uiDoWait(func() { a.runAction("video_tools") })
	waitFor(t, func() bool { return strings.Contains(overlayText(a), "in UTF-8") })
	key(a, fyne.KeyDown)
	key(a, fyne.KeyReturn)
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dir, "film.vtt")); return err == nil })
}

// Alt+V on a video with a .srt next to it: adding it makes an .mkv with
// the track, and taking it out again gives the text back.
func TestVideoSubtitles(t *testing.T) {
	if !videotools.Have() {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	v := filepath.Join(dir, "clip.mp4")
	if out, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=160x120:rate=25:duration=3",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", v).CombinedOutput(); err != nil {
		t.Skip(string(out))
	}
	put(t, filepath.Join(dir, "clip.en.srt"), []byte("1\n00:00:00,500 --> 00:00:02,000\nHello\n\n"))
	a := duApp(t, dir)
	p := a.panels[0]
	op := func(id string) videoOp {
		for _, o := range videoOps {
			if o.id == id {
				return o
			}
		}
		t.Fatal(id)
		return videoOp{}
	}
	cursorOn(t, p, "clip.mp4")
	uiDoWait(func() { a.runVideo(p, op("subs_add"), []string{v}, 0, 0) })
	mkv := filepath.Join(dir, "clip (subtitles).mkv")
	waitFor(t, func() bool { // done: the cursor goes to the result
		var name string
		uiDoWait(func() {
			if e, ok := p.tab().current(); ok {
				name = e.Name
			}
		})
		return name == filepath.Base(mkv)
	})
	uiDoWait(func() { a.runVideo(p, op("subs_out"), []string{mkv}, 0, 0) })
	// the track got the three-letter language players show ("eng", not "en")
	out := filepath.Join(dir, "clip (subtitles).eng.srt")
	waitFor(t, func() bool { b, _ := os.ReadFile(out); return strings.Contains(string(b), "Hello") })
}
