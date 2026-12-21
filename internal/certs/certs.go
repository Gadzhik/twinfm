// Package certs finds certificates and keys in a folder and says what
// is wrong with them: expired or expiring soon, not yet valid, a weak key
// (RSA under 2048 bits, DSA, small curves), a weak signature (SHA-1,
// MD5), a private key without a password or readable by others.
package certs

import (
	"bytes"
	"crypto"
	"crypto/dsa"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// Kind is what an item is.
type Kind string

const (
	Certificate Kind = "certificate"
	Request     Kind = "certificate request"
	PrivateKey  Kind = "private key"
	PublicKey   Kind = "public key"
	SSHPublic   Kind = "SSH public key"
	SSHPrivate  Kind = "SSH private key"
	PKCS12      Kind = "PKCS#12 bundle"
)

// Problems, in English; the UI translates them.
const (
	Expired      = "expired"
	ExpiresSoon  = "expires within 30 days"
	NotYetValid  = "not valid yet"
	WeakKey      = "a weak key"
	WeakSig      = "signed with a weak hash (SHA-1 or MD5)"
	NoPassword   = "not protected by a password"
	OpenToOthers = "others can read it"
)

// Item is one certificate or key (a bundle gives one per certificate).
type Item struct {
	Path       string
	Index      int // its place in the file, from 1, when a file holds several
	Kind       Kind
	Subject    string
	Issuer     string
	Names      []string // DNS names, e-mails, addresses
	NotBefore  time.Time
	NotAfter   time.Time
	Key        string // "RSA 2048", "ECDSA P-256", "Ed25519"
	SigAlg     string
	SelfSigned bool
	CA         bool
	Encrypted  bool
	SHA256     string // a certificate's fingerprint
	Comment    string // an SSH key's comment
	Problems   []string
}

// Serious tells a problem that needs acting on now.
func Serious(p string) bool {
	return p == Expired || p == WeakKey || p == OpenToOthers
}

// Options of a scan.
type Options struct {
	Now   time.Time
	Limit int // files looked at; 0: 200000
}

var exts = map[string]bool{".pem": true, ".crt": true, ".cer": true, ".der": true, ".key": true, ".pub": true,
	".csr": true, ".req": true, ".cert": true, ".p12": true, ".pfx": true, ".ca-bundle": true}

var skipDirs = map[string]bool{".git": true, "node_modules": true, ".cache": true, ".npm": true, ".cargo": true, ".rustup": true}

// Scan reads root (a file or a folder, walked) for certificates and keys.
func Scan(root string, o Options) ([]Item, error) {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.Limit == 0 {
		o.Limit = 200000
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	var out []Item
	if !info.IsDir() {
		return check(ReadFile(root), o.Now), nil
	}
	n := 0
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if n++; n > o.Limit {
			return filepath.SkipAll
		}
		if !d.Type().IsRegular() || !candidate(p, d) {
			return nil
		}
		out = append(out, check(ReadFile(p), o.Now)...)
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := rank(out[i]), rank(out[j])
		if si != sj {
			return si > sj
		}
		if !out[i].NotAfter.Equal(out[j].NotAfter) {
			if out[i].NotAfter.IsZero() || out[j].NotAfter.IsZero() {
				return !out[i].NotAfter.IsZero()
			}
			return out[i].NotAfter.Before(out[j].NotAfter)
		}
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Index < out[j].Index
	})
	return out, err
}

func rank(it Item) int {
	r := 0
	for _, p := range it.Problems {
		if Serious(p) {
			r = max(r, 2)
		} else {
			r = max(r, 1)
		}
	}
	return r
}

// candidate: by extension or name, or a small file that starts as PEM.
func candidate(p string, d fs.DirEntry) bool {
	name := strings.ToLower(d.Name())
	if exts[filepath.Ext(name)] || strings.HasPrefix(name, "id_") || name == "authorized_keys" {
		return true
	}
	info, err := d.Info()
	if err != nil || info.Size() > 64<<10 || info.Size() < 20 {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 512)
	k, _ := f.Read(head)
	return bytes.Contains(head[:k], []byte("-----BEGIN "))
}

