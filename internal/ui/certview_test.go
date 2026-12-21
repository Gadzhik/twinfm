package ui

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An expired certificate is listed first, in red words.
func TestCertView(t *testing.T) {
	dir := t.TempDir()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	mk := func(cn string, to time.Time) []byte {
		tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
			NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: to}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	put(t, filepath.Join(dir, "a-good.pem"), mk("good.example.invalid", time.Now().Add(400*24*time.Hour)))
	put(t, filepath.Join(dir, "z-old.pem"), mk("old.example.invalid", time.Now().Add(-time.Hour)))
	app := duApp(t, dir)
	uiDoWait(func() { app.runAction("certs") })
	var v *certView
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			v, _ = app.panels[1].doc.owner.(*certView)
			ok = v != nil && len(v.items) == 2
		})
		return ok
	})
	uiDoWait(func() {
		if got := certTitle(v.items[0]); got != "Certificate: CN=old.example.invalid  —  expired" {
			t.Errorf("%q", got)
		}
		if !strings.Contains(v.summary.Text, "Found: 2, with problems: 1") {
			t.Errorf("%q", v.summary.Text)
		}
		if d := certDetails(v.items[1], v.root); !strings.Contains(d, "ECDSA P-256") || !strings.Contains(d, "self-signed") {
			t.Errorf("%q", d)
		}
	})
}
