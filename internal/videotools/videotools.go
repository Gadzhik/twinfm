// Package videotools runs ffmpeg for everyday jobs on videos: cut a
// piece out without re-encoding, take the sound out, make a GIF, make a
// video smaller for a messenger, join videos, and a sheet of frames. Each
// result is a new file next to the first video, never over a file; a job
// stopped or failed leaves nothing behind.
package videotools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"twinfm/internal/platform"
)

// Tr translates the error texts; the UI sets it.
var Tr = func(s string) string { return s }

// ErrNoFFmpeg: ffmpeg or ffprobe is not installed.
var ErrNoFFmpeg = errors.New("ffmpeg is not installed: install it (pacman -S ffmpeg, apt install ffmpeg, winget install ffmpeg) and try again")

// Have says whether ffmpeg and ffprobe are there.
func Have() bool {
	_, e1 := exec.LookPath("ffmpeg")
	_, e2 := exec.LookPath("ffprobe")
	return e1 == nil && e2 == nil
}

// Video is what ffprobe says of a file.
type Video struct {
	Duration      time.Duration
	Width, Height int
	VideoCodec    string
	AudioCodec    string // "" when there is no sound
	Subs          []Sub  // subtitle tracks
}

// Sub is a subtitle track of a video.
type Sub struct {
	N     int // among the video's subtitle tracks, from 0 (ffmpeg's 0:s:N)
	Codec string
	Lang  string
	Title string
}

// Text says whether the track is text (it can be written as .srt);
// otherwise it is pictures (Blu-ray, DVD).
func (s Sub) Text() bool {
	switch s.Codec {
	case "hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle", "xsub":
		return false
	}
	return true
}

func (s Sub) ass() bool { return s.Codec == "ass" || s.Codec == "ssa" }

// Probe reads a video's length, size and codecs.
func Probe(ctx context.Context, path string) (Video, error) {
	if !Have() {
		return Video{}, errors.New(Tr(ErrNoFFmpeg.Error()))
	}
	c := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	platform.HideWindow(c)
	out, err := c.Output()
	if err != nil {
		return Video{}, fmt.Errorf(Tr("%s cannot be read as a video"), filepath.Base(path))
	}
	var r struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Type   string `json:"codec_type"`
			Codec  string `json:"codec_name"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
			Pic    struct {
				Attached int `json:"attached_pic"`
			} `json:"disposition"`
			Tags struct {
				Language string `json:"language"`
				Title    string `json:"title"`
			} `json:"tags"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return Video{}, err
	}
	var v Video
	if f, err := strconv.ParseFloat(r.Format.Duration, 64); err == nil {
		v.Duration = time.Duration(f * float64(time.Second))
	}
	for _, s := range r.Streams {
		switch {
		case s.Type == "video" && s.Pic.Attached == 0 && v.VideoCodec == "":
			v.VideoCodec, v.Width, v.Height = s.Codec, s.Width, s.Height
		case s.Type == "audio" && v.AudioCodec == "":
			v.AudioCodec = s.Codec
		case s.Type == "subtitle":
			v.Subs = append(v.Subs, Sub{N: len(v.Subs), Codec: s.Codec, Lang: s.Tags.Language, Title: s.Tags.Title})
		}
	}
	if v.VideoCodec == "" {
		return v, fmt.Errorf(Tr("%s has no picture: it is not a video"), filepath.Base(path))
	}
	return v, nil
}

// ParseTime reads 90, 1:30, 01:02:03 or 1:30.5 (seconds may have a
// fraction).
func ParseTime(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New(Tr("no time given"))
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0, fmt.Errorf(Tr("not a time: %q (e.g. 1:30 or 01:02:03)"), s)
	}
	var total float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.ReplaceAll(p, ",", "."), 64)
		if err != nil || f < 0 || (i > 0 && f >= 60) {
			return 0, fmt.Errorf(Tr("not a time: %q (e.g. 1:30 or 01:02:03)"), s)
		}
		total = total*60 + f
	}
	return time.Duration(total * float64(time.Second)), nil
}

