// Package peer lets two TwinFM connect: one shares folders, the other
// opens them in a panel. Each install has its own Ed25519 key; a
// connection is TLS 1.3 where both sides show their key, and each only
// talks to keys it has been paired with. Pairing takes a one-time code
// of 80 random bits shown on the sharing side and typed on the other:
// both prove they know it, bound to the two keys of that connection, so
// a machine in between cannot pair, and 80 bits are too many to guess
// even offline in the minutes the code lives.
package peer

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"errors"
	"math/big"
	"strings"
	"time"
)

// Identity is this install's key and the certificate made of it.
type Identity struct {
	Priv ed25519.PrivateKey
	cert tls.Certificate
}

// NewIdentity makes a new key.
func NewIdentity() (*Identity, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return FromKey(priv)
}

// FromKey makes the identity of a kept key (its 32-byte seed or the
// 64-byte private key).
func FromKey(k []byte) (*Identity, error) {
	var priv ed25519.PrivateKey
	switch len(k) {
	case ed25519.SeedSize:
		priv = ed25519.NewKeyFromSeed(k)
	case ed25519.PrivateKeySize:
		priv = ed25519.PrivateKey(k)
	default:
		return nil, errors.New("not an Ed25519 key")
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Unix(0, 0),
		NotAfter:     time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, priv.Public(), priv)
	if err != nil {
		return nil, err
	}
	return &Identity{Priv: priv, cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}}, nil
}

// Seed is what to keep of the key (in the system keyring).
func (id *Identity) Seed() []byte { return id.Priv.Seed() }

// ID is the public key, as the other side knows this one.
func (id *Identity) ID() string { return KeyID(id.Priv.Public().(ed25519.PublicKey)) }

// KeyID writes a public key as text.
func KeyID(pub ed25519.PublicKey) string {
	return strings.TrimRight(base32.StdEncoding.EncodeToString(pub), "=")
}

// Short is a key's fingerprint to compare by eye: 4 groups of 4.
func Short(id string) string {
	h := sha256.Sum256([]byte(id))
	s := base32.StdEncoding.EncodeToString(h[:10])
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
}

// peerKey gives the Ed25519 key of the other side's certificate.
func peerKey(cs tls.ConnectionState) (string, error) {
	if len(cs.PeerCertificates) == 0 {
		return "", errors.New("no certificate")
	}
	pub, ok := cs.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return "", errors.New("not an Ed25519 certificate")
	}
	return KeyID(pub), nil
}

// checkSelfSigned makes sure the certificate is signed by its own key
// (who it is is then decided by that key, not by any authority).
func checkSelfSigned(raw [][]byte) error {
	if len(raw) != 1 {
		return errors.New("one certificate expected")
	}
	c, err := x509.ParseCertificate(raw[0])
	if err != nil {
		return err
	}
	if _, ok := c.PublicKey.(ed25519.PublicKey); !ok {
		return errors.New("not an Ed25519 certificate")
	}
	return c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature)
}

func (id *Identity) serverTLS() *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{id.cert},
		ClientAuth:   tls.RequireAnyClientCert,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			return checkSelfSigned(raw)
		},
		NextProtos: []string{"twinfm/1"},
	}
}

// clientTLS trusts the server whose key is want ("" while pairing: the
// code then proves who it is).
func (id *Identity) clientTLS(want string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		Certificates:       []tls.Certificate{id.cert},
		InsecureSkipVerify: true, // no authority: the key is checked below
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if err := checkSelfSigned(raw); err != nil {
				return err
			}
			if want == "" {
				return nil
			}
			c, _ := x509.ParseCertificate(raw[0])
			if KeyID(c.PublicKey.(ed25519.PublicKey)) != want {
				return ErrWrongKey
			}
			return nil
		},
		NextProtos: []string{"twinfm/1"},
	}
}

// ErrWrongKey: the other side is not the computer paired with.
var ErrWrongKey = errors.New("the other computer's key is not the one paired with: it may be another computer, or someone in between")

// NewCode makes a pairing code: 16 letters and digits, 80 random bits.
func NewCode() string {
	b := make([]byte, 10)
	rand.Read(b)
	s := base32.StdEncoding.EncodeToString(b)
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
}

// normCode reads a code as typed: case, spaces and dashes do not matter;
// 0, 1 and 8 are read as O, I and B, as base32 has none of them.
func normCode(s string) string {
	s = strings.ToUpper(s)
	s = strings.NewReplacer("-", "", " ", "", "0", "O", "1", "I", "8", "B").Replace(s)
	return s
}