// ReadFile reads every certificate and key in a file (no checks).
func ReadFile(p string) []Item {
	info, err := os.Stat(p)
	if err != nil || info.Size() > 4<<20 {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(p))
	if ext == ".p12" || ext == ".pfx" {
		return []Item{{Path: p, Kind: PKCS12, Encrypted: true}}
	}
	var out []Item
	add := func(it Item) {
		it.Path = p
		out = append(out, it)
	}
	if bytes.Contains(data, []byte("-----BEGIN ")) {
		rest := data
		for {
			var b *pem.Block
			b, rest = pem.Decode(rest)
			if b == nil {
				break
			}
			if it, ok := fromPEM(b); ok {
				add(it)
			}
		}
	} else if c, err := x509.ParseCertificate(data); err == nil { // DER
		add(fromCert(c))
	} else if ext == ".pub" || filepath.Base(p) == "authorized_keys" {
		rest := data
		for len(bytes.TrimSpace(rest)) > 0 {
			pub, comment, _, r, err := ssh.ParseAuthorizedKey(rest)
			if err != nil {
				break
			}
			rest = r
			add(Item{Kind: SSHPublic, Key: sshKeyName(pub), Comment: comment})
		}
	}
	if len(out) > 1 {
		for i := range out {
			out[i].Index = i + 1
		}
	}
	// private keys others can read
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		for i := range out {
			if out[i].Kind == PrivateKey || out[i].Kind == SSHPrivate {
				out[i].Problems = append(out[i].Problems, OpenToOthers)
			}
		}
	}
	return out
}

func fromPEM(b *pem.Block) (Item, bool) {
	switch b.Type {
	case "CERTIFICATE", "TRUSTED CERTIFICATE", "X509 CERTIFICATE":
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return Item{}, false
		}
		return fromCert(c), true
	case "CERTIFICATE REQUEST", "NEW CERTIFICATE REQUEST":
		r, err := x509.ParseCertificateRequest(b.Bytes)
		if err != nil {
			return Item{}, false
		}
		return Item{Kind: Request, Subject: r.Subject.String(), Names: names(r.DNSNames, r.EmailAddresses, nil, nil),
			Key: keyName(r.PublicKey), SigAlg: r.SignatureAlgorithm.String()}, true
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
		if err != nil {
			return Item{}, false
		}
		return Item{Kind: PrivateKey, Key: privName(k)}, true
	case "RSA PRIVATE KEY", "EC PRIVATE KEY", "DSA PRIVATE KEY":
		if b.Headers["Proc-Type"] == "4,ENCRYPTED" {
			return Item{Kind: PrivateKey, Key: strings.TrimSuffix(b.Type, " PRIVATE KEY"), Encrypted: true}, true
		}
		k, err := ssh.ParseRawPrivateKey(pem.EncodeToMemory(b))
		if err != nil {
			return Item{}, false
		}
		return Item{Kind: PrivateKey, Key: privName(k)}, true
	case "ENCRYPTED PRIVATE KEY":
		return Item{Kind: PrivateKey, Encrypted: true}, true
	case "OPENSSH PRIVATE KEY":
		k, err := ssh.ParseRawPrivateKey(pem.EncodeToMemory(b))
		var missing *ssh.PassphraseMissingError
		switch {
		case errors.As(err, &missing):
			it := Item{Kind: SSHPrivate, Encrypted: true}
			if missing.PublicKey != nil {
				it.Key = sshKeyName(missing.PublicKey)
			}
			return it, true
		case err != nil:
			return Item{}, false
		}
		return Item{Kind: SSHPrivate, Key: privName(k)}, true
	case "PUBLIC KEY":
		k, err := x509.ParsePKIXPublicKey(b.Bytes)
		if err != nil {
			return Item{}, false
		}
		return Item{Kind: PublicKey, Key: keyName(k)}, true
	case "RSA PUBLIC KEY":
		k, err := x509.ParsePKCS1PublicKey(b.Bytes)
		if err != nil {
			return Item{}, false
		}
		return Item{Kind: PublicKey, Key: keyName(k)}, true
	}
	return Item{}, false
}

