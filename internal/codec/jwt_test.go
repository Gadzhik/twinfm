package codec

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"
	"time"
)

func enc(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

// token builds a JWT at run time (no whole tokens in the source).
func token(hdr, claims string, sign func([]byte) []byte) string {
	in := enc(hdr) + "." + enc(claims)
	return in + "." + base64.RawURLEncoding.EncodeToString(sign([]byte(in)))
}

func hs256(key string) func([]byte) []byte {
	return func(b []byte) []byte { m := hmac.New(sha256.New, []byte(key)); m.Write(b); return m.Sum(nil) }
}

func pubPEM(t *testing.T, k any) string {
	der, err := x509.MarshalPKIXPublicKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func notes(t *testing.T, tok, key string) string {
	t.Helper()
	s, err := JWTText([]byte(tok), key, func(s string) string { return s })
	if err != nil {
		t.Fatal(err)
	}
	return s[strings.Index(s, "Notes:"):]
}

func has(t *testing.T, s string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Errorf("no %q in\n%s", w, s)
		}
	}
}

func TestJWT(t *testing.T) {
	old := jwtNow
	jwtNow = func() time.Time { return time.Unix(1_800_000_000, 0) }
	defer func() { jwtNow = old }()
	hdr := `{"alg":"HS256","typ":"JWT"}`

	weak := token(hdr, `{"sub":"x","exp":1700000000}`, hs256("secret"))
	has(t, notes(t, "Bearer "+weak, ""), `well-known secret "secret"`, "expired", "1157d ago")
	has(t, notes(t, weak, "secret"), "✓ the signature matches the key")
	has(t, notes(t, weak, "other"), "does NOT match")

	strong := token(hdr, `{"sub":"x","exp":1900000000,"iat":1700000000}`, hs256("a long key nobody guesses 7f3a"))
	has(t, notes(t, strong, "a long key nobody guesses 7f3a"), "✓ the signature matches the key", "no well-known secret signs it", "valid until", "1157d more", "issued")

	has(t, notes(t, enc(`{"alg":"none"}`)+"."+enc(`{"sub":"x"}`)+".", ""), "alg none", "never expires")
	has(t, notes(t, token(`{"alg":"RS256","jku":"https://evil.example/k.json"}`, `{"nbf":1900000000,"exp":1900000001}`, func([]byte) []byte { return []byte{1} }), ""),
		"jku: https://evil.example/k.json", "not valid before", "put the issuer's public key")
	has(t, notes(t, token(`{"alg":"HS999"}`, `{}`, func([]byte) []byte { return nil }), ""), `"HS999" is not known`)

	// public keys
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	rs := token(`{"alg":"RS256"}`, `{}`, func(b []byte) []byte {
		h := sha256.Sum256(b)
		s, _ := rsa.SignPKCS1v15(rand.Reader, rk, 5, h[:]) // crypto.SHA256
		return s
	})
	has(t, notes(t, rs, pubPEM(t, &rk.PublicKey)), "✓ the signature matches the key")
	has(t, notes(t, rs, strings.ReplaceAll(pubPEM(t, &rk.PublicKey), "\n", " ")), "✓ the signature matches the key")
	rk2, _ := rsa.GenerateKey(rand.Reader, 2048)
	has(t, notes(t, rs, pubPEM(t, &rk2.PublicKey)), "does NOT match")
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	has(t, notes(t, rs, pubPEM(t, &ek.PublicKey)), "not a public key of the right kind for RS256")
	es := token(`{"alg":"ES256"}`, `{}`, func(b []byte) []byte {
		h := sha256.Sum256(b)
		r, s, _ := ecdsa.Sign(rand.Reader, ek, h[:])
		return append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	})
	has(t, notes(t, es, pubPEM(t, &ek.PublicKey)), "✓ the signature matches the key")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	ed := token(`{"alg":"EdDSA"}`, `{}`, func(b []byte) []byte { return ed25519.Sign(priv, b) })
	has(t, notes(t, ed, pubPEM(t, pub)), "✓ the signature matches the key")

	// encrypted, and not tokens
	s, err := JWTText([]byte(enc(`{"alg":"RSA-OAEP","enc":"A256GCM"}`)+".a.b.c.d"), "", func(s string) string { return s })
	if err != nil || !strings.Contains(s, "encrypted (JWE)") {
		t.Errorf("%v %s", err, s)
	}
	for _, bad := range []string{"", "a.b", "a.b.c", enc("{") + ".a.b"} {
		if _, err := JWTText([]byte(bad), "", func(s string) string { return s }); err == nil {
			t.Errorf("%q read as a token", bad)
		}
	}
}

func TestIdentifyHash(t *testing.T) {
	// made by mkpasswd, openssl passwd and the sum tools from a test password;
	// the rest are the shapes of hashcat's own examples
	for in, want := range map[string]string{
		"$y$j9T$HOJiA/bj5d3dwYx1CR262/$OuQgdo3c4HdFUPVbS4ni0GYl90KO9ZjfekkD/AXz5UB":                                               "yescrypt=36100",
		"$2b$05$JbVhN9JGv8hx3TgHTgb2DepyV3egDiqhYtr.C/HP.VawUpz0mwV6W":                                                            "bcrypt=3200",
		"$6$rounds=10000$4bGxTc7.dQ7zDRzS$yujhgcSTjlNb8McsMjNQQgOISsg2aCCiOWwpvktkZKdSHjPp7qUGHPKmpQsnWuAqzroDK.SlJU9ZXfbK32/IV1": "sha512crypt (Linux)=1800",
		"$5$s6clBcqXMVwASp0j$zMCTxXwMX/ndN5v/xXgqdKR1JCG/f.w45Vtq5iUJG2/":                                                         "sha256crypt (Linux)=7400",
		"$1$NYfZP/.o$2zCZgdXhIJwWoKcQQrEHM/":                                                                                      "md5crypt=500",
		"$apr1$lWofBb3o$flLO3Mrq8qYc8pmpE3SAz/":                                                                                   "Apache apr1 (htpasswd)=1600",
		"837a1c560574f8a0f0e8536ac2a32b8c":                                                                                        "MD5=0",
		"ac9bce5cb85818621fd10e44463a30945394033c":                                                                                "SHA-1=100",
		"efeedfae30aad25f0ad201923046c51e40a65030cdb4b85603897d6cdc2c7c38":                                                        "SHA-256=1400",
		"1262ee8a": "CRC32=11500",
		"$argon2id$v=19$m=65536,t=3,p=1$" + strings.Repeat("A", 22) + "$" + strings.Repeat("B", 43): "Argon2=34000",
		"$S$C" + strings.Repeat("a", 51):                            "Drupal 7=40020 (7900 in older hashcat)",
		"pbkdf2_sha256$10000$salt$" + strings.Repeat("A", 43) + "=": "Django (PBKDF2-SHA256)=40022 (10000 in older hashcat)",
	} {
		ns := IdentifyHash(in)
		if len(ns) == 0 || ns[0].name+"="+ns[0].hashcat != want {
			t.Errorf("%s: %v, want %s", in, ns, want)
		}
	}
	s, _ := HashText([]byte("not a hash"), func(s string) string { return s })
	if s != "Not a hash shape known here." {
		t.Error(s)
	}
	s, _ = HashText([]byte("837a1c560574f8a0f0e8536ac2a32b8c"), func(s string) string { return s })
	if !strings.Contains(s, "• NTLM — hashcat -m 1000 — Windows password") {
		t.Error(s)
	}
}
