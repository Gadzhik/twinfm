// Package integrity watches a folder for changes, as AIDE or Tripwire:
// a baseline records each file's hash, size, mode, owner and link
// target; a later check lists what was added, removed or changed.
//
// A baseline kept where the user can write can be rewritten by whatever
// runs as the user too; its own hash (Sum) is shown, to be noted
// elsewhere and compared.
package integrity

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Item is what is recorded of one path.
type Item struct {
	Kind   string      `json:"k"`           // "f" file, "d" folder, "l" link, "o" other (device, socket…)
	Size   int64       `json:"s,omitempty"` // files
	Mode   fs.FileMode `json:"m"`
	Mod    time.Time   `json:"t"`
	UID    int         `json:"u"` // -1 where there are none (Windows)
	GID    int         `json:"g"`
	Hash   string      `json:"h,omitempty"`  // sha256 of a file's contents
	Link   string      `json:"ln,omitempty"` // a link's target
	NoRead bool        `json:"nr,omitempty"` // could not be read: only its metadata is known
}

// Baseline is a folder's recorded state.
type Baseline struct {
	Root  string          `json:"root"` // OS path
	Taken time.Time       `json:"taken"`
	Items map[string]Item `json:"items"` // by path relative to Root, slash-separated
	Daily bool            `json:"daily"` // checked by itself once a day
	// Checked is when it was last compared with the folder
	Checked time.Time `json:"checked,omitempty"`
}

// Progress is told what is being read.
type Progress func(files int, path string)

// Scan records root's present state. Links are recorded, not followed;
// files that cannot be read are recorded by their metadata (NoRead).
func Scan(ctx context.Context, root string, skip func(rel string) bool, pr Progress) (*Baseline, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", root)
	}
	b := &Baseline{Root: root, Taken: time.Now(), Items: map[string]Item{}}
	n := 0
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if skip != nil && skip(rel) {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if werr != nil {
			// a folder that cannot be listed: recorded as unreadable
			if info, err := os.Lstat(p); err == nil {
				it := itemOf(info)
				it.NoRead = true
				b.Items[rel] = it
			}
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil // gone meanwhile
		}
		it := itemOf(info)
		switch it.Kind {
		case "l":
			it.Link, _ = os.Readlink(p)
		case "f":
			n++
			if pr != nil && n%50 == 1 {
				pr(n, rel)
			}
			h, err := hashFile(ctx, p)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				it.NoRead = true
			} else {
				it.Hash = h
			}
		}
		b.Items[rel] = it
		return nil
	})
	if err != nil {
		return nil, err
	}
	return b, nil
}

func itemOf(info fs.FileInfo) Item {
	it := Item{Mode: info.Mode(), Mod: info.ModTime()}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		it.Kind = "l"
	case info.IsDir():
		it.Kind = "d"
	case info.Mode().IsRegular():
		it.Kind, it.Size = "f", info.Size()
	default:
		it.Kind = "o"
	}
	it.UID, it.GID = owner(info)
	return it
}

func hashFile(ctx context.Context, p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// What a change is.
const (
	Added    = "added"
	Removed  = "removed"
	Content  = "content"  // a file's contents differ
	Type     = "type"     // a file became a folder, a link…
	Link     = "link"     // a link points elsewhere
	Perms    = "perms"    // mode changed (permissions, setuid…)
	Owner    = "owner"    // owner or group changed
	Readable = "readable" // could be read before and not now, or the other way
)

// Change is one difference.
type Change struct {
	Path     string
	What     []string // of the constants above
	Old, New Item
}

// Has tells whether c includes what.
func (c Change) Has(what string) bool {
	for _, w := range c.What {
		if w == what {
			return true
		}
	}
	return false
}

// Compare lists how now differs from old, by path. A file whose time
// alone changed (touched, same contents) is not a change.
func Compare(old, now *Baseline) []Change {
	var out []Change
	for p, o := range old.Items {
		n, ok := now.Items[p]
		if !ok {
			out = append(out, Change{Path: p, What: []string{Removed}, Old: o})
			continue
		}
		var what []string
		switch {
		case o.Kind != n.Kind:
			what = append(what, Type)
		case o.Kind == "l" && o.Link != n.Link:
			what = append(what, Link)
		case o.Kind == "f" && !o.NoRead && !n.NoRead && (o.Hash != n.Hash || o.Size != n.Size):
			what = append(what, Content)
		case o.Kind == "f" && (o.NoRead || n.NoRead) && (o.Size != n.Size || !o.Mod.Equal(n.Mod)):
			// unreadable: its size and time are all there is to go by
			what = append(what, Content)
		}
		if o.NoRead != n.NoRead {
			what = append(what, Readable)
		}
		if o.Kind == n.Kind && o.Kind != "l" && o.Mode != n.Mode {
			what = append(what, Perms)
		}
		if o.UID != n.UID || o.GID != n.GID {
			what = append(what, Owner)
		}
		if len(what) > 0 {
			out = append(out, Change{Path: p, What: what, Old: o, New: n})
		}
	}
	for p, n := range now.Items {
		if _, ok := old.Items[p]; !ok {
			out = append(out, Change{Path: p, What: []string{Added}, New: n})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Counts sums a baseline up.
func (b *Baseline) Counts() (files, folders, unreadable int) {
	for _, it := range b.Items {
		switch it.Kind {
		case "f":
			files++
		case "d":
			folders++
		}
		if it.NoRead {
			unreadable++
		}
	}
	return
}

// ---- storage

// Store keeps baselines in a folder, one gzipped JSON file per watched
// folder.
type Store struct{ Dir string }

func (s Store) file(root string) string {
	h := sha256.Sum256([]byte(root))
	return filepath.Join(s.Dir, hex.EncodeToString(h[:8])+".json.gz")
}

// Save writes b, through a temporary file.
func (s Store) Save(b *Baseline) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".baseline-*")
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(tmp)
	err = json.NewEncoder(zw).Encode(b)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), s.file(b.Root))
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// ErrNone: no baseline for that folder.
var ErrNone = errors.New("no baseline")

// Load reads root's baseline.
func (s Store) Load(root string) (*Baseline, error) {
	return s.read(s.file(root))
}

func (s Store) read(p string) (*Baseline, error) {
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNone
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	var b Baseline
	if err := json.NewDecoder(zr).Decode(&b); err != nil {
		return nil, err
	}
	if b.Items == nil {
		b.Items = map[string]Item{}
	}
	return &b, nil
}

// Sum is the hash of root's stored baseline, to note down elsewhere: if
// it changes without a new snapshot, the baseline was rewritten. It covers
// the folder, when the snapshot was taken and what it holds, not when it
// was last checked or whether it is checked daily: those change with use.
func (s Store) Sum(root string) (string, error) {
	b, err := s.Load(root)
	if err != nil {
		return "", err
	}
	// encoding/json writes a map's keys sorted: the same snapshot gives
	// the same bytes
	data, err := json.Marshal(struct {
		Root  string          `json:"root"`
		Taken time.Time       `json:"taken"`
		Items map[string]Item `json:"items"`
	}{b.Root, b.Taken.UTC(), b.Items})
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:]), nil
}

// Remove forgets root's baseline.
func (s Store) Remove(root string) error {
	err := os.Remove(s.file(root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// All lists the stored baselines' folders.
func (s Store) All() []*Baseline {
	ms, _ := filepath.Glob(filepath.Join(s.Dir, "*.json.gz"))
	var out []*Baseline
	for _, m := range ms {
		if b, err := s.read(m); err == nil && !strings.HasPrefix(filepath.Base(m), ".") {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Root < out[j].Root })
	return out
}
