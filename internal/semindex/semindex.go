// Package semindex finds files by meaning: their text (and names) cut
// into chunks, turned into vectors by an embedding model, kept on disk per
// folder and model, and compared with the vector of a question.
package semindex

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits.
const (
	ChunkSize  = 1200    // characters of a chunk
	MaxChunks  = 24      // chunks of one file
	MaxFiles   = 5000    // files of one index
	MaxRead    = 2 << 20 // bytes read of a text file
	batchSize  = 32
	snippetLen = 220
)

// Embedder turns texts into vectors.
type Embedder func(ctx context.Context, texts []string) ([][]float32, error)

// TextOf extracts text from a file kinds the package does not read itself
// (PDF); "" when it cannot.
type TextOf func(path string) string

// Chunk is a piece of a file with its vector.
type Chunk struct {
	Snippet string
	Vec     []float32
}

// File is a file of the index.
type File struct {
	Size    int64
	ModTime time.Time
	Chunks  []Chunk
}

// Index is the index of one folder for one model.
type Index struct {
	Root  string
	Model string
	Files map[string]*File // by path relative to Root, with "/"
	path  string
	// capped: the last Update stopped at MaxFiles readable files
	capped bool
}

// Capped tells whether the last Update stopped at MaxFiles readable
// files, leaving the rest of the folder out.
func (ix *Index) Capped() bool { return ix.capped }

// Hit is a search result.
type Hit struct {
	Rel     string
	Score   float32
	Snippet string
}

// Open loads the folder's index for the model from cacheDir, or starts an
// empty one.
func Open(cacheDir, root, model string) *Index {
	sum := sha1.Sum([]byte(root + "\x00" + model))
	ix := &Index{Root: root, Model: model, Files: map[string]*File{},
		path: filepath.Join(cacheDir, "semindex", hex.EncodeToString(sum[:])+".gob")}
	if f, err := os.Open(ix.path); err == nil {
		var saved Index
		if gob.NewDecoder(f).Decode(&saved) == nil && saved.Root == root && saved.Model == model && saved.Files != nil {
			ix.Files = saved.Files
		}
		f.Close()
	}
	return ix
}

// Save writes the index to its cache file.
func (ix *Index) Save() error {
	if err := os.MkdirAll(filepath.Dir(ix.path), 0o755); err != nil {
		return err
	}
	tmp := ix.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := gob.NewEncoder(f).Encode(ix); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, ix.path)
}

// SkipDir tells folders not worth indexing.
func SkipDir(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch strings.ToLower(name) {
	case "node_modules", "vendor", "__pycache__", "target", "bin", "obj", "dist", "build", "$recycle.bin", "system volume information":
		return true
	}
	return false
}

// Progress is told how far indexing is.
type Progress func(done, total int)

