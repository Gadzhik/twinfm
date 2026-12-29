// Package ftindex finds files by the words in them: the text of every
// readable file below a folder (plain text and code, office files, PDF)
// is cut into words once and kept on disk; then a question finds at once
// the files that have all its words (as written or as the start of a
// longer word), "an exact phrase", and none of the -excluded ones. An
// update reads only what is new or changed. No model, nothing sent.
package ftindex

import (
	"context"
	"crypto/sha1"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"twinfm/internal/semindex"
)

// Limits.
const (
	MaxFiles  = 200000
	MaxTokens = 50000 // different words kept of one file
	version   = 1
)

type file struct {
	Rel   string // with "/"
	Size  int64
	Mod   time.Time
	Words []uint32 // word numbers, each once
}

// Index is the words of the files below Root.
type Index struct {
	Root    string
	Updated time.Time
	Version int
	Words   []string
	Files   []file

	path   string
	mu     sync.RWMutex
	ids    map[string]uint32
	posts  [][]uint32 // word → files, in order
	capped bool
}

// Fold makes a word comparable: lower case, ё as е, accents kept.
func Fold(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "ё", "е")
}

// Words cuts text into folded words of two letters or more (a word is
// letters and digits; "_" joins, as in names in code).
func Words(text string) []string {
	var out []string
	start := -1
	flush := func(end int) {
		if start >= 0 && end-start >= 2 {
			w := text[start:end]
			if len([]rune(w)) >= 2 && len(w) <= 64 {
				out = append(out, Fold(w))
			}
		}
		start = -1
	}
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			if start < 0 {
				start = i
			}
		} else {
			flush(i)
		}
	}
	flush(len(text))
	return out
}

// Open reads the index of root kept in cacheDir, or starts an empty one.
func Open(cacheDir, root string) *Index {
	sum := sha1.Sum([]byte(root))
	ix := &Index{Root: root, path: filepath.Join(cacheDir, hex.EncodeToString(sum[:8])+".gob")}
	if f, err := os.Open(ix.path); err == nil {
		var saved Index
		if gob.NewDecoder(f).Decode(&saved) == nil && saved.Version == version && saved.Root == root {
			ix.Words, ix.Files, ix.Updated = saved.Words, saved.Files, saved.Updated
		}
		f.Close()
	}
	ix.build()
	return ix
}

// Path is where the index is kept.
func (ix *Index) Path() string { return ix.path }

// Capped: the folder has more than MaxFiles readable files; the rest are
// not in the index.
func (ix *Index) Capped() bool { return ix.capped }

// Len is the number of files indexed.
func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.Files)
}

func (ix *Index) build() {
	ix.ids = make(map[string]uint32, len(ix.Words))
	for i, w := range ix.Words {
		ix.ids[w] = uint32(i)
	}
	// counted first, so each list is made once at its size
	n := make([]uint32, len(ix.Words))
	for _, f := range ix.Files {
		for _, w := range f.Words {
			n[w]++
		}
	}
	ix.posts = make([][]uint32, len(ix.Words))
	for w, c := range n {
		ix.posts[w] = make([]uint32, 0, c)
	}
	for fi, f := range ix.Files {
		for _, w := range f.Words {
			ix.posts[w] = append(ix.posts[w], uint32(fi))
		}
	}
}

// Save writes the index to its file (whole, or not at all).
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

