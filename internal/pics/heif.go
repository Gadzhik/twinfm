package pics

import (
	"context"
	"errors"
	"image"
	_ "image/png" // the decoders write PNG
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ErrNoHEIFDecoder: Go has no HEIC or AVIF decoder, so TwinFM uses a
// program for the picture itself (its EXIF is read without one).
var ErrNoHEIFDecoder = errors.New("HEIC and AVIF pictures need one of these programs installed: libheif (heif-dec or heif-convert), ImageMagick (magick) or ffmpeg")

// heifTools decode HEIC/HEIF/AVIF into PNG, the first found is used;
// each turns the picture as the file says (its rotation and mirror
// properties), so its EXIF orientation is not applied again.
var heifTools = []struct {
	bin  string
	args func(in, out string) []string
}{
	{"heif-dec", func(in, out string) []string { return []string{in, out} }},
	{"heif-convert", func(in, out string) []string { return []string{in, out} }},
	{"magick", func(in, out string) []string { return []string{in, out} }},
	{"ffmpeg", func(in, out string) []string { return []string{"-v", "error", "-y", "-i", in, "-frames:v", "1", out} }},
}

// HEIFDecoder names the program that decodes HEIC and AVIF here, "" when
// there is none.
func HEIFDecoder() string {
	for _, t := range heifTools {
		if _, err := exec.LookPath(t.bin); err == nil {
			return t.bin
		}
	}
	return ""
}

// decodeHEIF decodes a HEIC, HEIF or AVIF picture with the first program
// found, through a temporary folder.
func decodeHEIF(raw []byte) (image.Image, error) {
	dir, err := os.MkdirTemp("", "twinfm-heif-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "in.heic"), filepath.Join(dir, "out.png")
	if err := os.WriteFile(in, raw, 0o600); err != nil {
		return nil, err
	}
	var last error
	for _, t := range heifTools {
		bin, err := exec.LookPath(t.bin)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		cmd := exec.CommandContext(ctx, bin, t.args(in, out)...)
		hideWindow(cmd)
		msg, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			last = errors.New(t.bin + ": " + firstLine(string(msg), err.Error()))
			continue
		}
		f, err := os.Open(out)
		if err != nil {
			last = err
			continue
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err == nil {
			return img, nil
		}
		last = err
	}
	if last == nil {
		return nil, ErrNoHEIFDecoder
	}
	return nil, last
}

func firstLine(s, or string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if s == "" {
		return or
	}
	return s
}
