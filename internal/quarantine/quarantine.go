// Package quarantine keeps suspicious files where they cannot run or be
// opened by accident: each in a zip encrypted with the password
// "infected" (the usual way to pass malware samples between people and
// sandboxes), with a note of where it came from, and its original
// removed only after the copy reads back with the same SHA-256.
package quarantine

import (
	"archive/zip"
	"crypto/rand"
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

	"twinfm/internal/zipcrypt"
)

// Password of every quarantine zip.
const Password = "infected"

// Entry is one quarantined file.
type Entry struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Original string      `json:"original"` // its full path
	SHA256   string      `json:"sha256"`
	Size     int64       `json:"size"`
	Mode     fs.FileMode `json:"mode"`
	ModTime  time.Time   `json:"modTime"`
	Added    time.Time   `json:"added"`
	Reason   string      `json:"reason,omitempty"`
}

// Store is the quarantine folder.
type Store struct{ Dir string }

var (
	ErrExists   = errors.New("a file is already there")
	ErrNotFound = errors.New("not in quarantine")
	ErrChanged  = errors.New("the quarantined copy does not match: the original was left in place")
)

func (s Store) zipPath(id string) string  { return filepath.Join(s.Dir, id+".zip") }
func (s Store) notePath(id string) string { return filepath.Join(s.Dir, id+".json") }

// ZipPath is an entry's zip (password "infected"), to hand to a sandbox.
func (s Store) ZipPath(id string) string { return s.zipPath(id) }

func newID(now time.Time) string {
	b := make([]byte, 4)
	rand.Read(b)
	return now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

// Add moves a regular file into quarantine.
func (s Store) Add(path, reason string, now time.Time) (Entry, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Entry{}, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return Entry{}, err
	}
	if !info.Mode().IsRegular() {
		return Entry{}, fmt.Errorf("%s: only a regular file can be quarantined", filepath.Base(abs))
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Entry{}, err
	}
	e := Entry{ID: newID(now), Name: filepath.Base(abs), Original: abs, Size: info.Size(), Mode: info.Mode().Perm(),
		ModTime: info.ModTime(), Added: now, Reason: reason}
	tmp := s.zipPath(e.ID) + ".part"
	sum, err := writeZip(tmp, abs, e.Name, info.ModTime())
	if err != nil {
		os.Remove(tmp)
		return Entry{}, err
	}
	e.SHA256 = sum
	// read it back before the original goes
	if got, err := zipSum(tmp); err != nil || got != sum {
		os.Remove(tmp)
		return Entry{}, ErrChanged
	}
	note, _ := json.MarshalIndent(e, "", "  ")
	if err := os.WriteFile(s.notePath(e.ID), note, 0o600); err != nil {
		os.Remove(tmp)
		return Entry{}, err
	}
	if err := os.Rename(tmp, s.zipPath(e.ID)); err != nil {
		os.Remove(tmp)
		os.Remove(s.notePath(e.ID))
		return Entry{}, err
	}
	if err := os.Remove(abs); err != nil {
		os.Remove(s.zipPath(e.ID))
		os.Remove(s.notePath(e.ID))
		return Entry{}, fmt.Errorf("the original could not be removed, nothing was quarantined: %w", err)
	}
	return e, nil
}

func writeZip(dst, src, name string, mod time.Time) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(out)
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: mod}
	w, err := zipcrypt.Create(zw, h, Password)
	if err != nil {
		out.Close()
		return "", err
	}
	hs := sha256.New()
	if _, err := io.Copy(io.MultiWriter(w, hs), in); err != nil {
		out.Close()
		return "", err
	}
	if err := w.Close(); err != nil {
		out.Close()
		return "", err
	}
	if err := zw.Close(); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return "", err
	}
	return hex.EncodeToString(hs.Sum(nil)), out.Close()
}

func openEntry(zipPath string) (*zip.ReadCloser, io.ReadCloser, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, nil, err
	}
	if len(zr.File) != 1 {
		zr.Close()
		return nil, nil, errors.New("a quarantine zip holds one file")
	}
	rc, err := zipcrypt.Open(zr.File[0], Password)
	if err != nil {
		zr.Close()
		return nil, nil, err
	}
	return zr, rc, nil
}

func zipSum(zipPath string) (string, error) {
	zr, rc, err := openEntry(zipPath)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	defer rc.Close()
	h := sha256.New()
	if _, err := io.Copy(h, rc); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// List gives the entries, the newest first.
func (s Store) List() ([]Entry, error) {
	es, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, d := range es {
		if !strings.HasSuffix(d.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.Dir, d.Name()))
		if err != nil {
			continue
		}
		var e Entry
		if json.Unmarshal(b, &e) != nil || e.ID+".json" != d.Name() {
			continue
		}
		if _, err := os.Stat(s.zipPath(e.ID)); err != nil {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Added.After(out[j].Added) })
	return out, nil
}

func (s Store) get(id string) (Entry, error) {
	b, err := os.ReadFile(s.notePath(id))
	if err != nil {
		return Entry{}, ErrNotFound
	}
	var e Entry
	if err := json.Unmarshal(b, &e); err != nil {
		return Entry{}, err
	}
	return e, nil
}

// Restore puts a file back (to its original path when to is ""), never
// over another file, and takes it out of quarantine.
func (s Store) Restore(id, to string) (string, error) {
	e, err := s.get(id)
	if err != nil {
		return "", err
	}
	if to == "" {
		to = e.Original
	}
	if _, err := os.Lstat(to); err == nil {
		return "", fmt.Errorf("%s: %w", to, ErrExists)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", err
	}
	zr, rc, err := openEntry(s.zipPath(id))
	if err != nil {
		return "", err
	}
	// closed before the zip is deleted: Windows refuses to delete an open file
	closeZip := func() { rc.Close(); zr.Close() }
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, e.Mode|0o200)
	if err != nil {
		closeZip()
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), rc)
	closeZip()
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != e.SHA256 {
		err = errors.New("the restored file does not match the quarantined one")
	}
	if err != nil {
		os.Remove(to)
		return "", err
	}
	os.Chmod(to, e.Mode)
	os.Chtimes(to, e.ModTime, e.ModTime)
	return to, s.Delete(id)
}

// Delete removes an entry for good.
func (s Store) Delete(id string) error {
	if _, err := s.get(id); err != nil {
		return err
	}
	if err := os.Remove(s.zipPath(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Remove(s.notePath(id))
}
