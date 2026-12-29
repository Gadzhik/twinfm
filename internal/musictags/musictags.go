// Package musictags reads and writes the tags of music files (title,
// artist, album…) and turns them into file names and back. MP3 (ID3v2)
// and FLAC (Vorbis comments) are written in Go; Ogg, Opus, M4A and the
// rest through ffmpeg when it is installed, copying the sound as it is.
// A file is never left half-written: the new one is made next to it and
// put in its place.
package musictags

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/bogem/id3v2/v2"
	"github.com/dhowden/tag"
	"github.com/go-flac/flacvorbis/v2"
	flac "github.com/go-flac/go-flac/v2"
)

// Tr translates the error texts; the UI sets it.
var Tr = func(s string) string { return s }

// Field names, also the pattern words: [artist] - [title].
const (
	Title       = "title"
	Artist      = "artist"
	Album       = "album"
	AlbumArtist = "albumartist"
	Year        = "year"
	Track       = "track"
	Genre       = "genre"
)

// Fields in the order they are shown.
var Fields = []string{Title, Artist, Album, AlbumArtist, Year, Track, Genre}

// Tags of one file; an absent field is "".
type Tags map[string]string

// ErrNoFFmpeg: this format is written by ffmpeg, which is not installed.
var ErrNoFFmpeg = errors.New("ffmpeg is needed to write the tags of this kind of file")

// Music says whether the name looks like a music file this package knows.
func Music(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp3", ".flac", ".ogg", ".oga", ".opus", ".m4a", ".m4b", ".mp4", ".aac", ".wma":
		return true
	}
	return false
}

// Read gives the tags of a file.
func Read(path string) (Tags, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m, err := tag.ReadFrom(f)
	if err != nil {
		if errors.Is(err, tag.ErrNoTagsFound) {
			return Tags{}, nil
		}
		return nil, err
	}
	t := Tags{Title: m.Title(), Artist: m.Artist(), Album: m.Album(), AlbumArtist: m.AlbumArtist(), Genre: m.Genre()}
	if y := m.Year(); y > 0 {
		t[Year] = strconv.Itoa(y)
	}
	if n, _ := m.Track(); n > 0 {
		t[Track] = strconv.Itoa(n)
	}
	for k, v := range t {
		t[k] = strings.TrimSpace(strings.TrimRight(v, "\x00"))
		if t[k] == "" {
			delete(t, k)
		}
	}
	return t, nil
}

// Write sets the fields in set ("" removes one) and keeps the rest.
func Write(ctx context.Context, path string, set Tags) error {
	if len(set) == 0 {
		return nil
	}
	for k := range set {
		if !known(k) {
			return fmt.Errorf("unknown field %q", k)
		}
	}
	if v := set[Track]; v != "" {
		if n, err := strconv.Atoi(v); err != nil || n < 0 {
			return fmt.Errorf(Tr("the track must be a number: %q"), v)
		}
	}
	if v := set[Year]; v != "" {
		if n, err := strconv.Atoi(v); err != nil || n < 0 || n > 9999 {
			return fmt.Errorf(Tr("the year must be a number: %q"), v)
		}
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return writeMP3(path, set)
	case ".flac":
		return writeFLAC(path, set)
	}
	return writeFFmpeg(ctx, path, set)
}

func known(k string) bool {
	for _, f := range Fields {
		if f == k {
			return true
		}
	}
	return false
}

var id3Frames = map[string]string{Title: "TIT2", Artist: "TPE1", Album: "TALB", AlbumArtist: "TPE2", Year: "TDRC", Track: "TRCK", Genre: "TCON"}

func writeMP3(path string, set Tags) error {
	t, err := id3v2.Open(path, id3v2.Options{Parse: true})
	if err != nil {
		return err
	}
	defer t.Close()
	if t.Version() < 3 {
		t.SetVersion(4)
	}
	t.SetDefaultEncoding(id3v2.EncodingUTF8)
	if t.Version() == 3 {
		t.SetDefaultEncoding(id3v2.EncodingUTF16) // v2.3 has no UTF-8
	}
	for k, v := range set {
		id := id3Frames[k]
		if k == Year && t.Version() == 3 {
			id = "TYER"
		}
		t.DeleteFrames(id)
		if v != "" {
			t.AddTextFrame(id, t.DefaultEncoding(), v)
		}
	}
	return t.Save()
}

var vorbisKeys = map[string]string{Title: "TITLE", Artist: "ARTIST", Album: "ALBUM", AlbumArtist: "ALBUMARTIST", Year: "DATE", Track: "TRACKNUMBER", Genre: "GENRE"}