// Stamp writes d as 1-02-03 or 2-03 for a file name (no colons: Windows
// forbids them).
func Stamp(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d-%02d-%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d-%02d", s/60, s%60)
}

func secs(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', 3, 64) }

// Free is want, or "name (2).ext"… when want is taken.
func Free(want string) string {
	if _, err := os.Lstat(want); errors.Is(err, os.ErrNotExist) {
		return want
	}
	ext := filepath.Ext(want)
	b := strings.TrimSuffix(want, ext)
	for i := 2; ; i++ {
		p := fmt.Sprintf("%s (%d)%s", b, i, ext)
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
	}
}

// run runs ffmpeg writing out (a free name worked out before), telling
// the share done from its progress over total; a failed or stopped run
// leaves no file.
func run(ctx context.Context, out string, total time.Duration, tell func(float64), args ...string) (string, error) {
	return runIn(ctx, "", out, total, tell, args...)
}

// runIn is run in the folder dir (for filters that name a file, which is
// then a plain name with nothing to escape).
func runIn(ctx context.Context, dir, out string, total time.Duration, tell func(float64), args ...string) (string, error) {
	if !Have() {
		return "", errors.New(Tr(ErrNoFFmpeg.Error()))
	}
	out = Free(out)
	full := append([]string{"-nostdin", "-hide_banner", "-v", "error", "-progress", "pipe:1", "-nostats"}, args...)
	full = append(full, "-n", out) // -n: never over a file, even one made meanwhile
	c := exec.CommandContext(ctx, "ffmpeg", full...)
	c.Dir = dir
	platform.HideWindow(c)
	var stderr strings.Builder
	c.Stderr = &stderr
	pipe, err := c.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := c.Start(); err != nil {
		return "", err
	}
	sc := bufio.NewScanner(pipe)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "out_time_us="); ok && tell != nil && total > 0 {
			if us, err := strconv.ParseInt(v, 10, 64); err == nil {
				tell(min(1, float64(us)/float64(total.Microseconds())))
			}
		}
	}
	err = c.Wait()
	if ctx.Err() != nil {
		os.Remove(out)
		return "", ctx.Err()
	}
	if err != nil {
		os.Remove(out)
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		return "", fmt.Errorf("ffmpeg: %s", msg)
	}
	return out, nil
}

func base(in, suffix, ext string) string {
	b := strings.TrimSuffix(in, filepath.Ext(in))
	if ext == "" {
		ext = filepath.Ext(in)
	}
	return b + " (" + suffix + ")" + ext
}

// Cut copies from…to without re-encoding: fast, and the picture is as it
// was; the cut starts at the key frame at or before from.
func Cut(ctx context.Context, in string, from, to time.Duration, tell func(float64)) (string, error) {
	if to <= from {
		return "", errors.New(Tr("the end must be after the start"))
	}
	out := base(in, Stamp(from)+"–"+Stamp(to), "")
	return run(ctx, out, to-from, tell, "-ss", secs(from), "-to", secs(to), "-i", in, "-map", "0", "-c", "copy", "-avoid_negative_ts", "make_zero")
}

// Sound takes the sound out: as it is (AAC into .m4a, Opus into .opus,
// MP3 into .mp3), else made into MP3.
func Sound(ctx context.Context, in string, v Video, tell func(float64)) (string, error) {
	if v.AudioCodec == "" {
		return "", fmt.Errorf(Tr("%s has no sound"), filepath.Base(in))
	}
	ext, codec := map[string]string{"aac": ".m4a", "opus": ".opus", "mp3": ".mp3", "flac": ".flac", "vorbis": ".ogg"}[v.AudioCodec], "copy"
	if ext == "" {
		ext, codec = ".mp3", "libmp3lame"
	}
	args := []string{"-i", in, "-vn", "-map", "0:a:0", "-c:a", codec}
	if codec != "copy" {
		args = append(args, "-q:a", "2")
	}
	return run(ctx, base(in, Tr("sound"), ext), v.Duration, tell, args...)
}

