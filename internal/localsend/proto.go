// Package localsend speaks the LocalSend protocol (v2): devices on the
// same network find each other by multicast and send files over HTTPS,
// so TwinFM can send to and receive from the LocalSend app on phones and
// computers. Spec: github.com/localsend/protocol.
package localsend

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	Version      = "2.2"
	DefaultPort  = 53317
	group        = "224.0.0.167"
	apiBase      = "/api/localsend/v2"
	deviceModel  = "TwinFM"
	deviceTypeDT = "desktop"
)

// Info is how a device presents itself.
type Info struct {
	Alias       string  `json:"alias"`
	Version     string  `json:"version"`
	DeviceModel *string `json:"deviceModel"`
	DeviceType  *string `json:"deviceType"`
	Fingerprint string  `json:"fingerprint"`
	Port        int     `json:"port,omitempty"`
	Protocol    string  `json:"protocol,omitempty"`
	Download    bool    `json:"download"`
	Announce    *bool   `json:"announce,omitempty"` // only in multicast messages
}

// Meta of a file: times as ISO 8601.
type Meta struct {
	Modified *string `json:"modified,omitempty"`
	Accessed *string `json:"accessed,omitempty"`
}

// FileMeta is a file offered for sending.
type FileMeta struct {
	ID       string  `json:"id"`
	FileName string  `json:"fileName"`
	Size     int64   `json:"size"`
	FileType string  `json:"fileType"`
	SHA256   *string `json:"sha256,omitempty"`
	Preview  *string `json:"preview,omitempty"`
	Metadata *Meta   `json:"metadata,omitempty"`
}

type prepareReq struct {
	Info  Info                `json:"info"`
	Files map[string]FileMeta `json:"files"`
}

type prepareResp struct {
	SessionID string            `json:"sessionId"`
	Files     map[string]string `json:"files"`
}

// Fingerprint of a certificate, as LocalSend writes it: SHA-256 of its
// DER bytes in upper case hex.
func Fingerprint(der []byte) string {
	h := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(h[:]))
}

// randomFingerprint is the fingerprint without encryption: any unique
// string, used only so a device does not find itself.
func randomFingerprint() string {
	b := make([]byte, 16)
	rand.Read(b)
	return strings.ToUpper(hex.EncodeToString(b))
}

// loadCert reads this device's certificate, or makes one (RSA 2048,
// self-signed, as LocalSend's) and keeps it in file (private), so the
// device stays the same between starts. file "" makes one each time.
func loadCert(file string) (tls.Certificate, error) {
	if file != "" {
		if c, err := tls.LoadX509KeyPair(file, file); err == nil {
			if leaf, err := x509.ParseCertificate(c.Certificate[0]); err == nil && time.Now().Before(leaf.NotAfter.Add(-24*time.Hour)) {
				return c, nil
			}
		}
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "TwinFM"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	if file != "" {
		os.MkdirAll(filepath.Dir(file), 0o700)
		b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		b = append(b, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})...)
		os.WriteFile(file, b, 0o600)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// The errors of sending.
var (
	ErrRejected = errors.New("the receiver declined")
	ErrPIN      = errors.New("the receiver asks for a PIN, or the PIN is wrong")
	ErrBusy     = errors.New("the receiver is busy with another transfer")
	ErrTooMany  = errors.New("the receiver got too many requests; try again shortly")
	ErrWrongKey = errors.New("the receiver's certificate is not the one it announced")
	ErrChecksum = errors.New("the file arrived damaged (checksum)")
)

// safeRel makes a received name safe: a relative path (LocalSend sends
// folders as "folder/file"), no "..", no drive, no names Windows refuses.
func safeRel(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	var parts []string
	for _, p := range strings.Split(name, "/") {
		p = strings.Map(func(r rune) rune {
			if r < 32 || strings.ContainsRune(`<>:"|?*`, r) {
				return '_'
			}
			return r
		}, strings.TrimSpace(p))
		p = strings.TrimRight(p, ". ")
		if p == "" || p == "." || p == ".." {
			continue
		}
		base := strings.ToUpper(strings.SplitN(p, ".", 2)[0])
		switch base {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3":
			p = "_" + p
		}
		if len(p) > 200 {
			p = p[:200]
		}
		parts = append(parts, p)
	}
	if len(parts) > 32 {
		parts = parts[len(parts)-32:]
	}
	if len(parts) == 0 {
		return "file"
	}
	return filepath.Join(parts...)
}

// freeName: dir/rel, or "name (2).ext" if it is taken.
func freeName(dir, rel string, taken map[string]bool) string {
	p := filepath.Join(dir, rel)
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); err != nil && !taken[p] {
			return p
		}
		p = base + " (" + itoa(i) + ")" + ext
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}