func writeFLAC(path string, set Tags) error {
	f, err := flac.ParseFile(path)
	if err != nil {
		return err
	}
	var cmt *flacvorbis.MetaDataBlockVorbisComment
	at := -1
	for i, m := range f.Meta {
		if m.Type == flac.VorbisComment {
			if cmt, err = flacvorbis.ParseFromMetaDataBlock(*m); err != nil {
				f.Close()
				return err
			}
			at = i
		}
	}
	if cmt == nil {
		cmt = flacvorbis.New()
	}
	for k, v := range set {
		key := vorbisKeys[k]
		keep := cmt.Comments[:0]
		for _, c := range cmt.Comments {
			name, _, _ := strings.Cut(c, "=")
			if !strings.EqualFold(name, key) && !(k == AlbumArtist && strings.EqualFold(name, "ALBUM ARTIST")) {
				keep = append(keep, c)
			}
		}
		cmt.Comments = keep
		if v != "" {
			cmt.Comments = append(cmt.Comments, key+"="+v)
		}
	}
	block := cmt.Marshal()
	if at >= 0 {
		f.Meta[at] = &block
	} else {
		f.Meta = append(f.Meta, &block)
	}
	return replace(path, func(tmp string) error {
		out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			f.Close()
			return err
		}
		_, err = f.WriteTo(out)
		f.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		return err
	})
}

var ffKeys = map[string]string{Title: "title", Artist: "artist", Album: "album", AlbumArtist: "album_artist", Year: "date", Track: "track", Genre: "genre"}

func writeFFmpeg(ctx context.Context, path string, set Tags) error {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New(Tr(ErrNoFFmpeg.Error()))
	}
	return replace(path, func(tmp string) error {
		args := []string{"-nostdin", "-v", "error", "-y", "-i", path, "-map", "0", "-c", "copy", "-map_metadata", "0"}
		ogg := strings.Contains(".ogg.oga.opus", strings.ToLower(filepath.Ext(path)))
		for k, v := range set {
			args = append(args, "-metadata", ffKeys[k]+"="+v)
			if ogg { // Ogg keeps the tags in the stream, not the file
				args = append(args, "-metadata:s:a:0", ffKeys[k]+"="+v)
			}
		}
		args = append(args, tmp)
		cmd := exec.CommandContext(ctx, ff, args...)
		hide(cmd)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(string(out)))
		}
		return nil
	})
}

// replace has write make the new file under a temporary name next to
// path (with path's extension, which ffmpeg needs), then puts it in
// path's place with path's permissions.
func replace(path string, write func(tmp string) error) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	dir, ext := filepath.Dir(path), filepath.Ext(path)
	var tmp string
	for i := 0; ; i++ {
		tmp = filepath.Join(dir, fmt.Sprintf(".twinfm-tags-%d-%d%s", os.Getpid(), i, ext))
		if _, err := os.Lstat(tmp); errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	if err := write(tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	os.Chmod(tmp, st.Mode().Perm())
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// ---- names from tags and back

var word = regexp.MustCompile(`\[([a-z]+)\]`)

// CheckPattern says what is wrong with a pattern: unknown words, none.
func CheckPattern(p string) error {
	ws := word.FindAllStringSubmatch(p, -1)
	if len(ws) == 0 {
		return errors.New(Tr("the pattern has no field: use [artist], [title], [album], [albumartist], [year], [track] or [genre]"))
	}
	for _, w := range ws {
		if !known(w[1]) {
			return fmt.Errorf(Tr("[%s] is not a field: use [artist], [title], [album], [albumartist], [year], [track] or [genre]"), w[1])
		}
	}
	return nil
}

// Name makes a file name (without the extension) from the tags: [track]
// gets two digits; a field the file has not leaves "" and is reported.
func Name(pattern string, t Tags) (name string, missing []string) {
	name = word.ReplaceAllStringFunc(pattern, func(m string) string {
		k := m[1 : len(m)-1]
		v := t[k]
		if v == "" {
			missing = append(missing, k)
			return ""
		}
		if k == Track {
			if n, err := strconv.Atoi(v); err == nil {
				v = fmt.Sprintf("%02d", n)
			}
		}
		return safe(v)
	})
	return strings.TrimSpace(name), missing
}

// safe drops what a file name cannot hold on Windows or Linux.
func safe(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		if r < 32 {
			return -1
		}
		return r
	}, s)
}

// Parse reads tags out of a file name (without the extension) by the
// pattern: "[track] [artist] - [title]" reads "03 Queen - Bohemian
// Rhapsody". ok is false when the name does not fit.
func Parse(pattern, name string) (Tags, bool) {
	var re strings.Builder
	re.WriteString("^")
	var keys []string
	last := 0
	for _, m := range word.FindAllStringSubmatchIndex(pattern, -1) {
		re.WriteString(regexp.QuoteMeta(pattern[last:m[0]]))
		k := pattern[m[2]:m[3]]
		keys = append(keys, k)
		switch k {
		case Track, Year:
			re.WriteString(`\s*(\d+)\s*`)
		default:
			re.WriteString(`(.+?)`)
		}
		last = m[1]
	}
	re.WriteString(regexp.QuoteMeta(pattern[last:]))
	re.WriteString("$")
	rx, err := regexp.Compile(re.String())
	if err != nil {
		return nil, false
	}
	sub := rx.FindStringSubmatch(strings.TrimSpace(name))
	if sub == nil {
		return nil, false
	}
	t := Tags{}
	for i, k := range keys {
		v := strings.TrimSpace(sub[i+1])
		if k == Track {
			if n, err := strconv.Atoi(v); err == nil {
				v = strconv.Itoa(n)
			}
		}
		if prev, ok := t[k]; ok && prev != v {
			return nil, false // the same field twice, two values
		}
		t[k] = v
	}
	return t, true
}
