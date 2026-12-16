package ui

import (
	"encoding/binary"
	"fmt"
	"sync"

	"fyne.io/fyne/v2"
)

// Fyne lays wrapped lines one under another at the font's own line height
// (ascent + descent + line gap) and puts its line spacing only between
// paragraphs: the lines of a paragraph stand close whatever the theme says.
// withLineGap gives a copy of a TrueType/OpenType font whose line gap is
// larger by extra (a share of the font's size), so every line of the text
// it draws, wrapped or not, has that much more room under it.

var (
	gapMu    sync.Mutex
	gapFonts = map[string]fyne.Resource{}
)

// withLineGap returns res with its line gap made larger by extra × the
// font's em; res itself when that cannot be done (not a font Go reads, or
// no extra).
func withLineGap(res fyne.Resource, extra float32) fyne.Resource {
	if res == nil || extra <= 0 {
		return res
	}
	key := fmt.Sprintf("%s+gap%.3f", res.Name(), extra)
	gapMu.Lock()
	defer gapMu.Unlock()
	if r, ok := gapFonts[key]; ok {
		return r
	}
	b, ok := patchLineGap(res.Content(), extra)
	if !ok {
		gapFonts[key] = res
		return res
	}
	r := fyne.NewStaticResource(key, b) // a name of its own: Fyne caches fonts by name
	gapFonts[key] = r
	return r
}

// patchLineGap adds extra × unitsPerEm to the hhea and OS/2 line gaps of
// a single font file (not a collection).
func patchLineGap(src []byte, extra float32) ([]byte, bool) {
	if len(src) < 12 {
		return nil, false
	}
	switch binary.BigEndian.Uint32(src) {
	case 0x00010000, 0x4f54544f, 0x74727565: // TrueType, "OTTO", "true"
	default:
		return nil, false
	}
	tables := map[string][2]uint32{} // offset, length
	n := int(binary.BigEndian.Uint16(src[4:]))
	for i := 0; i < n; i++ {
		rec := 12 + 16*i
		if rec+16 > len(src) {
			return nil, false
		}
		off, ln := binary.BigEndian.Uint32(src[rec+8:]), binary.BigEndian.Uint32(src[rec+12:])
		if uint64(off)+uint64(ln) > uint64(len(src)) {
			return nil, false
		}
		tables[string(src[rec:rec+4])] = [2]uint32{off, ln}
	}
	head, hhea := tables["head"], tables["hhea"]
	if head[1] < 54 || hhea[1] < 36 {
		return nil, false
	}
	upem := float32(binary.BigEndian.Uint16(src[head[0]+18:]))
	if upem == 0 {
		return nil, false
	}
	add := int32(extra*upem + 0.5)
	out := append([]byte(nil), src...)
	bump := func(at uint32) {
		v := int32(int16(binary.BigEndian.Uint16(out[at:]))) + add
		v = min(max(v, 0), 32767)
		binary.BigEndian.PutUint16(out[at:], uint16(int16(v)))
	}
	bump(hhea[0] + 8) // hhea.lineGap
	if os2 := tables["OS/2"]; os2[1] >= 74 {
		bump(os2[0] + 72) // OS/2.sTypoLineGap: used instead when the font asks (USE_TYPO_METRICS)
	}
	return out, true
}
