// Package subtitles reads and writes SubRip (.srt) and WebVTT (.vtt)
// subtitles, shifts their times, and turns one into the other. Old .srt
// files in Windows-1251 (Russian) or Windows-1252 are read too; what is
// written is always UTF-8.
package subtitles

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// Tr translates the package's messages (set by the interface).
var Tr = func(s string) string { return s }

// Cue is one subtitle: its text from Start to End.
type Cue struct {
	Start, End time.Duration
	Text       string // lines joined by "\n"
}

// Is says whether a file name is a subtitle file this package reads.
func Is(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".srt", ".vtt":
		return true
	}
	return false
}

// Text gives the bytes as UTF-8 text: as they are when they are UTF-8
// (a BOM dropped), else read as Windows-1251 when that gives Cyrillic
// letters, else as Windows-1252. It says which.
func Text(b []byte) (string, string) {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if utf8.Valid(b) {
		return string(b), "UTF-8"
	}
	cyr, _ := charmap.Windows1251.NewDecoder().Bytes(b)
	n, letters := 0, 0
	for _, r := range string(cyr) {
		if r >= 0x80 {
			n++
			if r >= 'А' && r <= 'я' || r == 'ё' || r == 'Ё' {
				letters++
			}
		}
	}
	if n > 0 && letters*10 >= n*8 {
		return string(cyr), "Windows-1251"
	}
	lat, _ := charmap.Windows1252.NewDecoder().Bytes(b)
	return string(lat), "Windows-1252"
}

// Parse reads SRT or WebVTT text.
func Parse(text string) ([]Cue, error) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	var cues []Cue
	for _, block := range strings.Split(text, "\n\n") {
		lines := strings.Split(strings.Trim(block, "\n"), "\n")
		at := -1
		for i, l := range lines {
			if strings.Contains(l, "-->") {
				at = i
				break
			}
		}
		if at < 0 || at > 1 { // WEBVTT header, NOTE, STYLE, or not a cue
			continue
		}
		parts := strings.SplitN(lines[at], "-->", 2)
		start, err1 := parseTime(parts[0])
		end, err2 := parseTime(strings.Fields(parts[1] + " ")[0]) // VTT settings after the time
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf(Tr("not a subtitle time: %q"), lines[at])
		}
		cues = append(cues, Cue{Start: start, End: end, Text: strings.Join(lines[at+1:], "\n")})
	}
	if len(cues) == 0 {
		return nil, errors.New(Tr("no subtitles found in it (SRT or WebVTT)"))
	}
	return cues, nil
}

// parseTime reads 00:01:02,345, 00:01:02.345 or 01:02.345.
func parseTime(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.Replace(s, ",", ".", 1))
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, errors.New("time")
	}
	var d time.Duration
	for i, p := range parts {
		if i < len(parts)-1 {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 {
				return 0, errors.New("time")
			}
			d = d*60 + time.Duration(n)
			continue
		}
		f, err := strconv.ParseFloat(p, 64)
		if err != nil || f < 0 || f >= 60 {
			return 0, errors.New("time")
		}
		return d*60*time.Second + time.Duration(f*1000+0.5)*time.Millisecond, nil
	}
	return 0, errors.New("time")
}

func stamp(d time.Duration, sep string) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, ms/60000%60, ms/1000%60, sep, ms%1000)
}

// SRT writes the cues as SubRip.
func SRT(cues []Cue) []byte {
	var b strings.Builder
	for i, c := range cues {
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, stamp(c.Start, ","), stamp(c.End, ","), c.Text)
	}
	return []byte(b.String())
}

// VTT writes the cues as WebVTT.
func VTT(cues []Cue) []byte {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for _, c := range cues {
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", stamp(c.Start, "."), stamp(c.End, "."), c.Text)
	}
	return []byte(b.String())
}

// Shift moves every cue by d (earlier when negative); a cue that would
// end before the start is dropped, one that would begin before it starts
// at 0. It says how many were dropped.
func Shift(cues []Cue, d time.Duration) ([]Cue, int) {
	out := make([]Cue, 0, len(cues))
	for _, c := range cues {
		c.Start, c.End = c.Start+d, c.End+d
		if c.End <= 0 {
			continue
		}
		c.Start = max(0, c.Start)
		out = append(out, c)
	}
	return out, len(cues) - len(out)
}

// ParseShift reads a shift: "+2", "-1.5", "+0:01.250", "-1:02:03"; a
// number alone is seconds.
func ParseShift(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", "."))
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(s, "+-")
	var d time.Duration
	var err error
	if strings.Contains(s, ":") {
		d, err = parseTime(s)
	} else {
		var f float64
		f, err = strconv.ParseFloat(s, 64)
		if err == nil && (f < 0 || f > 360000) {
			err = errors.New("")
		}
		d = time.Duration(f*1000+0.5) * time.Millisecond
	}
	if err != nil || s == "" {
		return 0, errors.New(Tr("not a shift: write +2.5 (seconds later), -1.2 (earlier) or -0:01:30"))
	}
	if neg {
		d = -d
	}
	return d, nil
}