// Update indexes the files that are new or changed since the last time
// and forgets the ones that are gone. docPrefix is put before each text
// (some models want "search_document: ").
func (ix *Index) Update(ctx context.Context, embed Embedder, textOf TextOf, docPrefix string, progress Progress) error {
	type job struct {
		rel  string
		info os.FileInfo
	}
	var jobs []job
	seen := map[string]bool{}
	type found struct {
		rel string
		d   os.DirEntry
	}
	var withText, byName []found
	ix.capped = false
	// network folders and the trash are left out, unless the search
	// starts inside one (then they are above the root, never met)
	skipPath := networkMounts()
	if skipPath == nil {
		skipPath = map[string]bool{}
	}
	for t := range trashDirs() {
		skipPath[t] = true
	}
	err := filepath.WalkDir(ix.Root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable: skipped
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if p != ix.Root && (SkipDir(d.Name()) || skipPath[p]) {
				return filepath.SkipDir
			}
			return nil
		}
		// files with text are taken first, those indexed by their name
		// only (photos, programs) fill what is left: 5000 photos took
		// the whole limit, and a contract after them was never indexed
		rel, _ := filepath.Rel(ix.Root, p)
		rel = filepath.ToSlash(rel)
		if Readable(d.Name(), textOf) {
			if len(withText) >= MaxFiles {
				ix.capped = true
				return filepath.SkipAll
			}
			withText = append(withText, found{rel, d})
		} else if len(byName) < MaxFiles {
			byName = append(byName, found{rel, d})
		} else {
			ix.capped = true
		}
		return nil
	})
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if room := MaxFiles - len(withText); len(byName) > room {
		byName = byName[:room]
		ix.capped = true
	}
	for _, f := range append(withText, byName...) {
		seen[f.rel] = true
		info, err := f.d.Info()
		if err != nil {
			continue
		}
		if old, ok := ix.Files[f.rel]; ok && old.Size == info.Size() && old.ModTime.Equal(info.ModTime()) {
			continue
		}
		jobs = append(jobs, job{f.rel, info})
	}
	for rel := range ix.Files {
		if !seen[rel] {
			delete(ix.Files, rel)
		}
	}
	if progress != nil {
		progress(0, len(jobs))
	}
	// texts of several files go in one request
	type pending struct {
		rel   string
		info  os.FileInfo
		texts []string
	}
	var batch []pending
	n := 0
	flush := func() error {
		var texts []string
		for _, p := range batch {
			for _, t := range p.texts {
				texts = append(texts, docPrefix+t)
			}
		}
		if len(texts) == 0 {
			return nil
		}
		vecs, err := embed(ctx, texts)
		if err != nil {
			return err
		}
		i := 0
		for _, p := range batch {
			f := &File{Size: p.info.Size(), ModTime: p.info.ModTime()}
			for _, t := range p.texts {
				f.Chunks = append(f.Chunks, Chunk{Snippet: snippet(t), Vec: normalize(vecs[i])})
				i++
			}
			ix.Files[p.rel] = f
		}
		batch = batch[:0]
		return nil
	}
	inBatch := 0
	for _, j := range jobs {
		if ctx.Err() != nil {
			break
		}
		texts := Chunks(j.rel, FileText(filepath.Join(ix.Root, filepath.FromSlash(j.rel)), textOf))
		batch = append(batch, pending{j.rel, j.info, texts})
		inBatch += len(texts)
		n++
		if inBatch >= batchSize {
			if err := flush(); err != nil {
				return err
			}
			inBatch = 0
			if progress != nil {
				progress(n, len(jobs))
			}
		}
	}
	if ctx.Err() == nil {
		if err := flush(); err != nil {
			return err
		}
	}
	if progress != nil {
		progress(n, len(jobs))
	}
	if err := ix.Save(); err != nil {
		return err
	}
	return ctx.Err()
}

