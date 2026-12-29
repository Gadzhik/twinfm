// Package hexedit edits the bytes of a file of any size in place: it
// reads only the part shown, keeps the changed bytes apart until they are
// saved, and writes back only those, so the file keeps its size (bytes
// are overwritten, never inserted or taken out).
package hexedit

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// Tr translates the package's messages (set by the interface).
var Tr = func(s string) string { return s }

// ErrChanged is returned by Save when the file changed on disk since it
// was opened: writing the bytes over it would mix two versions.
var ErrChanged = errors.New("the file changed on disk since it was opened")

type edit struct {
	off      int64
	old, new byte
	had      bool // off was already changed before this edit
	prev     byte // what it was changed to then
}

// File is a file open for editing.
type File struct {
	Path string
	Size int64
	mod  time.Time

	f       *os.File
	changes map[int64]byte
	undo    []edit
	redo    []edit
	cache   []byte // bytes from cacheAt, as on disk
	cacheAt int64
}

// Open opens the file to read; it is opened to write only when saved.
func Open(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf(Tr("%s is not a regular file"), path)
	}
	return &File{Path: path, Size: st.Size(), mod: st.ModTime(), f: f, changes: map[int64]byte{}}, nil
}

// Close lets the file go; unsaved changes are lost.
func (h *File) Close() error { return h.f.Close() }

// Read gives n bytes from off as they would be saved (fewer at the end),
// and which of them are changed.
func (h *File) Read(off int64, n int) ([]byte, []bool, error) {
	if off >= h.Size || n <= 0 {
		return nil, nil, nil
	}
	n = int(min(int64(n), h.Size-off))
	if off < h.cacheAt || off+int64(n) > h.cacheAt+int64(len(h.cache)) {
		at := max(0, off-32<<10)
		size := int(min(h.Size-at, int64(n)+64<<10))
		buf := make([]byte, size)
		m, err := h.f.ReadAt(buf, at)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, nil, err
		}
		h.cache, h.cacheAt = buf[:m], at
		if int64(m) < off-at+int64(n) { // shorter on disk now
			n = max(0, int(at+int64(m)-off))
		}
	}
	out := make([]byte, n)
	copy(out, h.cache[off-h.cacheAt:])
	mark := make([]bool, n)
	for i := range out {
		if b, ok := h.changes[off+int64(i)]; ok {
			out[i], mark[i] = b, true
		}
	}
	return out, mark, nil
}

func (h *File) byteAt(off int64) (byte, error) {
	b, _, err := h.Read(off, 1)
	if err != nil {
		return 0, err
	}
	if len(b) == 0 {
		return 0, io.EOF
	}
	return b[0], nil
}

// Set changes the byte at off (one step to undo).
func (h *File) Set(off int64, b byte) error {
	if off < 0 || off >= h.Size {
		return io.EOF
	}
	cur, err := h.byteAt(off)
	if err != nil {
		return err
	}
	if cur == b {
		return nil
	}
	prev, had := h.changes[off]
	h.undo = append(h.undo, edit{off: off, old: cur, new: b, had: had, prev: prev})
	h.redo = nil
	h.put(off, b)
	return nil
}

// put records b at off, forgetting the change when b is what is on disk.
func (h *File) put(off int64, b byte) {
	if off >= h.cacheAt && off < h.cacheAt+int64(len(h.cache)) && h.cache[off-h.cacheAt] == b {
		delete(h.changes, off)
		return
	}
	h.changes[off] = b
}

// Undo takes back the last change; it gives where it was.
func (h *File) Undo() (int64, bool) {
	if len(h.undo) == 0 {
		return 0, false
	}
	e := h.undo[len(h.undo)-1]
	h.undo = h.undo[:len(h.undo)-1]
	h.redo = append(h.redo, e)
	h.byteAt(e.off) // the disk byte in the cache
	if e.had {
		h.changes[e.off] = e.prev
	} else {
		delete(h.changes, e.off)
	}
	return e.off, true
}

// Redo does again what Undo took back.
func (h *File) Redo() (int64, bool) {
	if len(h.redo) == 0 {
		return 0, false
	}
	e := h.redo[len(h.redo)-1]
	h.redo = h.redo[:len(h.redo)-1]
	h.undo = append(h.undo, e)
	h.byteAt(e.off)
	h.put(e.off, e.new)
	return e.off, true
}

