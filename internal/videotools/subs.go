package videotools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/text/language"

	"twinfm/internal/subtitles"
)

// SubName is where a subtitle track taken out of in goes: next to it,
// named as players find it by themselves ("film.eng.srt").
func SubName(in string, s Sub) string {
	b := strings.TrimSuffix(in, filepath.Ext(in))
	if l := strings.ToLower(s.Lang); l != "" && l != "und" && !strings.ContainsAny(l, `/\. `) {
		b += "." + l
	}
	if s.ass() {
		return b + ".ass"
	}
	return b + ".srt"
}

// TakeSub writes a text subtitle track of in to a file next to it (.ass
// kept as it is, the others as .srt).
func TakeSub(ctx context.Context, in string, s Sub, tell func(float64)) (string, error) {
	if !s.Text() {
		return "", fmt.Errorf(Tr("subtitle track %d is pictures (%s), not text: it cannot be made a .srt"), s.N+1, s.Codec)
	}
	codec := "srt"
	if s.ass() {
		codec = "copy"
	}
	return run(ctx, SubName(in, s), 0, tell, "-i", in, "-map", fmt.Sprintf("0:s:%d", s.N), "-c:s", codec)
}

// utf8Copy writes the subtitle file src into dir as UTF-8 (an old .srt
// in Windows-1251 would show as nonsense otherwise), named name+its
// extension; .vtt becomes .srt (libass and Matroska take SRT).
func utf8Copy(src, dir, name string) (string, error) {
	b, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	ext := strings.ToLower(filepath.Ext(src))
	text, _ := subtitles.Text(b)
	if ext == ".srt" || ext == ".vtt" {
		cues, err := subtitles.Parse(text)
		if err != nil {
			return "", fmt.Errorf("%s: %w", filepath.Base(src), err)
		}
		text, ext = string(subtitles.SRT(cues)), ".srt"
	}
	out := filepath.Join(dir, name+ext)
	return out, os.WriteFile(out, []byte(text), 0o600)
}

// SubFiles are the subtitle files next to a video that belong to it:
// "film.srt", "film.en.srt", "film.ass"…
func SubFiles(video string) []string {
	dir, base := filepath.Dir(video), strings.TrimSuffix(filepath.Base(video), filepath.Ext(video))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		n := e.Name()
		ext := strings.ToLower(filepath.Ext(n))
		if e.IsDir() || ext != ".srt" && ext != ".vtt" && ext != ".ass" && ext != ".ssa" {
			continue
		}
		stem := strings.TrimSuffix(n, filepath.Ext(n))
		if strings.EqualFold(stem, base) || strings.HasPrefix(strings.ToLower(stem), strings.ToLower(base)+".") {
			out = append(out, filepath.Join(dir, n))
		}
	}
	return out
}

// burnExt is the container of a video with burnt-in subtitles: the
// video's own when it takes H.264 and its sound, else Matroska.
func burnExt(in string) string {
	switch e := strings.ToLower(filepath.Ext(in)); e {
	case ".mp4", ".m4v", ".mov", ".mkv":
		return e
	}
	return ".mkv"
}

// Burn draws subtitles into the picture (re-encoding it as H.264; the
// sound is copied): from the file subFile when given, else from the
// video's track s.
func Burn(ctx context.Context, in, subFile string, s Sub, v Video, tell func(float64)) (string, error) {
	tmp, err := os.MkdirTemp("", "twinfm-subs-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	in, _ = filepath.Abs(in)
	out := base(in, Tr("subtitles"), burnExt(in))
	enc := []string{"-c:v", "libx264", "-crf", "20", "-preset", "medium", "-pix_fmt", "yuv420p", "-c:a", "copy"}
	var name string
	switch {
	case subFile != "":
		p, err := utf8Copy(subFile, tmp, "sub")
		if err != nil {
			return "", err
		}
		name = filepath.Base(p)
	case s.Text():
		name = "sub.ass" // as ASS keeps the track's own look
		if _, err := runIn(ctx, tmp, filepath.Join(tmp, name), 0, nil, "-i", in, "-map", fmt.Sprintf("0:s:%d", s.N), "-c:s", "ass"); err != nil {
			return "", err
		}
	default: // pictures: laid over the picture
		args := append([]string{"-i", in, "-filter_complex", fmt.Sprintf("[0:v:0][0:s:%d]overlay[v]", s.N), "-map", "[v]", "-map", "0:a?"}, enc...)
		return run(ctx, out, v.Duration, tell, args...)
	}
	args := append([]string{"-i", in, "-vf", "subtitles=" + name, "-map", "0:v:0", "-map", "0:a?"}, enc...)
	return runIn(ctx, tmp, out, v.Duration, tell, args...)
}

// SubLang is the language a subtitle file's name gives: "en" of
// "film.en.srt", "" when none.
func SubLang(subFile string) string {
	stem := strings.TrimSuffix(filepath.Base(subFile), filepath.Ext(subFile))
	if i := strings.LastIndexByte(stem, '.'); i > 0 {
		if l := strings.ToLower(stem[i+1:]); len(l) >= 2 && len(l) <= 3 && strings.Trim(l, "abcdefghijklmnopqrstuvwxyz") == "" {
			return l
		}
	}
	return ""
}

// trackLang is the three-letter code (ISO 639-2) Matroska's track
// language takes: ffmpeg writes "ru" as it is, and players then show the
// track's language as unknown. A code it does not know is left out.
func trackLang(l string) string {
	if len(l) != 2 {
		return l
	}
	b, err := language.ParseBase(l)
	if err != nil {
		return ""
	}
	return b.ISO3()
}

// AddSub puts the subtitle files into a copy of the video as tracks
// (Matroska, nothing re-encoded); players let you choose them or turn
// them off.
func AddSub(ctx context.Context, in string, subFiles []string, v Video, tell func(float64)) (string, error) {
	tmp, err := os.MkdirTemp("", "twinfm-subs-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	args := []string{"-i", in}
	var meta []string
	for i, f := range subFiles {
		p, err := utf8Copy(f, tmp, fmt.Sprint("sub", i))
		if err != nil {
			return "", err
		}
		args = append(args, "-i", p)
		if l := trackLang(SubLang(f)); l != "" {
			meta = append(meta, fmt.Sprintf("-metadata:s:s:%d", len(v.Subs)+i), "language="+l)
		}
	}
	args = append(args, "-map", "0")
	for i := range subFiles {
		args = append(args, "-map", fmt.Sprint(i+1))
	}
	args = append(append(args, "-c", "copy"), meta...)
	return run(ctx, base(in, Tr("subtitles"), ".mkv"), v.Duration, tell, args...)
}