// Remove deletes the index's file.
func (ix *Index) Remove() error {
	err := os.Remove(ix.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Progress is told how far an update is: files read of those to read.
type Progress func(done, total int)

// Update reads the files that are new or changed since the last time and
// forgets those gone. textOf reads a PDF's text (nil: no PDFs).
func (ix *Index) Update(ctx context.Context, textOf semindex.TextOf, progress Progress) error {
	type seen struct {
		size int64
		mod  time.Time
	}
	found := map[string]seen{}
	var order []string
	capped := false
	err := filepath.WalkDir(ix.Root, func(p string, d os.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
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
		if !d.Type().IsRegular() || !semindex.Readable(d.Name(), textOf) {
			return nil
		}
		if len(order) >= MaxFiles {
			capped = true
			return filepath.SkipAll
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(ix.Root, p)
		rel = filepath.ToSlash(rel)
		found[rel] = seen{info.Size(), info.ModTime()}
		order = append(order, rel)
		return nil
	})
	if err != nil && !errors.Is(err, filepath.SkipAll) {
		return err
	}
	ix.mu.RLock()
	old := map[string]file{}
	for _, f := range ix.Files {
		old[f.Rel] = f
	}
	words := append([]string(nil), ix.Words...)
	ix.mu.RUnlock()
	var todo []string
	for _, rel := range order {
		o, ok := old[rel]
		if !ok || o.Size != found[rel].size || !o.Mod.Equal(found[rel].mod) {
			todo = append(todo, rel)
		}
	}
	ids := map[string]uint32{}
	for i, w := range words {
		ids[w] = uint32(i)
	}
	fresh := map[string]file{}
	for i, rel := range todo {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if progress != nil {
			progress(i, len(todo))
		}
		text := semindex.FileText(filepath.Join(ix.Root, filepath.FromSlash(rel)), textOf)
		ws := Words(text + " " + strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel)))
		set := map[uint32]bool{}
		var list []uint32
		for _, w := range ws {
			id, ok := ids[w]
			if !ok {
				w = strings.Clone(w) // else it keeps the file's whole text in memory
				id = uint32(len(words))
				words = append(words, w)
				ids[w] = id
			}
			if !set[id] && len(list) < MaxTokens {
				set[id] = true
				list = append(list, id)
			}
		}
		fresh[rel] = file{Rel: rel, Size: found[rel].size, Mod: found[rel].mod, Words: append([]uint32(nil), list...)}
	}
	if progress != nil {
		progress(len(todo), len(todo))
	}
	files := make([]file, 0, len(order))
	for _, rel := range order {
		if f, ok := fresh[rel]; ok {
			files = append(files, f)
		} else {
			files = append(files, old[rel])
		}
	}
	// words no file has any more are dropped, the rest numbered again
	used := make([]bool, len(words))
	for _, f := range files {
		for _, w := range f.Words {
			used[w] = true
		}
	}
	renum := make([]uint32, len(words))
	var kept []string
	for i, w := range words {
		if used[i] {
			renum[i] = uint32(len(kept))
			kept = append(kept, w)
		}
	}
	for i := range files {
		ws := make([]uint32, len(files[i].Words))
		for j, w := range files[i].Words {
			ws[j] = renum[w]
		}
		files[i].Words = ws
	}
	ix.mu.Lock()
	ix.Words, ix.Files, ix.Updated, ix.capped = kept, files, time.Now(), capped
	ix.build()
	ix.mu.Unlock()
	return nil
}

// Query is a parsed question.
type Query struct {
	Words   []string   // each must be in the file, whole or as the start of a word
	Phrases [][]string // each must be in the text in this order
	Not     []string   // none may be (whole or start)
}

// Parse reads `words "a phrase" -not`.
func Parse(q string) Query {
	var out Query
	for len(q) > 0 {
		q = strings.TrimLeft(q, " \t")
		if q == "" {
			break
		}
		neg := false
		if q[0] == '-' {
			neg, q = true, q[1:]
		}
		var part string
		if strings.HasPrefix(q, `"`) {
			end := strings.Index(q[1:], `"`)
			if end < 0 {
				part, q = q[1:], ""
			} else {
				part, q = q[1:end+1], q[end+2:]
			}
			ws := Words(part)
			switch {
			case neg:
				out.Not = append(out.Not, ws...)
			case len(ws) > 1:
				out.Phrases = append(out.Phrases, ws)
			default:
				out.Words = append(out.Words, ws...)
			}
			continue
		}
		end := strings.IndexAny(q, " \t")
		if end < 0 {
			end = len(q)
		}
		part, q = q[:end], q[end:]
		ws := Words(part)
		if neg {
			out.Not = append(out.Not, ws...)
		} else {
			out.Words = append(out.Words, ws...)
		}
	}
	return out
}

// Empty: nothing to look for.
func (q Query) Empty() bool { return len(q.Words) == 0 && len(q.Phrases) == 0 }

// All lists every word the files must have, the phrases' too.
func (q Query) All() []string {
	all := append([]string(nil), q.Words...)
	for _, p := range q.Phrases {
		all = append(all, p...)
	}
	return all
}

// Hit is a file found.
type Hit struct {
	Rel   string
	Path  string
	Mod   time.Time
	Size  int64
	Exact int // words of the question found whole, not only as a start
}

// filesWith lists the files that have w whole or as a start, and those
// with it whole.
func (ix *Index) filesWith(w string) (some, whole map[int]bool) {
	some, whole = map[int]bool{}, map[int]bool{}
	if id, ok := ix.ids[w]; ok {
		for _, f := range ix.posts[id] {
			some[int(f)], whole[int(f)] = true, true
		}
	}
	for word, id := range ix.ids {
		if len(word) > len(w) && strings.HasPrefix(word, w) {
			for _, f := range ix.posts[id] {
				some[int(f)] = true
			}
		}
	}
	return some, whole
}

// below says whether rel is in the folder sub; on Windows the letters'
// case does not count, as there a folder opened as DOCS\WORK is docs\work.
func below(rel, sub string) bool {
	if runtime.GOOS == "windows" {
		return len(rel) > len(sub) && rel[len(sub)] == '/' && strings.EqualFold(rel[:len(sub)], sub)
	}
	return strings.HasPrefix(rel, sub+"/")
}

// Search finds the files that have every word, below sub (a folder below
// Root, "" for all), the most whole words first, then the newest. The
// phrases are not checked here (see Verify): every file with their words
// is a candidate.
func (ix *Index) Search(q Query, sub string, limit int) []Hit {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	all := q.All()
	if len(all) == 0 {
		return nil
	}
	var cand map[int]bool
	exact := map[int]int{}
	for _, w := range all {
		some, whole := ix.filesWith(w)
		if cand == nil {
			cand = some
		} else {
			for f := range cand {
				if !some[f] {
					delete(cand, f)
				}
			}
		}
		for f := range whole {
			exact[f]++
		}
		if len(cand) == 0 {
			return nil
		}
	}
	for _, w := range q.Not {
		some, _ := ix.filesWith(w)
		for f := range some {
			delete(cand, f)
		}
	}
	sub = strings.Trim(filepath.ToSlash(sub), "/")
	var hits []Hit
	for f := range cand {
		r := ix.Files[f]
		if sub != "" && !below(r.Rel, sub) {
			continue
		}
		hits = append(hits, Hit{Rel: r.Rel, Path: filepath.Join(ix.Root, filepath.FromSlash(r.Rel)), Mod: r.Mod, Size: r.Size, Exact: exact[f]})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Exact != hits[j].Exact {
			return hits[i].Exact > hits[j].Exact
		}
		if !hits[i].Mod.Equal(hits[j].Mod) {
			return hits[i].Mod.After(hits[j].Mod)
		}
		return hits[i].Rel < hits[j].Rel
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// Snippet finds in text the first place of the phrases (all of them must
// be there, else ok is false) or of the first word, and gives the text
// around it on one line.
func Snippet(text string, q Query, width int) (string, bool) {
	ws := Words(text)
	at := -1 // a word index
	for _, p := range q.Phrases {
		i := findRun(ws, p)
		if i < 0 {
			return "", false
		}
		if at < 0 {
			at = i
		}
	}
	if at < 0 {
		for _, w := range q.All() {
			for i, x := range ws {
				if strings.HasPrefix(x, w) {
					at = i
					break
				}
			}
			if at >= 0 {
				break
			}
		}
	}
	line := strings.Join(strings.Fields(text), " ")
	if at < 0 {
		return cut(line, 0, width), true
	}
	// the at-th word in the line
	rs := []rune(line)
	n, pos := 0, 0
	inWord := false
	for i, r := range rs {
		w := unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
		if w && !inWord {
			if n == at {
				pos = i
				break
			}
			n++
		}
		inWord = w
	}
	return cut(line, max(0, pos-width/3), width), true
}

// findRun finds the words of p one after another in ws (each a whole
// word but the last, which may be a start).
func findRun(ws, p []string) int {
	for i := 0; i+len(p) <= len(ws); i++ {
		ok := true
		for j, w := range p {
			if j < len(p)-1 && ws[i+j] != w || j == len(p)-1 && !strings.HasPrefix(ws[i+j], w) {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

func cut(line string, from, width int) string {
	rs := []rune(line)
	if from > len(rs) {
		from = len(rs)
	}
	end := min(len(rs), from+width)
	s := string(rs[from:end])
	if from > 0 {
		s = "…" + s
	}
	if end < len(rs) {
		s += "…"
	}
	return s
}
