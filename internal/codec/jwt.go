package codec

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"math"
	"math/big"
	"regexp"
	"strings"
	"time"
)

// weakSecrets are HMAC keys seen again and again in tokens: the jwt.io
// example, framework samples, the usual passwords.
var weakSecrets = []string{"your-256-bit-secret", "your-384-bit-secret", "your-512-bit-secret", "secret", "secretkey", "secret_key", "secret-key",
	"mysecret", "my_secret", "supersecret", "s3cr3t", "password", "passw0rd", "123456", "12345678", "changeme", "change_me", "jwt", "jwtsecret",
	"jwt_secret", "jwt-secret", "key", "test", "testing", "admin", "qwerty", "default", "development", "dev", "example", "token", "hello", "abc123",
	"shhhhh", "keyboard cat", "your_jwt_secret", "JWT_SECRET", "SECRET_KEY", ""}

// JWTTexts are the notes, for the translations.
var JWTTexts = []string{
	"Header", "Claims", "Notes",
	"not signed (alg none): anyone can write such a token",
	"the signature matches the key",
	"the signature does NOT match the key",
	"signed with the well-known secret %q: anyone can forge tokens",
	"no well-known secret signs it (%d tried)",
	"signed with a public key algorithm (%s): put the issuer's public key (PEM) in the key field to check it",
	"the key is not a public key of the right kind for %s",
	"encrypted (JWE): only the header can be read",
	"the token carries its own key (jwk): a server that trusts it can be fooled",
	"the header points to a key on the web (%s: %s): a server that fetches it can be fooled",
	"expired %s (%s ago)",
	"valid until %s (%s more)",
	"never expires (no exp)",
	"not valid before %s",
	"issued %s",
	"%s: not a token: %v",
	"the signature algorithm %q is not known here",
}

func b64u(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func when(v any) (time.Time, bool) {
	f, ok := v.(float64)
	if !ok || math.IsInf(f, 0) || math.IsNaN(f) {
		return time.Time{}, false
	}
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)), true
}

func pretty(b []byte) string {
	var out bytes.Buffer
	if json.Indent(&out, b, "", "  ") != nil {
		return string(b)
	}
	return out.String()
}

var jwtNow = time.Now

var pemLine = regexp.MustCompile(`-----BEGIN ([A-Z ]+)-----(.*?)-----END [A-Z ]+-----`)

func span(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

func hmacHash(alg string) func() hash.Hash {
	switch alg {
	case "HS256":
		return sha256.New
	case "HS384":
		return sha512.New384
	case "HS512":
		return sha512.New
	}
	return nil
}

// verifyPublic checks an RS*, PS*, ES* or EdDSA signature with a PEM key
// (a public key or a certificate).
func verifyPublic(alg, pemKey string, signed, sig []byte) (bool, error) {
	blk, _ := pem.Decode([]byte(pemKey))
	if blk == nil {
		// pasted into a one-line field: the line breaks became spaces
		m := pemLine.FindStringSubmatch(pemKey)
		if m == nil {
			return false, errors.New("no PEM block")
		}
		der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(m[2]), ""))
		if err != nil {
			return false, err
		}
		blk = &pem.Block{Type: m[1], Bytes: der}
	}
	var pub any
	var err error
	if blk.Type == "CERTIFICATE" {
		var c *x509.Certificate
		if c, err = x509.ParseCertificate(blk.Bytes); err == nil {
			pub = c.PublicKey
		}
	} else if pub, err = x509.ParsePKIXPublicKey(blk.Bytes); err != nil {
		pub, err = x509.ParsePKCS1PublicKey(blk.Bytes)
	}
	if err != nil {
		return false, err
	}
	var h crypto.Hash
	switch alg[2:] {
	case "256":
		h = crypto.SHA256
	case "384":
		h = crypto.SHA384
	case "512":
		h = crypto.SHA512
	default:
		if alg != "EdDSA" {
			return false, errors.New("unknown hash")
		}
	}
	digest := func() []byte { hh := h.New(); hh.Write(signed); return hh.Sum(nil) }
	switch k := pub.(type) {
	case *rsa.PublicKey:
		switch alg[:2] {
		case "RS":
			return rsa.VerifyPKCS1v15(k, h, digest(), sig) == nil, nil
		case "PS":
			return rsa.VerifyPSS(k, h, digest(), sig, nil) == nil, nil
		}
	case *ecdsa.PublicKey:
		if alg[:2] == "ES" && len(sig)%2 == 0 {
			r, s := new(big.Int).SetBytes(sig[:len(sig)/2]), new(big.Int).SetBytes(sig[len(sig)/2:])
			return ecdsa.Verify(k, digest(), r, s), nil
		}
	case ed25519.PublicKey:
		if alg == "EdDSA" {
			return ed25519.Verify(k, signed, sig), nil
		}
	}
	return false, errors.New("wrong kind of key")
}

