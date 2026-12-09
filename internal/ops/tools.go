package ops

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"path"
	"regexp"
	"strings"
	"time"

	"twinfm/internal/vfs"
)

// Delete removes items recursively, reporting progress.
func Delete(ctx context.Context, f vfs.FS, items []Item, p *Progress) error {
	if p != nil {
		p.Start()
		_, tf := Measure(ctx, f, items)
		p.TotalFiles.Store(tf)
	}
	for _, it := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p != nil {
			p.SetCurrent(it.Path)
		}
		if err := removeTree(ctx, f, it.Path, it.Entry, p); err != nil {
			return err
		}
	}
	return nil
}

func removeTree(ctx context.Context, f vfs.FS, p string, e vfs.Entry, pr *Progress) error {
	if err := pr.Wait(ctx); err != nil {
		return err
	}
	if e.IsDir && !e.IsLink {
		children, err := f.List(p)
		if err != nil {
			return err
		}
		for _, c := range children {
			if err := removeTree(ctx, f, f.Join(p, c.Name), c, pr); err != nil {
				return err
			}
		}
	} else if pr != nil {
		pr.DoneFiles.Add(1)
	}
	return f.Remove(p)
}

// DirSize returns the total size and number of files/dirs under p.
func DirSize(ctx context.Context, f vfs.FS, p string) (size, files, dirs int64, err error) {
	err = vfs.Walk(f, p, func(_ string, e vfs.Entry) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e.IsDir {
			dirs++
		} else {
			files++
			size += e.Size
		}
		return nil
	})
	return
}

// Hashes computes MD5, SHA-1 and SHA-256 of a file.
func Hashes(ctx context.Context, f vfs.FS, p string) (map[string]string, error) {
	r, err := f.Open(p)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	hs := map[string]hash.Hash{"MD5": md5.New(), "SHA-1": sha1.New(), "SHA-256": sha256.New()}
	w := io.MultiWriter(hs["MD5"], hs["SHA-1"], hs["SHA-256"])
	if _, err := io.Copy(w, ctxReader{ctx, r, &Progress{}}); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for k, h := range hs {
		out[k] = hex.EncodeToString(h.Sum(nil))
	}
	return out, nil
}

// Pack writes items into a new archive (zip or tar.gz chosen by extension).
func Pack(ctx context.Context, src vfs.FS, items []Item, dst vfs.FS, archivePath string, p *Progress) error {
	if p == nil {
		p = &Progress{}
	}
	p.Start()
	tb, tf := Measure(ctx, src, items)
	p.TotalBytes.Store(tb)
	p.TotalFiles.Store(tf)
	out, err := dst.Create(archivePath)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(out, 1<<20)
	lower := strings.ToLower(archivePath)
	isZip := strings.HasSuffix(lower, ".zip")

	var zw *zip.Writer
	var tw *tar.Writer
	var gz *gzip.Writer
	if isZip {
		zw = zip.NewWriter(bw)
	} else {
		gz = gzip.NewWriter(bw)
		tw = tar.NewWriter(gz)
	}

	addFile := func(fp, name string, e vfs.Entry) error {
		p.SetCurrent(fp)
		if isZip {
			h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: e.ModTime}
			h.SetMode(e.Mode)
			if e.IsDir {
				h.Name += "/"
				h.Method = zip.Store
				_, err := zw.CreateHeader(h)
				return err
			}
			w, err := zw.CreateHeader(h)
			if err != nil {
				return err
			}
			r, err := src.Open(fp)
			if err != nil {
				return err
			}
			defer r.Close()
			_, err = io.Copy(w, ctxReader{ctx, r, p})
			p.DoneFiles.Add(1)
			return err
		}
		h := &tar.Header{Name: name, Mode: int64(e.Mode.Perm()), ModTime: e.ModTime, Size: e.Size, Typeflag: tar.TypeReg}
		if e.IsDir {
			h.Name += "/"
			h.Typeflag, h.Size = tar.TypeDir, 0
			return tw.WriteHeader(h)
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		r, err := src.Open(fp)
		if err != nil {
			return err
		}
		defer r.Close()
		_, err = io.Copy(tw, ctxReader{ctx, r, p})
		p.DoneFiles.Add(1)
		return err
	}

	for _, it := range items {
		if err = addFile(it.Path, it.Entry.Name, it.Entry); err != nil {
			break
		}
		if it.Entry.IsDir {
			err = vfs.Walk(src, it.Path, func(fp string, e vfs.Entry) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				rel := it.Entry.Name + strings.TrimPrefix(fp, it.Path)
				return addFile(fp, rel, e)
			})
			if err != nil {
				break
			}
		}
	}
	if isZip {
		if cerr := zw.Close(); err == nil {
			err = cerr
		}
	} else {
		if cerr := tw.Close(); err == nil {
			err = cerr
		}
		if cerr := gz.Close(); err == nil {
			err = cerr
		}
	}
	if ferr := bw.Flush(); err == nil {
		err = ferr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = dst.Remove(archivePath)
	}
	return err
}

// SearchQuery defines a recursive search.
type SearchQuery struct {
	Pattern    string // glob(s) separated by ';', e.g. "*.go;*.md"
	Contains   string // text to look for in file contents
	IgnoreCase bool
	MaxDepth   int // 0 = unlimited
}

// SearchResult is one match.
type SearchResult struct {
	Path  string
	Entry vfs.Entry
	Line  string // first matching line for content searches
}

