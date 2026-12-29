// Package cleanup finds what can go below a folder: empty folders, links
// to nothing, junk files other systems leave (.DS_Store, Thumbs.db, ._
// copies, editor backups~), caches that tools build again, and big files
// untouched for long. It only finds them: deleting is the caller's, and
// only what the user marks.
package cleanup

import (
	"context"
	"os"
	"path"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"twinfm/internal/vfs"
)

// Kind of a finding.
type Kind int

const (
	Empty  Kind = iota // a folder with no file anywhere in it
	Broken             // a link whose target is gone
	Junk               // .DS_Store, Thumbs.db, ._x, x~, __MACOSX
	Cache              // __pycache__, node_modules, target… (built again by tools)
	Big                // a big file not changed for long
)

// Kinds in the order they are shown.
var Kinds = []Kind{Empty, Broken, Junk, Cache, Big}

// Safe kinds are marked at once: nothing of value is in them.
func (k Kind) Safe() bool { return k == Empty || k == Broken || k == Junk }

// Item is one finding: a path below the root, its size (a folder's: all
// in it), why it is listed.
type Item struct {
	Kind  Kind
	Path  string
	Entry vfs.Entry
	Size  int64
	Why   string // the cache's tool, the big file's age
}

// Options: what a big old file is.
type Options struct {
	BigSize int64         // 0: 100 MB
	BigAge  time.Duration // 0: a year
	Now     time.Time     // 0: now
}

// Progress counts what was looked at.
type Progress struct{ Files, Dirs atomic.Int64 }

var junkNames = map[string]bool{".DS_Store": true, "Thumbs.db": true, "ehthumbs.db": true, "desktop.ini~": true, ".directory~": true}

// junk says whether a file is junk; dir is the names in its folder (an
// AppleDouble "._x" is junk only next to x, or on a stick from a Mac).
func junk(name string, siblings map[string]bool) bool {
	switch {
	case junkNames[name]:
		return true
	case strings.HasPrefix(name, "._") && len(name) > 2:
		return true
	case strings.HasSuffix(name, "~") && len(name) > 1 && !strings.HasPrefix(name, "~") && siblings[strings.TrimSuffix(name, "~")]:
		return true // an editor's backup next to the file
	}
	return false
}

// caches: a folder name and, when set, a file its parent must have so the
// folder is the tool's own (a "target" folder is a Rust build only next
// to Cargo.toml).
var caches = []struct{ name, beside, tool string }{
	{"__pycache__", "", "Python"},
	{".pytest_cache", "", "pytest"},
	{".mypy_cache", "", "mypy"},
	{".ruff_cache", "", "Ruff"},
	{".tox", "tox.ini", "tox"},
	{"node_modules", "package.json", "npm (npm install brings it back)"},
	{".next", "package.json", "Next.js"},
	{".parcel-cache", "package.json", "Parcel"},
	{"target", "Cargo.toml", "Cargo (cargo build brings it back)"},
	{".gradle", "", "Gradle"},
	{"__MACOSX", "", "macOS (left by unzipping a Mac archive)"},
}

func cacheOf(name string, siblings map[string]bool) (string, bool) {
	for _, c := range caches {
		if c.name == name && (c.beside == "" || siblings[c.beside]) {
			return c.tool, true
		}
	}
	return "", false
}

// Scan looks below root. A folder that is a cache or empty is one
// finding: what is in it is not listed again. .git folders are not
// entered.
func Scan(ctx context.Context, f vfs.FS, root string, o Options, pr *Progress) ([]Item, error) {
	if o.BigSize == 0 {
		o.BigSize = 100 << 20
	}
	if o.BigAge == 0 {
		o.BigAge = 365 * 24 * time.Hour
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	var out []Item
	lp, local := f.(vfs.LocalPather)
	// walk gives whether dir holds no file at all (only empty folders)
	var walk func(dir string, top bool) (bool, error)
	walk = func(dir string, top bool) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		pr.Dirs.Add(1)
		es, err := f.List(dir)
		if err != nil {
			if top {
				return false, err
			}
			return false, nil // unreadable: not empty as far as we know
		}
		names := map[string]bool{}
		for _, e := range es {
			names[e.Name] = true
		}
		empty := true
		var emptyKids []Item
		for _, e := range es {
			p := f.Join(dir, e.Name)
			switch {
			case e.IsLink:
				empty = false
				if local {
					if _, err := os.Stat(lp.LocalPath(p)); err != nil && os.IsNotExist(err) {
						out = append(out, Item{Kind: Broken, Path: p, Entry: e})
					}
				}
			case e.IsDir:
				if e.Name == ".git" {
					empty = false
					continue
				}
				if tool, ok := cacheOf(e.Name, names); ok {
					empty = false
					out = append(out, Item{Kind: Cache, Path: p, Entry: e, Size: size(ctx, f, p, pr), Why: tool})
					continue
				}
				kidEmpty, err := walk(p, false)
				if err != nil {
					return false, err
				}
				if kidEmpty {
					emptyKids = append(emptyKids, Item{Kind: Empty, Path: p, Entry: e})
				} else {
					empty = false
				}
			default:
				pr.Files.Add(1)
				if junk(e.Name, names) {
					out = append(out, Item{Kind: Junk, Path: p, Entry: e, Size: e.Size})
					empty = false // the junk goes first; the folder shows up next time
					continue
				}
				empty = false
				if e.Size >= o.BigSize && !e.ModTime.IsZero() && o.Now.Sub(e.ModTime) >= o.BigAge {
					out = append(out, Item{Kind: Big, Path: p, Entry: e, Size: e.Size, Why: e.ModTime.Format("2006-01-02")})
				}
			}
		}
		// an empty folder is listed once, at its top: what is below goes with it
		if !empty || top {
			out = append(out, emptyKids...)
		}
		return empty, nil
	}
	if _, err := walk(root, true); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Size != out[j].Size && (out[i].Kind == Cache || out[i].Kind == Big) {
			return out[i].Size > out[j].Size
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// size adds up all below dir.
func size(ctx context.Context, f vfs.FS, dir string, pr *Progress) int64 {
	var n int64
	es, err := f.List(dir)
	if err != nil {
		return 0
	}
	for _, e := range es {
		if ctx.Err() != nil {
			return n
		}
		switch {
		case e.IsLink:
		case e.IsDir:
			n += size(ctx, f, f.Join(dir, e.Name), pr)
		default:
			pr.Files.Add(1)
			n += e.Size
		}
	}
	return n
}

// Rel is p below root, for showing.
func Rel(root, p string) string {
	r := strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
	if r == "" {
		return path.Base(p)
	}
	return r
}