// JWTText reads a JSON Web Token: its header and claims as JSON, then
// notes on its signature and times. key, if given, is the HMAC secret or
// the PEM public key to check the signature with.
func JWTText(in []byte, key string, tr func(string) string) (string, error) {
	tok := strings.TrimSpace(string(in))
	tok = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(tok, "Bearer "), "bearer "))
	parts := strings.Split(tok, ".")
	if len(parts) != 3 && len(parts) != 5 {
		return "", fmt.Errorf(tr("%s: not a token: %v"), "JWT", fmt.Sprintf("%d parts", len(parts)))
	}
	hb, err := b64u(parts[0])
	var hdr map[string]any
	if err == nil {
		err = json.Unmarshal(hb, &hdr)
	}
	if err != nil {
		return "", fmt.Errorf(tr("%s: not a token: %v"), "JWT", err)
	}
	var b strings.Builder
	var notes []string
	note := func(mark, format string, a ...any) { notes = append(notes, mark+" "+fmt.Sprintf(tr(format), a...)) }
	fmt.Fprintf(&b, "%s:\n%s\n", tr("Header"), pretty(hb))
	alg, _ := hdr["alg"].(string)
	if _, ok := hdr["jwk"]; ok {
		note("!", "the token carries its own key (jwk): a server that trusts it can be fooled")
	}
	for _, k := range []string{"jku", "x5u"} {
		if u, ok := hdr[k].(string); ok {
			note("!", "the header points to a key on the web (%s: %s): a server that fetches it can be fooled", k, u)
		}
	}
	if len(parts) == 5 {
		note("i", "encrypted (JWE): only the header can be read")
	} else {
		pb, err := b64u(parts[1])
		var claims map[string]any
		if err == nil {
			err = json.Unmarshal(pb, &claims)
		}
		if err != nil {
			return "", fmt.Errorf(tr("%s: not a token: %v"), "JWT", err)
		}
		fmt.Fprintf(&b, "\n%s:\n%s\n", tr("Claims"), pretty(pb))
		now := jwtNow()
		if t, ok := when(claims["exp"]); ok {
			if t.Before(now) {
				note("!", "expired %s (%s ago)", t.Local().Format("2006-01-02 15:04:05"), span(now.Sub(t)))
			} else {
				note("✓", "valid until %s (%s more)", t.Local().Format("2006-01-02 15:04:05"), span(t.Sub(now)))
			}
		} else {
			note("!", "never expires (no exp)")
		}
		if t, ok := when(claims["nbf"]); ok && t.After(now) {
			note("!", "not valid before %s", t.Local().Format("2006-01-02 15:04:05"))
		}
		if t, ok := when(claims["iat"]); ok {
			note("i", "issued %s", t.Local().Format("2006-01-02 15:04:05"))
		}
		signed := []byte(parts[0] + "." + parts[1])
		sig, _ := b64u(parts[2])
		switch {
		case strings.EqualFold(alg, "none"):
			note("✗", "not signed (alg none): anyone can write such a token")
		case hmacHash(alg) != nil:
			mac := func(k string) bool {
				m := hmac.New(hmacHash(alg), []byte(k))
				m.Write(signed)
				return hmac.Equal(m.Sum(nil), sig)
			}
			if key != "" {
				if mac(key) {
					note("✓", "the signature matches the key")
				} else {
					note("✗", "the signature does NOT match the key")
				}
			}
			found := false
			for _, w := range weakSecrets {
				if mac(w) {
					note("✗", "signed with the well-known secret %q: anyone can forge tokens", w)
					found = true
					break
				}
			}
			if !found {
				note("i", "no well-known secret signs it (%d tried)", len(weakSecrets))
			}
		case len(alg) == 5 && (alg[:2] == "RS" || alg[:2] == "PS" || alg[:2] == "ES") || alg == "EdDSA":
			if strings.HasPrefix(strings.TrimSpace(key), "-----BEGIN") {
				ok, err := verifyPublic(alg, strings.TrimSpace(key), signed, sig)
				switch {
				case err != nil:
					note("!", "the key is not a public key of the right kind for %s", alg)
				case ok:
					note("✓", "the signature matches the key")
				default:
					note("✗", "the signature does NOT match the key")
				}
			} else {
				note("i", "signed with a public key algorithm (%s): put the issuer's public key (PEM) in the key field to check it", alg)
			}
		default:
			note("!", "the signature algorithm %q is not known here", alg)
		}
	}
	fmt.Fprintf(&b, "\n%s:\n%s\n", tr("Notes"), strings.Join(notes, "\n"))
	return b.String(), nil
}
