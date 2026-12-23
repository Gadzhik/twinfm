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
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"twinfm/internal/sevenz"
	"twinfm/internal/vfs"
	"twinfm/internal/zipcrypt"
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

// PackOptions are the choices of PackWith.
type PackOptions struct {
	// Password encrypts the archive: AES-256 for zip (WinZip's format)
	// and 7z; tar.gz has no encryption and refuses one.
	Password string
}

// Pack writes items into a new archive (zip, 7z or tar.gz by extension).
func Pack(ctx context.Context, src vfs.FS, items []Item, dst vfs.FS, archivePath string, p *Progress) error {
	return PackWith(ctx, src, items, dst, archivePath, p, PackOptions{})
}

// archiveSink is one archive format being written.
type archiveSink interface {
	dir(name string, e vfs.Entry) error
	file(name string, e vfs.Entry) (io.Writer, error)
	close() error
}

type zipSink struct {
	zw       *zip.Writer
	password string
	last     io.WriteCloser // the open encrypted entry
}

func (z *zipSink) endLast() error {
	if z.last == nil {
		return nil
	}
	err := z.last.Close()
	z.last = nil
	return err
}

func (z *zipSink) dir(name string, e vfs.Entry) error {
	if err := z.endLast(); err != nil {
		return err
	}
	h := &zip.FileHeader{Name: name + "/", Method: zip.Store, Modified: e.ModTime}
	h.SetMode(e.Mode)
	_, err := z.zw.CreateHeader(h)
	return err
}

func (z *zipSink) file(name string, e vfs.Entry) (io.Writer, error) {
	if err := z.endLast(); err != nil {
		return nil, err
	}
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: e.ModTime}
	h.SetMode(e.Mode)
	if z.password == "" {
		return z.zw.CreateHeader(h)
	}
	w, err := zipcrypt.Create(z.zw, h, z.password)
	z.last = w
	return w, err
}

func (z *zipSink) close() error {
	if err := z.endLast(); err != nil {
		return err
	}
	return z.zw.Close()
}

type tarSink struct {
	tw *tar.Writer
	gz *gzip.Writer
}

func (t *tarSink) dir(name string, e vfs.Entry) error {
	return t.tw.WriteHeader(&tar.Header{Name: name + "/", Mode: int64(e.Mode.Perm()), ModTime: e.ModTime, Typeflag: tar.TypeDir})
}

func (t *tarSink) file(name string, e vfs.Entry) (io.Writer, error) {
	h := &tar.Header{Name: name, Mode: int64(e.Mode.Perm()), ModTime: e.ModTime, Size: e.Size, Typeflag: tar.TypeReg}
	return t.tw, t.tw.WriteHeader(h)
}

func (t *tarSink) close() error {
	err := t.tw.Close()
	if cerr := t.gz.Close(); err == nil {
		err = cerr
	}
	return err
}

type sevenSink struct{ w *sevenz.Writer }

func (s sevenSink) dir(name string, e vfs.Entry) error {
	return s.w.Mkdir(name, e.Mode, e.ModTime)
}

func (s sevenSink) file(name string, e vfs.Entry) (io.Writer, error) {
	return s.w.Create(name, e.Mode, e.ModTime)
}

func (s sevenSink) close() error { return s.w.Close() }

// PackWith writes items into a new archive (zip, 7z or tar.gz by
// extension), encrypted when opts has a password.
func PackWith(ctx context.Context, src vfs.FS, items []Item, dst vfs.FS, archivePath string, p *Progress, opts PackOptions) error {
	if p == nil {
		p = &Progress{}
	}
	lower := strings.ToLower(archivePath)
	is7z := strings.HasSuffix(lower, ".7z")
	isZip := strings.HasSuffix(lower, ".zip")
	if opts.Password != "" && !is7z && !isZip {
		return errors.New("only zip and 7z archives can have a password")
	}
	// never over a file that is there (an older archive, or one of the
	// files packed): Create would empty it, and a failure remove it
	if _, err := dst.Stat(archivePath); err == nil {
		return fmt.Errorf("%s already exists: %w", archivePath, fs.ErrExist)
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
	var sink archiveSink
	switch {
	case isZip:
		sink = &zipSink{zw: zip.NewWriter(bw), password: opts.Password}
	case is7z:
		w, err := sevenz.NewWriter(bw, opts.Password)
		if err != nil {
			out.Close()
			_ = dst.Remove(archivePath)
			return err
		}
		sink = sevenSink{w}
	default:
		gz := gzip.NewWriter(bw)
		sink = &tarSink{tw: tar.NewWriter(gz), gz: gz}
	}

	addFile := func(fp, name string, e vfs.Entry) error {
		p.SetCurrent(fp)
		if e.IsDir {
			return sink.dir(name, e)
		}
		w, err := sink.file(name, e)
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

	for _, it := range items {
		if err = addFile(it.Path, it.Entry.Name, it.Entry); err != nil {
			break
		}
		if it.Entry.IsDir {
			err = vfs.Walk(src, it.Path, func(fp string, e vfs.Entry) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if src.ID() == dst.ID() && vfs.SamePath(src, fp, archivePath) {
					return nil // the archive being written, inside a folder packed
				}
				rel := it.Entry.Name + strings.TrimPrefix(fp, it.Path)
				return addFile(fp, rel, e)
			})
			if err != nil {
				break
			}
		}
	}
	if cerr := sink.close(); err == nil {
		err = cerr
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
	// Binary: the text was found in a file that is not text (no line to show)
	Binary bool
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
						bin := line == binaryLine
						if bin {
							line = ""
						}
						out <- SearchResult{Path: p, Entry: e, Line: line, Binary: bin}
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
			if !looksText(line) {
				return binaryLine, true
			}
			s := strings.TrimSpace(string(line))
			if len(s) > 200 {
				s = s[:200]
				for !utf8.ValidString(s) { // not in the middle of a letter
					s = s[:len(s)-1]
				}
			}
			return s, true
		}
	}
	return "", false
}

// binaryLine stands for a match in a file that is not text.
const binaryLine = "\x00binary"

// looksText: a line a person can read (no NUL, valid UTF-8, few control
// characters).
func looksText(b []byte) bool {
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return false
	}
	ctl := 0
	for _, c := range b {
		if c < 32 && c != '\t' && c != '\r' {
			ctl++
		}
	}
	return ctl*20 < len(b)+1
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