// Changed is the number of bytes changed and not saved.
func (h *File) Changed() int { return len(h.changes) }

// Save writes the changed bytes into the file, unless it changed on disk
// since it was opened (ErrChanged).
func (h *File) Save() error {
	if len(h.changes) == 0 {
		return nil
	}
	st, err := os.Stat(h.Path)
	if err != nil {
		return err
	}
	if st.Size() != h.Size || !st.ModTime().Equal(h.mod) {
		return ErrChanged
	}
	w, err := os.OpenFile(h.Path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	offs := make([]int64, 0, len(h.changes))
	for o := range h.changes {
		offs = append(offs, o)
	}
	sort.Slice(offs, func(i, j int) bool { return offs[i] < offs[j] })
	for i := 0; i < len(offs); {
		j := i + 1
		for j < len(offs) && offs[j] == offs[j-1]+1 {
			j++
		}
		run := make([]byte, j-i)
		for k := range run {
			run[k] = h.changes[offs[i+k]]
		}
		if _, err := w.WriteAt(run, offs[i]); err != nil {
			w.Close()
			return err
		}
		i = j
	}
	if err := w.Sync(); err != nil {
		w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if st, err := os.Stat(h.Path); err == nil {
		h.mod = st.ModTime()
	}
	h.changes = map[int64]byte{}
	h.undo, h.redo = nil, nil
	h.cache = nil
	return nil
}

// Pattern reads what to look for: hex bytes ("de ad be ef", "DEADBEEF",
// "0x7f 45") when hexOnly or when the text is only that, else the text
// as UTF-8.
func Pattern(s string, hexOnly bool) ([]byte, error) {
	t := strings.NewReplacer(" ", "", "0x", "", "0X", "", ",", "").Replace(strings.TrimSpace(s))
	if b, err := hex.DecodeString(t); err == nil && len(b) > 0 && (hexOnly || len(strings.Fields(s)) > 1 || strings.HasPrefix(strings.TrimSpace(s), "0x")) {
		return b, nil
	} else if hexOnly {
		return nil, errors.New(Tr("not hex bytes: use pairs of 0-9 a-f, as de ad be ef"))
	}
	if s == "" {
		return nil, errors.New(Tr("nothing to look for"))
	}
	return []byte(s), nil
}

// Find looks for pat from off on (back from off when back), the changed
// bytes counted, and gives where it starts, or -1.
func (h *File) Find(ctx context.Context, pat []byte, off int64, back bool) (int64, error) {
	if len(pat) == 0 {
		return -1, nil
	}
	const chunk = 1 << 20
	over := int64(len(pat) - 1)
	if !back {
		for at := max(0, off); at < h.Size; at += chunk {
			if ctx.Err() != nil {
				return -1, ctx.Err()
			}
			b, _, err := h.Read(at, int(min(chunk+over, h.Size-at)))
			if err != nil {
				return -1, err
			}
			if i := bytes.Index(b, pat); i >= 0 {
				return at + int64(i), nil
			}
		}
		return -1, nil
	}
	end := min(off, h.Size) // the match must start before off
	for end > 0 {
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
		at := max(0, end-chunk)
		b, _, err := h.Read(at, int(min(end-at+over, h.Size-at)))
		if err != nil {
			return -1, err
		}
		if i := bytes.LastIndex(b, pat); i >= 0 && at+int64(i) < end {
			return at + int64(i), nil
		}
		end = at
	}
	return -1, nil
}

// ParseOffset reads where to go: decimal ("1024"), hex ("0x400", "400h"),
// or relative to the end ("-16"); size bounds it.
func ParseOffset(s string, size int64) (int64, error) {
	s = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, "_", "")))
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var v int64
	var err error
	switch {
	case strings.HasPrefix(s, "0x"):
		_, err = fmt.Sscanf(s[2:], "%x", &v)
	case strings.HasSuffix(s, "h"):
		_, err = fmt.Sscanf(s[:len(s)-1], "%x", &v)
	default:
		_, err = fmt.Sscanf(s, "%d", &v)
		if err == nil && fmt.Sprint(v) != s {
			err = errors.New("")
		}
	}
	if err != nil || s == "" {
		return 0, errors.New(Tr("not an offset: write 1024, 0x400 or -16 (from the end)"))
	}
	if neg {
		v = size - v
	}
	return max(0, min(v, max(0, size-1))), nil
}
