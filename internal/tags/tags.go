// Package tags keeps words and colours on files themselves, so they go
// with a file when it is renamed or moved: on Linux and macOS in the
// extended attribute user.xdg.tags (the one KDE's Dolphin and Baloo use,
// comma separated), on Windows in an NTFS stream of that name.
package tags

import (
	"errors"
	"image/color"
	"sort"
	"strings"
)

// Attr is the attribute (or NTFS stream) the tags are kept in.
const Attr = "user.xdg.tags"

// ErrUnsupported: the drive keeps no tags (FAT, exFAT, a network share
// without extended attributes…).
var ErrUnsupported = errors.New("this drive cannot keep tags")

// Colours are the colour tags, in the order they are offered; a file
// tagged "red" shows a red dot.
var Colours = []string{"red", "orange", "yellow", "green", "blue", "purple", "gray"}

var colourRGB = map[string]color.NRGBA{
	"red":    {0xe5, 0x48, 0x4d, 0xff},
	"orange": {0xf5, 0x8a, 0x1f, 0xff},
	"yellow": {0xf2, 0xc9, 0x1d, 0xff},
	"green":  {0x3f, 0xb9, 0x50, 0xff},
	"blue":   {0x3b, 0x82, 0xf6, 0xff},
	"purple": {0xa8, 0x55, 0xf7, 0xff},
	"gray":   {0x9a, 0x9a, 0x9a, 0xff},
}

// Colour gives a colour tag's colour (any case: Dolphin users may write
// "Red").
func Colour(tag string) (color.NRGBA, bool) {
	c, ok := colourRGB[strings.ToLower(tag)]
	return c, ok
}

// Parse splits the stored value: comma separated, blanks and repeats
// dropped, the order kept.
func Parse(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.Split(s, ",") {
		t = strings.TrimSpace(t)
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	return out
}

// Clean makes a tag storable: no commas, no spaces around it.
func Clean(t string) string {
	return strings.TrimSpace(strings.ReplaceAll(t, ",", " "))
}

// Has says whether list has tag, case ignored.
func Has(list []string, tag string) bool {
	for _, t := range list {
		if strings.EqualFold(t, tag) {
			return true
		}
	}
	return false
}

// With and Without give list with tag added or taken away.
func With(list []string, tag string) []string {
	if tag = Clean(tag); tag == "" || Has(list, tag) {
		return list
	}
	return append(append([]string(nil), list...), tag)
}

func Without(list []string, tag string) []string {
	var out []string
	for _, t := range list {
		if !strings.EqualFold(t, tag) {
			out = append(out, t)
		}
	}
	return out
}

// Sorted puts colours first, in their order, then words alphabetically.
func Sorted(list []string) []string {
	out := append([]string(nil), list...)
	rank := func(t string) int {
		for i, c := range Colours {
			if strings.EqualFold(c, t) {
				return i
			}
		}
		return len(Colours)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := rank(out[i]), rank(out[j])
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(out[i]) < strings.ToLower(out[j])
	})
	return out
}

// Get reads a file's tags; a file without any has none, not an error.
func Get(path string) ([]string, error) {
	s, err := get(path)
	if err != nil {
		return nil, err
	}
	return Parse(s), nil
}

// Set writes a file's tags; none removes the attribute. The file's
// modification time is left as it was.
func Set(path string, list []string) error {
	var keep []string
	for _, t := range list {
		if t = Clean(t); t != "" && !Has(keep, t) {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		return remove(path)
	}
	return set(path, strings.Join(keep, ","))
}

// Copy gives dst the tags of src (after a copy); a drive that keeps none
// is no error: the copy is what matters.
func Copy(src, dst string) {
	if l, err := Get(src); err == nil && len(l) > 0 {
		_ = Set(dst, l)
	}
}
