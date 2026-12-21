package certs

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

var now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// cert makes a certificate signed by parent's key (nil: self-signed).
func cert(t *testing.T, cn string, from, to time.Time, ca bool, parent *x509.Certificate, parentKey any) (*x509.Certificate, any, []byte) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: from, NotAfter: to, IsCA: ca, BasicConstraintsValid: true, DNSNames: []string{cn}}
	signer, signKey := tpl, any(key)
	if parent != nil {
		signer, signKey = parent, parentKey
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, signer, &key.PublicKey, signKey)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return c, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func find(items []Item, base string, index int) Item {
	for _, it := range items {
		if filepath.Base(it.Path) == base && it.Index == index {
			return it
		}
	}
	return Item{}
}

func TestScan(t *testing.T) {
	dir := t.TempDir()
	day := 24 * time.Hour
	root, rootKey, rootPEM := cert(t, "Test Root", now.Add(-400*day), now.Add(3000*day), true, nil, nil)
	_, _, expired := cert(t, "old.example.invalid", now.Add(-400*day), now.Add(-day), false, root, rootKey)
	_, _, soon := cert(t, "soon.example.invalid", now.Add(-60*day), now.Add(10*day), false, root, rootKey)
	_, _, future := cert(t, "future.example.invalid", now.Add(10*day), now.Add(400*day), false, root, rootKey)
	_, _, fine := cert(t, "fine.example.invalid", now.Add(-day), now.Add(300*day), false, root, rootKey)
	os.WriteFile(filepath.Join(dir, "chain.pem"), append(append(fine, rootPEM...), soon...), 0o644)
	os.WriteFile(filepath.Join(dir, "old.crt"), expired, 0o644)
	der, _ := pem.Decode(future)
	os.WriteFile(filepath.Join(dir, "future.der"), der.Bytes, 0o644)
	// a key with no extension, found by its content
	_, edKey, _ := ed25519.GenerateKey(rand.Reader)
	pk8, _ := x509.MarshalPKCS8PrivateKey(edKey)
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "server"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk8}), 0o600)
	// an SSH key with a passphrase, and its .pub
	_, sshKey, _ := ed25519.GenerateKey(rand.Reader)
	b, _ := ssh.MarshalPrivateKeyWithPassphrase(sshKey, "me@example.invalid", []byte("pw"))
	os.WriteFile(filepath.Join(dir, "id_test"), pem.EncodeToMemory(b), 0o600)
	pub, _ := ssh.NewPublicKey(sshKey.Public())
	os.WriteFile(filepath.Join(dir, "id_test.pub"), append(ssh.MarshalAuthorizedKey(pub)[:len(ssh.MarshalAuthorizedKey(pub))-1], []byte(" me@example.invalid\n")...), 0o644)
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(dir, ".git", "x.pem"), expired, 0o644) // skipped
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("nothing here"), 0o644)

	items, err := Scan(dir, Options{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 8 {
		for _, it := range items {
			t.Logf("%s %d %s %v", it.Path, it.Index, it.Kind, it.Problems)
		}
		t.Fatalf("%d items", len(items))
	}
	if filepath.Base(items[0].Path) != "old.crt" { // serious first
		t.Errorf("first %s", items[0].Path)
	}
	for _, c := range []struct {
		file  string
		index int
		kind  Kind
		probs []string
	}{
		{"old.crt", 0, Certificate, []string{Expired}},
		{"chain.pem", 3, Certificate, []string{ExpiresSoon}},
		{"future.der", 0, Certificate, []string{NotYetValid}},
		{"chain.pem", 1, Certificate, nil},
		{"chain.pem", 2, Certificate, nil},
		{"server", 0, PrivateKey, []string{NoPassword}},
		{"id_test", 0, SSHPrivate, nil},
		{"id_test.pub", 0, SSHPublic, nil},
	} {
		it := find(items, c.file, c.index)
		if it.Kind != c.kind || !slices.Equal(it.Problems, c.probs) {
			t.Errorf("%s %d: %s %v, want %s %v", c.file, c.index, it.Kind, it.Problems, c.kind, c.probs)
		}
	}
	r := find(items, "chain.pem", 2)
	if !r.SelfSigned || !r.CA || r.Key != "ECDSA P-256" {
		t.Errorf("root %+v", r)
	}
	if s := find(items, "id_test.pub", 0); s.Key != "Ed25519" || s.Comment != "me@example.invalid" {
		t.Errorf("%+v", s)
	}
	if k := find(items, "id_test", 0); !k.Encrypted || k.Key != "Ed25519" {
		t.Errorf("%+v", k)
	}
}

// openssl makes what Go will not: a SHA-1, RSA-1024 certificate signed
// by a CA; its fingerprint is checked against openssl's.
func TestOpenSSL(t *testing.T) {
	bin, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("no openssl")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		c := exec.Command(bin, args...)
		c.Dir = dir
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("openssl %v: %v %s", args, err, out)
		}
		return string(out)
	}
	run("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", "ca.key", "-out", "ca.crt", "-days", "30", "-subj", "/CN=Test CA")
	run("req", "-newkey", "rsa:1024", "-nodes", "-keyout", "leaf.key", "-out", "leaf.csr", "-subj", "/CN=leaf.example.invalid")
	run("x509", "-req", "-in", "leaf.csr", "-CA", "ca.crt", "-CAkey", "ca.key", "-sha1", "-days", "365", "-out", "leaf.crt")
	run("genpkey", "-algorithm", "RSA", "-pkeyopt", "rsa_keygen_bits:2048", "-aes-128-cbc", "-pass", "pass:x", "-out", "enc.key")
	fp := run("x509", "-in", "leaf.crt", "-noout", "-fingerprint", "-sha256")
	fp = strings.ReplaceAll(strings.TrimSpace(fp[strings.Index(fp, "=")+1:]), ":", "")
	items, _ := Scan(dir, Options{})
	leaf := find(items, "leaf.crt", 0)
	if leaf.SHA256 != fp || leaf.Key != "RSA 1024" || leaf.SelfSigned || !slices.Contains(leaf.Problems, WeakSig) || !slices.Contains(leaf.Problems, WeakKey) {
		t.Errorf("leaf %+v, openssl %s", leaf, fp)
	}
	if k := find(items, "enc.key", 0); k.Kind != PrivateKey || !k.Encrypted || len(k.Problems) != 0 {
		t.Errorf("enc %+v", k)
	}
	if k := find(items, "leaf.key", 0); k.Key != "RSA 1024" || !slices.Contains(k.Problems, NoPassword) {
		t.Errorf("leaf.key %+v", k)
	}
	if r := find(items, "leaf.csr", 0); r.Kind != Request || r.Key != "RSA 1024" {
		t.Errorf("csr %+v", r)
	}
	if runtime.GOOS != "windows" {
		os.Chmod(filepath.Join(dir, "leaf.key"), 0o644)
		k := find(ReadFile(filepath.Join(dir, "leaf.key")), "leaf.key", 0)
		if !slices.Contains(k.Problems, OpenToOthers) {
			t.Errorf("%+v", k)
		}
	}
}
