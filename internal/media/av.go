package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dhowden/tag"

	"twinfm/internal/platform"
)

// Kind classifies a file name: "pdf", "video", "audio" or "".
func Kind(name string) string {
	ext := strings.ToLower(name)
	if i := strings.LastIndexByte(ext, '.'); i >= 0 {
		ext = ext[i+1:]
	} else {
		return ""
	}
	switch ext {
	case "pdf", "epub", "xps", "cbz", "fb2":
		return "pdf"
	case "mp4", "mkv", "webm", "avi", "mov", "m4v", "wmv", "flv", "mpg", "mpeg", "ts", "3gp", "ogv":
		return "video"
	case "mp3", "flac", "ogg", "oga", "opus", "wav", "m4a", "aac", "wma", "aiff", "aif", "ape", "wv", "mka":
		return "audio"
	}
	return ""
}

// HaveFFmpeg reports whether ffprobe/ffmpeg are installed.
func HaveFFmpeg() bool {
	_, e1 := exec.LookPath("ffprobe")
	_, e2 := exec.LookPath("ffmpeg")
	return e1 == nil && e2 == nil
}

// Info is what ffprobe and the tags say about a media file.
type Info struct {
	Duration time.Duration
	Format   string
	Bitrate  int64
	Width    int
	Height   int
	Video    string // codec
	FPS      float64
	Audio    string // codec, rate, channels
	Title    string
	Artist   string
	Album    string
	Year     int
	Genre    string
	Track    int
	Cover    image.Image
}

func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, name, args...)
	platform.HideWindow(c)
	return c
}

// Probe reads metadata; ffprobe is optional (tags are read in Go).
func Probe(ctx context.Context, path string) (Info, error) {
	var in Info
	var perr error
	if _, err := exec.LookPath("ffprobe"); err == nil {
		perr = probeFF(ctx, path, &in)
	} else {
		perr = fmt.Errorf("ffprobe not installed")
	}
	if f, err := os.Open(path); err == nil {
		if m, err := tag.ReadFrom(f); err == nil {
			if m.Title() != "" {
				in.Title = m.Title()
			}
			if m.Artist() != "" {
				in.Artist = m.Artist()
			}
			if m.Album() != "" {
				in.Album = m.Album()
			}
			if m.Year() != 0 {
				in.Year = m.Year()
			}
			if m.Genre() != "" {
				in.Genre = m.Genre()
			}
			in.Track, _ = m.Track()
			if p := m.Picture(); p != nil && in.Cover == nil {
				if img, _, err := image.Decode(bytes.NewReader(p.Data)); err == nil {
					in.Cover = img
				}
			}
		}
		f.Close()
	}
	return in, perr
}

func probeFF(ctx context.Context, path string, in *Info) error {
	out, err := command(ctx, "ffprobe", "-v", "error", "-print_format", "json",
		"-show_format", "-show_streams", path).Output()
	if err != nil {
		return err
	}
	var r struct {
		Format struct {
			Name     string            `json:"format_long_name"`
			Duration string            `json:"duration"`
			BitRate  string            `json:"bit_rate"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
		Streams []struct {
			Type        string `json:"codec_type"`
			Codec       string `json:"codec_name"`
			Width       int    `json:"width"`
			Height      int    `json:"height"`
			FrameRate   string `json:"avg_frame_rate"`
			SampleRate  string `json:"sample_rate"`
			Channels    int    `json:"channels"`
			Disposition struct {
				Attached int `json:"attached_pic"`
			} `json:"disposition"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return err
	}
	in.Format = r.Format.Name
	if d, err := strconv.ParseFloat(r.Format.Duration, 64); err == nil {
		in.Duration = time.Duration(d * float64(time.Second))
	}
	in.Bitrate, _ = strconv.ParseInt(r.Format.BitRate, 10, 64)
	for k, v := range r.Format.Tags {
		switch strings.ToLower(k) {
		case "title":
			in.Title = v
		case "artist":
			in.Artist = v
		case "album":
			in.Album = v
		}
	}
	for _, s := range r.Streams {
		switch s.Type {
		case "video":
			if s.Disposition.Attached == 1 || in.Video != "" {
				continue
			}
			in.Video, in.Width, in.Height = s.Codec, s.Width, s.Height
			if a, b, ok := strings.Cut(s.FrameRate, "/"); ok {
				x, _ := strconv.ParseFloat(a, 64)
				y, _ := strconv.ParseFloat(b, 64)
				if y > 0 {
					in.FPS = x / y
				}
			}
		case "audio":
			if in.Audio == "" {
				in.Audio = s.Codec
				if s.SampleRate != "" {
					in.Audio += " " + s.SampleRate + " Hz"
				}
				switch s.Channels {
				case 1:
					in.Audio += " mono"
				case 2:
					in.Audio += " stereo"
				case 0:
				default:
					in.Audio += fmt.Sprintf(" %d ch", s.Channels)
				}
			}
		}
	}
	return nil
}

// Frame grabs one video frame at t, scaled to width w.
func Frame(ctx context.Context, path string, t time.Duration, w int) (image.Image, error) {
	out, err := command(ctx, "ffmpeg", "-v", "error", "-ss", fmt.Sprintf("%.2f", t.Seconds()), "-i", path,
		"-frames:v", "1", "-vf", fmt.Sprintf("scale=%d:-2", w), "-f", "image2pipe", "-vcodec", "png", "-").Output()
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(out))
}

// FormatDuration prints 1:02:03 or 4:05.
func FormatDuration(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// ---- audio playback through ffplay (no window)

var (
	playMu  sync.Mutex
	playCmd *exec.Cmd
	playing string
)

// CanPlay reports whether audio can be played inside TwinFM.
func CanPlay() bool { _, err := exec.LookPath("ffplay"); return err == nil }

// Play starts playing path from position start, stopping anything else.
// done is called (off the UI thread) when it ends by itself.
func Play(path string, start time.Duration, done func()) error {
	Stop()
	c := exec.Command("ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet",
		"-ss", fmt.Sprintf("%.1f", start.Seconds()), path)
	platform.HideWindow(c)
	if err := c.Start(); err != nil {
		return err
	}
	playMu.Lock()
	playCmd, playing = c, path
	playMu.Unlock()
	go func() {
		_ = c.Wait()
		playMu.Lock()
		mine := playCmd == c
		if mine {
			playCmd, playing = nil, ""
		}
		playMu.Unlock()
		if mine && done != nil {
			done()
		}
	}()
	return nil
}

// Stop ends playback.
func Stop() {
	playMu.Lock()
	c := playCmd
	playCmd, playing = nil, ""
	playMu.Unlock()
	if c != nil && c.Process != nil {
		_ = c.Process.Kill()
	}
}

// Playing returns the file being played, or "".
func Playing() string {
	playMu.Lock()
	defer playMu.Unlock()
	return playing
}
