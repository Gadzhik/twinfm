// Package verify checks that a downloaded file is the one its publisher
// released: against a checksum (a SHA256SUMS file beside it, or one
// pasted from the publisher's page), an OpenPGP signature (gpg) or a
// minisign signature; and says where the file was downloaded from, when
// the system recorded it.
package verify

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Alg is a hash algorithm, by its name.
type Alg string

const (
	SHA256 Alg = "SHA-256"
	SHA512 Alg = "SHA-512"
	SHA1   Alg = "SHA-1"
	MD5    Alg = "MD5"
)

// Weak tells an algorithm that no longer proves a file was not altered
// on purpose (collisions can be made); it still catches a broken download.
func (a Alg) Weak() bool { return a == SHA1 || a == MD5 }

// AlgOf guesses the algorithm from a hex hash's length.
func AlgOf(hexHash string) (Alg, bool) {
	switch len(hexHash) {
	case 64:
		return SHA256, true
	case 128:
		return SHA512, true
	case 40:
		return SHA1, true
	case 32:
		return MD5, true
	}
	return "", false
}

func (a Alg) new() hash.Hash {
	switch a {
	case SHA512:
		return sha512.New()
	case SHA1:
		return sha1.New()
	case MD5:
		return md5.New()
	}
	return sha256.New()
}

// HashFile computes a file's hash.
func HashFile(ctx context.Context, p string, a Alg) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := a.new()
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

var reHex = regexp.MustCompile(`^[0-9a-fA-F]+$`)

// CleanHash takes a hash pasted from a page ("sha256:AB CD…", with
// spaces or a prefix) and gives it in lower case; "" if it is none.
func CleanHash(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, ":"); i >= 0 && i < 10 {
		s = s[i+1:]
	}
	s = strings.ToLower(strings.Join(strings.Fields(s), ""))
	if !reHex.MatchString(s) {
		return ""
	}
	if _, ok := AlgOf(s); !ok {
		return ""
	}
	return s
}

// Sum is one line of a checksum file.
type Sum struct {
	Alg  Alg
	Hash string // lower case
	Name string // the file it is for, as written
}

var (
	// GNU: "hash  name" or "hash *name"
	reGNU = regexp.MustCompile(`^\\?([0-9a-fA-F]{32,128})\s+[ *]?(.+)$`)
	// BSD: "SHA256 (name) = hash"
	reBSD = regexp.MustCompile(`^(SHA256|SHA512|SHA1|MD5|SHA2-256|SHA2-512)\s*\((.+)\)\s*=\s*([0-9a-fA-F]{32,128})$`)
)

// ParseSums reads a checksum file (GNU sha256sum style or BSD style);
// a file holding one bare hash gives it with an empty name. Lines of a
// clearsigned (PGP) file are read too.
func ParseSums(text string) []Sum {
	var out []Sum
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if m := reBSD.FindStringSubmatch(l); m != nil {
			a := map[string]Alg{"SHA256": SHA256, "SHA2-256": SHA256, "SHA512": SHA512, "SHA2-512": SHA512, "SHA1": SHA1, "MD5": MD5}[m[1]]
			if want, _ := AlgOf(m[3]); want == a {
				out = append(out, Sum{a, strings.ToLower(m[3]), m[2]})
			}
			continue
		}
		if m := reGNU.FindStringSubmatch(l); m != nil {
			if a, ok := AlgOf(m[1]); ok {
				out = append(out, Sum{a, strings.ToLower(m[1]), strings.TrimSpace(m[2])})
			}
			continue
		}
		if h := CleanHash(l); h != "" && !strings.Contains(l, " ") {
			a, _ := AlgOf(h)
			out = append(out, Sum{a, h, ""})
		}
	}
	return out
}

// sumFile tells a file that may hold checksums.
var reSumFile = regexp.MustCompile(`(?i)(sha(256|512|1)?sums?|checksums?|md5sums?|hashes|digests?)(\.txt|\.asc)?$|\.(sha256|sha512|sha1|md5|sha256sum|sha512sum)(\.txt)?$`)

// Found is a checksum found for a file.
type Found struct {
	Sum
	From string // the checksum file
}

// FindSums looks beside a file for checksum files that name it (or, for
// "file.sha256" style ones, hold a bare hash).
func FindSums(file string) []Found {
	dir, name := filepath.Dir(file), filepath.Base(file)
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Found
	for _, e := range es {
		if e.IsDir() || e.Name() == name || !reSumFile.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() > 4<<20 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		own := strings.HasPrefix(e.Name(), name+".") // name.sha256: for this file
		for _, s := range ParseSums(string(data)) {
			n := strings.TrimPrefix(filepath.ToSlash(s.Name), "./")
			if n == name || filepath.Base(n) == name || (s.Name == "" && own) {
				out = append(out, Found{s, filepath.Join(dir, e.Name())})
			}
		}
	}
	// strong ones first
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Alg.Weak() && out[j].Alg.Weak() })
	return out
}

// Check is the result of comparing a file with a hash.
type Check struct {
	Alg      Alg
	Want     string
	Got      string
	From     string // where the expected hash came from ("" = typed in)
	Matches  bool
	WeakNote bool // the algorithm is weak
}

// CheckHash hashes the file with want's algorithm and compares.
func CheckHash(ctx context.Context, file, want, from string) (Check, error) {
	want = CleanHash(want)
	if want == "" {
		return Check{}, errors.New("not a hash: 32, 40, 64 or 128 hexadecimal characters")
	}
	a, _ := AlgOf(want)
	got, err := HashFile(ctx, file, a)
	if err != nil {
		return Check{}, err
	}
	return Check{Alg: a, Want: want, Got: got, From: from, Matches: got == want, WeakNote: a.Weak()}, nil
}

// Signatures beside a file: file.sig, file.asc, file.gpg, file.minisig.
func Signatures(file string) (gpg []string, minisig []string) {
	for _, ext := range []string{".asc", ".sig", ".gpg"} {
		if info, err := os.Stat(file + ext); err == nil && info.Mode().IsRegular() {
			gpg = append(gpg, file+ext)
		}
	}
	if info, err := os.Stat(file + ".minisig"); err == nil && info.Mode().IsRegular() {
		minisig = append(minisig, file+".minisig")
	}
	return
}
