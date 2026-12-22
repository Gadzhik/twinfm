package platform

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
)

// The Recycle Bin keeps each deleted file as $R<id> with a note $I<id>
// beside it: a version (1 up to Windows 8, 2 since Windows 10), the size,
// the time of deletion (FILETIME) and the original path in UTF-16 (fixed
// 260 characters in version 1, with its length before it in version 2).

// parseRecycleInfo reads a $I file.
func parseRecycleInfo(b []byte) (path string, deleted time.Time, ok bool) {
	if len(b) < 24 {
		return "", time.Time{}, false
	}
	ver := binary.LittleEndian.Uint64(b[0:])
	ft := int64(binary.LittleEndian.Uint64(b[16:]))
	var name []byte
	switch ver {
	case 1:
		name = b[24:]
		if len(name) > 520 {
			name = name[:520]
		}
	case 2:
		if len(b) < 28 {
			return "", time.Time{}, false
		}
		n := int(binary.LittleEndian.Uint32(b[24:]))
		if n <= 0 || 28+2*n > len(b) {
			return "", time.Time{}, false
		}
		name = b[28 : 28+2*n]
	default:
		return "", time.Time{}, false
	}
	u := make([]uint16, 0, len(name)/2)
	for i := 0; i+1 < len(name); i += 2 {
		c := binary.LittleEndian.Uint16(name[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	if len(u) == 0 {
		return "", time.Time{}, false
	}
	// FILETIME: 100 ns steps since 1601-01-01 UTC
	const since1601 = 116444736000000000
	return string(utf16.Decode(u)), time.Unix(0, (ft-since1601)*100), true
}

// findRecycled looks in a Recycle Bin folder for the newest note of the
// file deleted at or after start, and gives its $R and $I files ("" when
// there is none).
func findRecycled(dir, original string, start time.Time) (file, info string) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	var best time.Time
	for _, e := range es {
		n := e.Name()
		if len(n) < 3 || !strings.EqualFold(n[:2], "$I") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			continue
		}
		p, at, ok := parseRecycleInfo(b)
		// the clocks agree to the second: a little slack before start
		if !ok || !strings.EqualFold(filepath.Clean(p), original) || at.Before(start.Add(-2*time.Second)) || at.Before(best) {
			continue
		}
		r := filepath.Join(dir, "$R"+n[2:])
		if _, err := os.Lstat(r); err != nil {
			continue
		}
		best, file, info = at, r, filepath.Join(dir, n)
	}
	return file, info
}