func fromCert(c *x509.Certificate) Item {
	sum := sha256.Sum256(c.Raw)
	self := false
	if bytes.Equal(c.RawIssuer, c.RawSubject) {
		err := c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature)
		var insecure x509.InsecureAlgorithmError
		// Go will not check SHA-1 signatures: then the key ids say it
		self = err == nil || (errors.As(err, &insecure) && (len(c.AuthorityKeyId) == 0 || bytes.Equal(c.AuthorityKeyId, c.SubjectKeyId)))
	}
	var ips []string
	for _, ip := range c.IPAddresses {
		ips = append(ips, ip.String())
	}
	var uris []string
	for _, u := range c.URIs {
		uris = append(uris, u.String())
	}
	return Item{Kind: Certificate, Subject: c.Subject.String(), Issuer: c.Issuer.String(),
		Names: names(c.DNSNames, c.EmailAddresses, ips, uris), NotBefore: c.NotBefore, NotAfter: c.NotAfter,
		Key: keyName(c.PublicKey), SigAlg: c.SignatureAlgorithm.String(), SelfSigned: self, CA: c.IsCA,
		SHA256: strings.ToUpper(hex.EncodeToString(sum[:]))}
}

func names(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func keyName(k crypto.PublicKey) string {
	switch k := k.(type) {
	case *rsa.PublicKey:
		return fmt.Sprintf("RSA %d", k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA " + k.Curve.Params().Name
	case ed25519.PublicKey:
		return "Ed25519"
	case *dsa.PublicKey:
		return fmt.Sprintf("DSA %d", k.P.BitLen())
	}
	return fmt.Sprintf("%T", k)
}

func privName(k any) string {
	switch k := k.(type) {
	case *rsa.PrivateKey:
		return keyName(&k.PublicKey)
	case *ecdsa.PrivateKey:
		return keyName(&k.PublicKey)
	case ed25519.PrivateKey:
		return "Ed25519"
	case *ed25519.PrivateKey:
		return "Ed25519"
	case *dsa.PrivateKey:
		return keyName(&k.PublicKey)
	}
	return fmt.Sprintf("%T", k)
}

func sshKeyName(pub ssh.PublicKey) string {
	if cp, ok := pub.(ssh.CryptoPublicKey); ok {
		return keyName(cp.CryptoPublicKey())
	}
	return pub.Type()
}

// weakKey tells a key too weak to rely on.
func weakKey(name string) bool {
	var bits int
	switch {
	case strings.HasPrefix(name, "DSA"):
		return true
	case strings.HasPrefix(name, "RSA "):
		fmt.Sscanf(name, "RSA %d", &bits)
		return bits < 2048
	case strings.HasPrefix(name, "ECDSA "):
		return name == "ECDSA P-224"
	}
	return false
}

// check adds the problems of each item.
func check(items []Item, now time.Time) []Item {
	for i := range items {
		it := &items[i]
		if it.Kind == Certificate {
			switch {
			case now.After(it.NotAfter):
				it.Problems = append(it.Problems, Expired)
			case it.NotAfter.Sub(now) < 30*24*time.Hour:
				it.Problems = append(it.Problems, ExpiresSoon)
			}
			if now.Before(it.NotBefore) {
				it.Problems = append(it.Problems, NotYetValid)
			}
			// a self-signed root is trusted as it is: its own signature
			// does not matter
			low := strings.ToLower(it.SigAlg)
			if !(it.SelfSigned && it.CA) && (strings.Contains(low, "sha1") || strings.Contains(low, "md5") || strings.Contains(low, "md2")) {
				it.Problems = append(it.Problems, WeakSig)
			}
		}
		if weakKey(it.Key) {
			it.Problems = append(it.Problems, WeakKey)
		}
		if (it.Kind == PrivateKey || it.Kind == SSHPrivate) && !it.Encrypted {
			it.Problems = append(it.Problems, NoPassword)
		}
	}
	return items
}