// MatchGlob checks name against ';'-separated glob patterns (case-insensitive).
func MatchGlob(patterns, name string) bool {
	patterns = strings.TrimSpace(patterns)
	if patterns == "" || patterns == "*" || patterns == "*.*" {
		return true
	}
	ln := strings.ToLower(name)
	for _, pat := range strings.Split(patterns, ";") {
		pat = strings.ToLower(strings.TrimSpace(pat))
		if pat == "" {
			continue
		}
		if !strings.ContainsAny(pat, "*?[") {
			if strings.Contains(ln, pat) {
				return true
			}
			continue
		}
		if ok, _ := path.Match(pat, ln); ok {
			return true
		}
	}
	return false
}

// Search walks root sending results to out. It closes out when finished.
func Search(ctx context.Context, f vfs.FS, root string, q SearchQuery, out chan<- SearchResult) error {
	defer close(out)
	needle := []byte(q.Contains)
	if q.IgnoreCase {
		needle = bytes.ToLower(needle)
	}
	var walk func(dir string, depth int) error
	walk = func(dir string, depth int) error {
		entries, err := f.List(dir)
		if err != nil {
			return nil // skip unreadable dirs
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			p := f.Join(dir, e.Name)
			if MatchGlob(q.Pattern, e.Name) {
				if len(needle) == 0 {
					out <- SearchResult{Path: p, Entry: e}
				} else if !e.IsDir {
					if line, ok := grepFile(ctx, f, p, needle, q.IgnoreCase); ok {
						out <- SearchResult{Path: p, Entry: e, Line: line}
					}
				}
			}
			if e.IsDir && !e.IsLink && (q.MaxDepth == 0 || depth < q.MaxDepth) {
				if err := walk(p, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(root, 1)
}

func grepFile(ctx context.Context, f vfs.FS, p string, needle []byte, icase bool) (string, bool) {
	r, err := f.Open(p)
	if err != nil {
		return "", false
	}
	defer r.Close()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if ctx.Err() != nil {
			return "", false
		}
		line := sc.Bytes()
		hay := line
		if icase {
			hay = bytes.ToLower(line)
		}
		if bytes.Contains(hay, needle) {
			s := strings.TrimSpace(string(line))
			if len(s) > 200 {
				s = s[:200]
			}
			return s, true
		}
	}
	return "", false
}

// CompareState marks entries after a directory comparison.
type CompareState int

const (
	CmpSame CompareState = iota
	CmpOnlyHere
	CmpNewer
	CmpOlder
	CmpDiffSize
)

// CompareDirs compares entries of two listings by name, size and mtime.
func CompareDirs(a, b []vfs.Entry) (ma, mb map[string]CompareState) {
	ma, mb = map[string]CompareState{}, map[string]CompareState{}
	bi := map[string]vfs.Entry{}
	for _, e := range b {
		bi[e.Name] = e
	}
	ai := map[string]bool{}
	for _, e := range a {
		ai[e.Name] = true
		o, ok := bi[e.Name]
		if !ok {
			ma[e.Name] = CmpOnlyHere
			continue
		}
		if e.IsDir || o.IsDir {
			continue
		}
		dt := e.ModTime.Sub(o.ModTime)
		switch {
		case dt > 2*time.Second:
			ma[e.Name], mb[e.Name] = CmpNewer, CmpOlder
		case dt < -2*time.Second:
			ma[e.Name], mb[e.Name] = CmpOlder, CmpNewer
		case e.Size != o.Size:
			ma[e.Name], mb[e.Name] = CmpDiffSize, CmpDiffSize
		}
	}
	for _, e := range b {
		if !ai[e.Name] {
			mb[e.Name] = CmpOnlyHere
		}
	}
	return
}

// RenameRule describes a batch rename.
type RenameRule struct {
	Mask         string // e.g. "[N]_[C].[E]"; [N]=name, [E]=ext, [C]=counter, [D]=date YYYYMMDD
	Find         string
	Replace      string
	Regex        bool
	Case         int // 0 keep, 1 lower, 2 upper, 3 title
	CounterStart int
	CounterStep  int
	CounterWidth int
}

// ApplyRename returns the new names for the given entries.
func ApplyRename(rule RenameRule, es []vfs.Entry) ([]string, error) {
	var re *regexp.Regexp
	if rule.Regex && rule.Find != "" {
		var err error
		if re, err = regexp.Compile(rule.Find); err != nil {
			return nil, err
		}
	}
	step := rule.CounterStep
	if step == 0 {
		step = 1
	}
	mask := rule.Mask
	if mask == "" {
		mask = "[N].[E]"
	}
	out := make([]string, len(es))
	for i, e := range es {
		name, ext := e.Name, ""
		if !e.IsDir {
			if j := strings.LastIndex(e.Name, "."); j > 0 {
				name, ext = e.Name[:j], e.Name[j+1:]
			}
		}
		cnt := fmt.Sprintf("%0*d", rule.CounterWidth, rule.CounterStart+i*step)
		n := mask
		n = strings.ReplaceAll(n, "[N]", name)
		n = strings.ReplaceAll(n, "[E]", ext)
		n = strings.ReplaceAll(n, "[C]", cnt)
		n = strings.ReplaceAll(n, "[D]", e.ModTime.Format("20060102"))
		if ext == "" {
			n = strings.TrimSuffix(n, ".")
		}
		if rule.Find != "" {
			if re != nil {
				n = re.ReplaceAllString(n, rule.Replace)
			} else {
				n = strings.ReplaceAll(n, rule.Find, rule.Replace)
			}
		}
		switch rule.Case {
		case 1:
			n = strings.ToLower(n)
		case 2:
			n = strings.ToUpper(n)
		case 3:
			words := strings.Fields(strings.ToLower(n))
			for k, w := range words {
				r := []rune(w)
				words[k] = strings.ToUpper(string(r[:1])) + string(r[1:])
			}
			n = strings.Join(words, " ")
		}
		out[i] = n
	}
	return out, nil
}