// GIF makes an animated GIF of from…to, width pixels wide, 12 frames a
// second, with its own palette (much better colours than the default).
func GIF(ctx context.Context, in string, from, to time.Duration, width int, tell func(float64)) (string, error) {
	if to <= from {
		return "", errors.New(Tr("the end must be after the start"))
	}
	if to-from > time.Minute {
		return "", errors.New(Tr("a GIF of more than a minute would be huge: take a shorter piece"))
	}
	vf := fmt.Sprintf("fps=12,scale=%d:-1:flags=lanczos,split[a][b];[a]palettegen=stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=4", width)
	return run(ctx, base(in, Stamp(from)+"–"+Stamp(to), ".gif"), to-from, tell, "-ss", secs(from), "-to", secs(to), "-i", in, "-vf", vf, "-loop", "0")
}

// Smaller re-encodes to H.264 no higher than height lines (720 is fine
// for a phone screen) with AAC sound, playable everywhere.
func Smaller(ctx context.Context, in string, v Video, height int, tell func(float64)) (string, error) {
	h := min(height, v.Height)
	h -= h % 2
	args := []string{"-i", in, "-map", "0:v:0", "-map", "0:a:0?", "-vf", fmt.Sprintf("scale=-2:%d", h),
		"-c:v", "libx264", "-preset", "medium", "-crf", "26", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "128k", "-movflags", "+faststart"}
	return run(ctx, base(in, Tr("smaller"), ".mp4"), v.Duration, tell, args...)
}

// Join puts videos one after the other without re-encoding; they must
// be alike (the same codecs and size, as from one camera).
func Join(ctx context.Context, ins []string, vs []Video, tell func(float64)) (string, error) {
	if len(ins) < 2 {
		return "", errors.New(Tr("select two videos or more to join"))
	}
	var total time.Duration
	for i, v := range vs {
		if v.VideoCodec != vs[0].VideoCodec || v.Width != vs[0].Width || v.Height != vs[0].Height || v.AudioCodec != vs[0].AudioCodec {
			return "", fmt.Errorf(Tr("%s is not like %s (codec, size or sound differ): joining without re-encoding needs videos alike, as from one camera"), filepath.Base(ins[i]), filepath.Base(ins[0]))
		}
		total += v.Duration
	}
	list, err := os.CreateTemp("", "twinfm-join-*.txt")
	if err != nil {
		return "", err
	}
	defer os.Remove(list.Name())
	for _, in := range ins {
		abs, _ := filepath.Abs(in)
		fmt.Fprintf(list, "file '%s'\n", strings.ReplaceAll(filepath.ToSlash(abs), "'", `'\''`))
	}
	list.Close()
	out := base(ins[0], fmt.Sprintf(Tr("and %d more"), len(ins)-1), "")
	return run(ctx, out, total, tell, "-f", "concat", "-safe", "0", "-i", list.Name(), "-map", "0", "-c", "copy")
}

// Sheet makes one picture of cols×rows frames spread over the video.
func Sheet(ctx context.Context, in string, v Video, cols, rows int, tell func(float64)) (string, error) {
	n := cols * rows
	if v.Duration <= 0 {
		return "", errors.New(Tr("the video's length is not known"))
	}
	every := v.Duration.Seconds() / float64(n)
	vf := fmt.Sprintf("fps=1/%f,scale=360:-2,tile=%dx%d:padding=4:margin=4", every, cols, rows)
	return run(ctx, base(in, Tr("frames"), ".jpg"), v.Duration, tell, "-i", in, "-vf", vf, "-frames:v", "1", "-q:v", "3")
}
