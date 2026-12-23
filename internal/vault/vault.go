// Package vault keeps a folder's files encrypted with age, as a vault:
// unlocked with a password into a private working folder, where they are
// used as usual, and locked again: what changed there is encrypted back
// and the working folder removed.
//
// The vault holds its own age key, sealed with the password (scrypt) in
// a marker file, so the slow scrypt runs once per unlock, not per file.
// Each file is stored as its path plus ".age": the names of files and
// folders are not hidden, only their contents.
package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"filippo.io/age"

	"twinfm/internal/agecrypt"
)

const (
	// Marker is the file that makes a folder a vault: its key, sealed
	// with the password.
	Marker = ".twinfm-vault.age"
	// openMark names the working folder of an unlocked vault, so that one
	// left open (TwinFM closed without locking it) is found again.
	openMark = ".twinfm-vault-open"
	ext      = ".age"
)

var (
	ErrNotVault      = errors.New("not a vault")
	ErrWrongPassword = errors.New("wrong password")
	ErrNotEmpty      = errors.New("the folder is not empty")
)

// ErrLeftOpen: the vault was unlocked and not locked again; its working
// folder is still there and may hold changes.
type ErrLeftOpen struct{ Work string }

func (e *ErrLeftOpen) Error() string { return "the vault was left unlocked in " + e.Work }

// IsVault tells whether dir is a vault.
func IsVault(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, Marker))
	return err == nil && info.Mode().IsRegular()
}

// Create makes dir (missing or empty) a vault with the password.
func Create(dir, password string) error {
	r, err := agecrypt.PasswordRecipient(password)
	if err != nil {
		return err
	}
	if es, err := os.ReadDir(dir); err == nil && len(es) > 0 {
		return ErrNotEmpty
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, r)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, id.String()+"\n"); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, Marker), buf.Bytes(), 0o600)
}

// Vault is an opened vault: its folder and key.
type Vault struct {
	Dir string
	id  *age.X25519Identity
}

// Open checks the password and reads the vault's key.
func Open(dir, password string) (*Vault, error) {
	data, err := os.ReadFile(filepath.Join(dir, Marker))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotVault
	}
	if err != nil {
		return nil, err
	}
	sid, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, err
	}
	key, err := agecrypt.DecryptBytes(data, []age.Identity{sid})
	if errors.Is(err, agecrypt.ErrWrongKey) {
		return nil, ErrWrongPassword
	}
	if err != nil {
		return nil, err
	}
	id, err := age.ParseX25519Identity(strings.TrimSpace(string(key)))
	if err != nil {
		return nil, fmt.Errorf("the vault's key: %w", err)
	}
	return &Vault{Dir: dir, id: id}, nil
}

// LeftOpen is the working folder of a vault left unlocked, or "".
func LeftOpen(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, openMark))
	if err != nil {
		return ""
	}
	w := strings.TrimSpace(string(b))
	if info, err := os.Stat(w); err != nil || !info.IsDir() {
		return ""
	}
	return w
}

// workBase is where working folders go: on Linux the user's runtime
// folder, which is in memory (tmpfs) and the user's own.
func workBase() string {
	if runtime.GOOS == "linux" {
		if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
			if info, err := os.Stat(d); err == nil && info.IsDir() {
				return d
			}
		}
	}
	return os.TempDir()
}

// stored lists the vault's files as plain relative paths ("a/b.txt" for
// a/b.txt.age) and its folders.
func (v *Vault) stored() (files map[string]string, dirs []string, err error) {
	files = map[string]string{}
	err = filepath.WalkDir(v.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(v.Dir, p)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, rel)
			return nil
		}
		if rel == Marker || rel == openMark || !strings.HasSuffix(d.Name(), ext) || !d.Type().IsRegular() {
			return nil
		}
		files[strings.TrimSuffix(rel, ext)] = p
		return nil
	})
	return files, dirs, err
}

// Unlock decrypts the vault into a new working folder and returns it. A
// vault left open is not unlocked again: ErrLeftOpen names its folder,
// to be locked (or looked at) first.
func (v *Vault) Unlock(ctx context.Context) (string, error) {
	if w := LeftOpen(v.Dir); w != "" {
		return "", &ErrLeftOpen{Work: w}
	}
	files, dirs, err := v.stored()
	if err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(workBase(), "twinfm-vault-*")
	if err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		os.RemoveAll(work)
		return "", err
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(work, d), 0o700); err != nil {
			return fail(err)
		}
	}
	for rel, src := range files {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		if err := v.decryptTo(src, filepath.Join(work, rel)); err != nil {
			return fail(fmt.Errorf("%s: %w", rel, err))
		}
	}
	if err := os.WriteFile(filepath.Join(v.Dir, openMark), []byte(work+"\n"), 0o600); err != nil {
		return fail(err)
	}
	return work, nil
}

