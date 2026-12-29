// Package photodesc keeps what a local model that sees pictures wrote
// about each picture below a folder, and finds pictures by the words of
// those descriptions ("a cat on a sofa", "море на закате"). Describing is
// slow (seconds a picture), so it is done once, kept on disk as it goes,
// and taken up again where it stopped; only new or changed pictures are
// described again.
package photodesc

import (
	"crypto/sha1"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"twinfm/internal/ftindex"
	"twinfm/internal/pics"
	"twinfm/internal/semindex"
)

const version = 1

// Desc is one picture's description.
type Desc struct {
	Size  int64
	Mod   time.Time
	Model string
	Text  string
}

// Index is the descriptions of the pictures below Root.
type Index struct {
	Root    string
	Version int
	Items   map[string]Desc // by the path below Root, with "/"

	path string
	mu   sync.RWMutex
}

// Open reads the descriptions of root kept in cacheDir.
func Open(cacheDir, root string) *Index {
	sum := sha1.Sum([]byte(root))
	ix := &Index{Root: root, Items: map[string]Desc{}, path: filepath.Join(cacheDir, hex.EncodeToString(sum[:8])+".gob")}
	if f, err := os.Open(ix.path); err == nil {
		var saved Index
		if gob.NewDecoder(f).Decode(&saved) == nil && saved.Version == version && saved.Root == root && saved.Items != nil {
			ix.Items = saved.Items
		}
		f.Close()
	}
	return ix
}

// Save writes the descriptions (whole, or not at all).
func (ix *Index) Save() error {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	if err := os.MkdirAll(filepath.Dir(ix.path), 0o700); err != nil {
		return err
	}
	tmp := ix.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	ix.Version = version
	if err := gob.NewEncoder(f).Encode(ix); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, ix.path)
}

// Remove deletes the kept descriptions.
func (ix *Index) Remove() error {
	err := os.Remove(ix.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Len is the number of pictures described.
func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.Items)
}

// Set keeps a picture's description.
func (ix *Index) Set(rel string, d Desc) {
	ix.mu.Lock()
	ix.Items[rel] = d
	ix.mu.Unlock()
}

// Pending lists the pictures below Root to describe (new or changed, the
// newest first: those are looked for most), and forgets those gone; total
// is all the pictures.
func (ix *Index) Pending() (todo []string, total int, err error) {
	type pic struct {
		rel string
		mod time.Time
	}
	var all []pic
	seen := map[string]bool{}
	ix.mu.RLock()
	items := ix.Items
	ix.mu.RUnlock()
	err = filepath.WalkDir(ix.Root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != ix.Root && semindex.SkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !pics.IsPicture(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() < 10<<10 { // icons and the like: under 10 KB
			return nil
		}
		rel, _ := filepath.Rel(ix.Root, p)
		rel = filepath.ToSlash(rel)
		seen[rel] = true
		total++
		if o, ok := items[rel]; !ok || o.Size != info.Size() || !o.Mod.Equal(info.ModTime()) {
			all = append(all, pic{rel, info.ModTime()})
		}
		return nil
	})
	ix.mu.Lock()
	for rel := range ix.Items {
		if !seen[rel] {
			delete(ix.Items, rel)
		}
	}
	ix.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return all[i].mod.After(all[j].mod) })
	for _, p := range all {
		todo = append(todo, p.rel)
	}
	return todo, total, err
}

// Stem cuts a word to its start, so that the word in another form is
// found: one letter off a word of four ("моря" finds "морем"), two off a
// longer one, four kept at least ("космос" finds "космический", "flowers"
// "flower"). A rough cut, not a dictionary: "морской" does not find
// "морем".
func Stem(w string) string {
	r := []rune(w)
	switch {
	case len(r) < 4:
		return w
	case len(r) == 4:
		return string(r[:3])
	}
	return string(r[:max(4, len(r)-2)])
}

// Matches says whether a word of a description is the stem's word: it
// begins so, and a stem of three letters or fewer has at most two more
// ("кот" finds "кота", "котом", not "которым").
func Matches(word, stem string) bool {
	if !strings.HasPrefix(word, stem) {
		return false
	}
	n := len([]rune(stem))
	return n > 3 || len([]rune(word))-n <= 2
}

// Hit is a picture found.
type Hit struct {
	Rel   string
	Path  string
	Text  string
	Found int // words of the question found
}

// Search finds the pictures whose description (or name) has the
// question's words (words of three letters or more; a word also finds
// longer ones it begins). Those with all the words come first; when none
// has them all, those with most of them.
func (ix *Index) Search(q, sub string) (hits []Hit, all bool) {
	var words []string
	for _, w := range ftindex.Words(q) {
		if len([]rune(w)) >= 3 {
			words = append(words, Stem(w))
		}
	}
	if len(words) == 0 {
		return nil, false
	}
	sub = strings.Trim(filepath.ToSlash(sub), "/")
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	for rel, d := range ix.Items {
		if sub != "" && !strings.HasPrefix(rel, sub+"/") {
			continue
		}
		have := ftindex.Words(d.Text + " " + strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel)))
		n := 0
		for _, w := range words {
			for _, h := range have {
				if Matches(h, w) {
					n++
					break
				}
			}
		}
		if n > 0 {
			hits = append(hits, Hit{Rel: rel, Path: filepath.Join(ix.Root, filepath.FromSlash(rel)), Text: d.Text, Found: n})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Found != hits[j].Found {
			return hits[i].Found > hits[j].Found
		}
		return hits[i].Rel < hits[j].Rel
	})
	if len(hits) > 0 && hits[0].Found == len(words) {
		k := 0
		for k < len(hits) && hits[k].Found == len(words) {
			k++
		}
		return hits[:k], true
	}
	// none has all: those with most, at least half
	var some []Hit
	for _, h := range hits {
		if h.Found*2 >= len(words) {
			some = append(some, h)
		}
	}
	return some, false
}