// Search returns the files closest in meaning to the query vector, best
// first, one hit (its best chunk) per file.
func (ix *Index) Search(q []float32, limit int) []Hit {
	q = normalize(q)
	var hits []Hit
	for rel, f := range ix.Files {
		best, snip := float32(-2), ""
		for _, c := range f.Chunks {
			if s := dot(q, c.Vec); s > best {
				best, snip = s, c.Snippet
			}
		}
		if snip != "" || best > -2 {
			hits = append(hits, Hit{Rel: rel, Score: best, Snippet: snip})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Rel < hits[j].Rel
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// Chunks cuts a file's text into pieces, each starting with the file's
// path so that names count too; a file without text is its name only.
func Chunks(rel, text string) []string {
	head := "File: " + rel + "\n"
	text = strings.TrimSpace(text)
	if text == "" {
		return []string{head}
	}
	var out []string
	r := []rune(text)
	for i := 0; i < len(r) && len(out) < MaxChunks; i += ChunkSize {
		end := min(i+ChunkSize, len(r))
		out = append(out, head+string(r[i:end]))
	}
	return out
}

var textExts = map[string]bool{
	".txt": true, ".md": true, ".markdown": true, ".rst": true, ".org": true, ".csv": true, ".tsv": true, ".log": true,
	".json": true, ".yaml": true, ".yml": true, ".toml": true, ".ini": true, ".cfg": true, ".conf": true, ".xml": true,
	".html": true, ".htm": true, ".go": true, ".py": true, ".js": true, ".ts": true, ".tsx": true, ".jsx": true,
	".java": true, ".kt": true, ".c": true, ".h": true, ".cpp": true, ".hpp": true, ".cs": true, ".rs": true,
	".rb": true, ".php": true, ".sh": true, ".ps1": true, ".bat": true, ".cmd": true, ".sql": true, ".lua": true,
	".swift": true, ".dart": true, ".vue": true, ".css": true, ".scss": true, ".tex": true, ".srt": true,
}

var tagRe = regexp.MustCompile(`<[^>]+>`)

// Readable tells whether FileText reads a file of this name.
func Readable(name string, textOf TextOf) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return textExts[ext] || officeParts[ext] != nil || ext == ".pdf" && textOf != nil
}

// officeParts: the members of an office file (a zip) its text is in;
// a name ending in "*" stands for all of them in order (slides).
var officeParts = map[string][]string{
	".docx": {"word/document.xml"},
	".xlsx": {"xl/sharedStrings.xml"},
	".pptx": {"ppt/slides/slide*"},
	".odt":  {"content.xml"},
	".ods":  {"content.xml"},
	".odp":  {"content.xml"},
}

// FileText reads the text of a file: plain text, office files, or what textOf
// gets (PDF); "" for anything else.
func FileText(path string, textOf TextOf) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch {
	case textExts[ext]:
		f, err := os.Open(path)
		if err != nil {
			return ""
		}
		defer f.Close()
		b, _ := io.ReadAll(io.LimitReader(f, MaxRead))
		if bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
			return ""
		}
		return strings.ToValidUTF8(string(b), "")
	case officeParts[ext] != nil:
		zr, err := zip.OpenReader(path)
		if err != nil {
			return ""
		}
		defer zr.Close()
		var files []*zip.File
		for _, want := range officeParts[ext] {
			for _, f := range zr.File {
				if f.Name == want || strings.HasSuffix(want, "*") && strings.HasPrefix(f.Name, strings.TrimSuffix(want, "*")) && strings.HasSuffix(f.Name, ".xml") {
					files = append(files, f)
				}
			}
		}
		sort.SliceStable(files, func(i, j int) bool { return slideNum(files[i].Name) < slideNum(files[j].Name) })
		var sb strings.Builder
		for _, f := range files {
			r, err := f.Open()
			if err != nil {
				continue
			}
			b, _ := io.ReadAll(io.LimitReader(r, 8*MaxRead))
			r.Close()
			s := strings.NewReplacer("</w:p>", "\n", "</text:p>", "\n", "</a:p>", "\n", "</si>", "\n", "</table:table-cell>", " ").Replace(string(b))
			sb.WriteString(html.UnescapeString(strings.Join(strings.Fields(tagRe.ReplaceAllString(s, " ")), " ")))
			sb.WriteByte('\n')
			if sb.Len() > 2*MaxRead {
				break
			}
		}
		return sb.String()
	case ext == ".pdf" && textOf != nil:
		return textOf(path)
	}
	return ""
}

// slideNum orders ppt/slides/slide10.xml after slide9.xml.
func slideNum(name string) int {
	n := 0
	for _, r := range strings.TrimSuffix(filepath.Base(name), ".xml") {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
		}
	}
	return n
}

func snippet(t string) string {
	if i := strings.IndexByte(t, '\n'); i >= 0 && strings.HasPrefix(t, "File: ") {
		t = t[i+1:]
	}
	t = strings.Join(strings.Fields(t), " ")
	if utf8.RuneCountInString(t) > snippetLen {
		t = string([]rune(t)[:snippetLen]) + "…"
	}
	return t
}

func normalize(v []float32) []float32 {
	var s float64
	for _, x := range v {
		s += float64(x) * float64(x)
	}
	if s == 0 {
		return v
	}
	n := float32(1 / math.Sqrt(s))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x * n
	}
	return out
}

func dot(a, b []float32) float32 {
	if len(a) != len(b) {
		return -1
	}
	var s float32
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

// Prefixes some embedding models need for documents and queries.
func Prefixes(model string) (doc, query string) {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "nomic"):
		return "search_document: ", "search_query: "
	case strings.Contains(m, "e5"):
		return "passage: ", "query: "
	}
	return "", ""
}

// Multilingual tells an embedding model that matches a query with files
// in another language (a Russian query, English files, and back). English
// models such as nomic-embed-text v1 found 1 of 8 such files, bge-m3 8 of 8
// (TestLiveLanguages).
func Multilingual(model string) bool {
	m := strings.ToLower(model)
	for _, w := range []string{"bge-m3", "multilingual", "arctic-embed2", "arctic-embed-l-v2", "nomic-embed-text-v2", "jina-embeddings-v3", "qwen3-embedding", "granite-embedding:278m", "labse", "embeddinggemma"} {
		if strings.Contains(m, w) {
			return true
		}
	}
	return false
}

// String describes the index.
func (ix *Index) String() string {
	n := 0
	for _, f := range ix.Files {
		n += len(f.Chunks)
	}
	return fmt.Sprintf("%d files, %d pieces", len(ix.Files), n)
}