func (v *Vault) decryptTo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	r, err := age.Decrypt(in, v.id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, r)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if info, err := in.Stat(); err == nil { // the file's time is kept on its .age
		_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	}
	return nil
}

// plainSum is the hash of a stored file's contents.
func (v *Vault) plainSum(src string) ([32]byte, error) {
	in, err := os.Open(src)
	if err != nil {
		return [32]byte{}, err
	}
	defer in.Close()
	r, err := age.Decrypt(in, v.id)
	if err != nil {
		return [32]byte{}, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return [32]byte{}, err
	}
	return [32]byte(h.Sum(nil)), nil
}

func fileSum(p string) ([32]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return [32]byte{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return [32]byte{}, err
	}
	return [32]byte(h.Sum(nil)), nil
}

// Changes is what locking did (or would do).
type Changes struct {
	Added, Changed, Removed []string // relative paths
	Skipped                 []string // links and other non-files, not kept
}

func (c Changes) Empty() bool { return len(c.Added)+len(c.Changed)+len(c.Removed) == 0 }

// Lock encrypts into the vault what is new or changed in the working
// folder, removes from it what was deleted there, and then removes the
// working folder. If anything fails the working folder is kept, so that
// nothing is lost: lock again once the cause is fixed.
func (v *Vault) Lock(ctx context.Context, work string) (Changes, error) {
	var ch Changes
	files, dirs, err := v.stored()
	if err != nil {
		return ch, err
	}
	seen := map[string]bool{}
	keepDirs := map[string]bool{}
	// written: the .age files written, by their name in lower case: where
	// names ignore case (Windows, macOS) a file renamed only in case is
	// written onto its old .age, which is then not deleted
	written := map[string][]string{}
	err = filepath.WalkDir(work, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(work, p)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			keepDirs[rel] = true
			return os.MkdirAll(filepath.Join(v.Dir, rel), 0o700)
		}
		if !d.Type().IsRegular() {
			ch.Skipped = append(ch.Skipped, rel)
			return nil
		}
		if rel == Marker || rel == openMark {
			ch.Skipped = append(ch.Skipped, rel)
			return nil
		}
		seen[rel] = true
		if src, ok := files[rel]; ok {
			a, err := v.plainSum(src)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			b, err := fileSum(p)
			if err != nil {
				return err
			}
			if a == b {
				return nil
			}
			ch.Changed = append(ch.Changed, rel)
		} else {
			ch.Added = append(ch.Added, rel)
		}
		dst := filepath.Join(v.Dir, rel+ext)
		written[strings.ToLower(dst)] = append(written[strings.ToLower(dst)], dst)
		return v.encrypt(p, dst)
	})
	if err != nil {
		return ch, err
	}
	for rel, src := range files {
		if !seen[rel] {
			if sameAsWritten(src, written[strings.ToLower(src)]) {
				continue // renamed in case only: its file is the new one
			}
			if err := os.Remove(src); err != nil {
				return ch, err
			}
			ch.Removed = append(ch.Removed, rel)
		}
	}
	// folders deleted in the working copy: deepest first, only empty ones
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, d := range dirs {
		if !keepDirs[d] {
			_ = os.Remove(filepath.Join(v.Dir, d))
		}
	}
	sort.Strings(ch.Added)
	sort.Strings(ch.Changed)
	sort.Strings(ch.Removed)
	if err := removeAll(work); err != nil {
		return ch, err
	}
	if err := os.Remove(filepath.Join(v.Dir, openMark)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ch, err
	}
	return ch, nil
}

// sameAsWritten tells whether p is one of the files written (the same
// file under a name in another case).
func sameAsWritten(p string, written []string) bool {
	a, err := os.Stat(p)
	if err != nil {
		return false
	}
	for _, w := range written {
		if b, err := os.Stat(w); err == nil && os.SameFile(a, b) {
			return true
		}
	}
	return false
}

// encrypt writes src encrypted to dst through a temporary file, so that
// dst is either the old version or the new one, never half of one.
func (v *Vault) encrypt(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".twinfm-vault-*.tmp")
	if err != nil {
		return err
	}
	w, err := age.Encrypt(tmp, v.id.Recipient())
	if err == nil {
		_, err = io.Copy(w, in)
		if cerr := w.Close(); err == nil {
			err = cerr
		}
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if info, err := in.Stat(); err == nil {
		_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	}
	return nil
}

// removeAll removes the working folder; Windows may hold a folder a
// moment after it was last shown or watched, so it is tried again.
func removeAll(dir string) error {
	var err error
	for i := 0; i < 15; i++ {
		if err = os.RemoveAll(dir); err == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}
