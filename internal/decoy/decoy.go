// Package decoy keeps decoy files: ordinary-looking documents placed among
// the user's own, which nobody should touch. Ransomware goes through
// folders and encrypts what it finds; when a decoy is changed, encrypted,
// deleted or renamed, something is at work in that folder.
package decoy

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Decoy is one decoy file and what it was made with.
type Decoy struct {
	Path string    `json:"path"`
	Size int64     `json:"size"`
	Sum  string    `json:"sha256"`
	Head string    `json:"head"` // its first bytes, hex: the kind of file
	Made time.Time `json:"made"`
}

// Kinds of decoys, by file ending.
var Kinds = []string{".docx", ".xlsx", ".pdf", ".txt"}

// Names are the default names: they sort first in a folder, where
// programs that go through folders in order begin.
var Names = map[string]string{
	".docx": "0000 Passwords and accounts.docx",
	".xlsx": "0000 Budget 2026.xlsx",
	".pdf":  "0000 Scan of passport.pdf",
	".txt":  "0000 Recovery codes.txt",
}

const note = "This file is a decoy kept by TwinFM to notice programs that change files they should not. Please leave it as it is."

// Content is the decoy's body for a kind.
func Content(kind string) ([]byte, error) {
	switch kind {
	case ".txt":
		return []byte(note + "\n"), nil
	case ".pdf":
		return pdf(), nil
	case ".docx":
		return ooxml(map[string]string{
			"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
			"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
			"word/document.xml":   `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + note + `</w:t></w:r></w:p></w:body></w:document>`,
		})
	case ".xlsx":
		return ooxml(map[string]string{
			"[Content_Types].xml":        `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`,
			"_rels/.rels":                `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
			"xl/workbook.xml":            `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`,
			"xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
			"xl/worksheets/sheet1.xml":   `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>` + note + `</t></is></c></row></sheetData></worksheet>`,
		})
	}
	return nil, fmt.Errorf("no decoy of the kind %q", kind)
}

func ooxml(parts map[string]string) ([]byte, error) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	names := make([]string, 0, len(parts))
	for n := range parts {
		names = append(names, n)
	}
	sort.Strings(names)
	sort.SliceStable(names, func(i, j int) bool { return names[i] == "[Content_Types].xml" })
	for _, n := range names {
		f, err := w.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Deflate, Modified: time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)})
		if err != nil {
			return nil, err
		}
		f.Write([]byte(parts[n]))
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// pdf is a one-page PDF with the note, its cross-reference table counted.
func pdf() []byte {
	text := "BT /F1 11 Tf 50 750 Td (" + note + ") Tj ET"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(text), text),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return b.Bytes()
}

// Make writes a new decoy in dir; it never replaces a file.
func Make(dir, name string) (Decoy, error) {
	kind := strings.ToLower(filepath.Ext(name))
	data, err := Content(kind)
	if err != nil {
		return Decoy{}, err
	}
	p := filepath.Join(dir, name)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return Decoy{}, err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
		return Decoy{}, err
	}
	return describe(p, data), nil
}

func describe(p string, data []byte) Decoy {
	s := sha256.Sum256(data)
	return Decoy{Path: p, Size: int64(len(data)), Sum: hex.EncodeToString(s[:]), Head: hex.EncodeToString(data[:min(len(data), 8)]), Made: time.Now()}
}

// State of a decoy.
type State int

const (
	OK        State = iota
	Changed         // its content is not what was written
	Encrypted       // changed into data that looks random, its kind lost
	Deleted
	Renamed // gone, and a file with its name and one more ending is there
)

// Result is what was found of one decoy.
type Result struct {
	Decoy
	State   State
	NewPath string  // Renamed: the file now
	Entropy float64 // of the new content, bits a byte
}

// Check looks at one decoy.
func Check(d Decoy) Result {
	r := Result{Decoy: d}
	data, err := os.ReadFile(d.Path)
	if errors.Is(err, os.ErrNotExist) {
		r.State = Deleted
		if np := renamedTo(d.Path); np != "" {
			r.State, r.NewPath = Renamed, np
			if b, err := os.ReadFile(np); err == nil {
				r.Entropy = Entropy(b)
			}
		}
		return r
	}
	if err != nil {
		r.State = Changed
		return r
	}
	s := sha256.Sum256(data)
	if hex.EncodeToString(s[:]) == d.Sum {
		return r
	}
	r.State = Changed
	r.Entropy = Entropy(data)
	if !strings.HasPrefix(hex.EncodeToString(data[:min(len(data), 8)]), d.Head[:min(len(d.Head), 8)]) && r.Entropy > 7.0 {
		r.State = Encrypted
	}
	return r
}

// renamedTo finds "name.ext.something" or "name.something" next to the
// decoy: ransomware often adds its own ending.
func renamedTo(p string) string {
	dir, base := filepath.Dir(p), filepath.Base(p)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	es, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range es {
		n := e.Name()
		if n != base && (strings.HasPrefix(n, base+".") || strings.HasPrefix(n, base+"_") || strings.HasPrefix(n, stem+".") && n != base) && !e.IsDir() {
			return filepath.Join(dir, n)
		}
	}
	return ""
}

// Entropy of data, in bits a byte: 8 for random or encrypted data.
func Entropy(b []byte) float64 {
	if len(b) == 0 {
		return 0
	}
	var c [256]int
	for _, x := range b {
		c[x]++
	}
	e := 0.0
	n := float64(len(b))
	for _, k := range c {
		if k > 0 {
			p := float64(k) / n
			e -= p * math.Log2(p)
		}
	}
	return e
}

// Store keeps the list of decoys in a JSON file.
type Store struct {
	path    string
	mu      sync.Mutex
	changed chan struct{}
}

// NewStore keeps the list in path.
func NewStore(path string) *Store { return &Store{path: path, changed: make(chan struct{}, 1)} }

// Changed tells when the list changed, for the watcher to look at the
// new decoys at once.
func (s *Store) Changed() <-chan struct{} { return s.changed }

// All the decoys.
func (s *Store) All() []Decoy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *Store) load() []Decoy {
	var ds []Decoy
	b, err := os.ReadFile(s.path)
	if err == nil {
		json.Unmarshal(b, &ds)
	}
	return ds
}

func (s *Store) save(ds []Decoy) error {
	sort.Slice(ds, func(i, j int) bool { return ds[i].Path < ds[j].Path })
	defer func() {
		select {
		case s.changed <- struct{}{}:
		default:
		}
	}()
	b, err := json.MarshalIndent(ds, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Add keeps new decoys (one with the same path is replaced).
func (s *Store) Add(add ...Decoy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ds := s.load()
	for _, d := range add {
		kept := ds[:0]
		for _, x := range ds {
			if x.Path != d.Path {
				kept = append(kept, x)
			}
		}
		ds = append(kept, d)
	}
	return s.save(ds)
}

// Forget stops keeping a decoy (its file is not touched).
func (s *Store) Forget(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ds := s.load()
	kept := ds[:0]
	for _, x := range ds {
		if x.Path != path {
			kept = append(kept, x)
		}
	}
	return s.save(kept)
}

// Remove deletes a decoy's file, when it is still as it was made, and
// forgets it. A changed decoy is kept as it is (it may be evidence).
func (s *Store) Remove(d Decoy) error {
	if r := Check(d); r.State == OK {
		if err := os.Remove(d.Path); err != nil {
			return err
		}
	}
	return s.Forget(d.Path)
}

// Restore writes a decoy again after its alarm was looked at: the changed
// file is moved aside (name.changed-N), never deleted.
func (s *Store) Restore(d Decoy) (Decoy, error) {
	if _, err := os.Stat(d.Path); err == nil {
		aside := d.Path + ".changed"
		for i := 2; ; i++ {
			if _, err := os.Stat(aside); errors.Is(err, os.ErrNotExist) {
				break
			}
			aside = fmt.Sprintf("%s.changed-%d", d.Path, i)
		}
		if err := os.Rename(d.Path, aside); err != nil {
			return Decoy{}, err
		}
	}
	nd, err := Make(filepath.Dir(d.Path), filepath.Base(d.Path))
	if err != nil {
		return Decoy{}, err
	}
	return nd, s.Add(nd)
}
