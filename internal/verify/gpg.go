package verify

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"

	"twinfm/internal/platform"
)

// GPG signatures are checked by gpg itself, against the keys the user
// has: a missing key is said, never fetched (a key fetched by the id the
// signature names would be whoever made the signature).

// GPGStatus is what gpg said of a signature.
type GPGStatus string

const (
	GPGGood    GPGStatus = "good"    // valid, by a key in the keyring
	GPGBad     GPGStatus = "bad"     // the file or the signature was changed
	GPGNoKey   GPGStatus = "nokey"   // the signer's public key is not in the keyring
	GPGExpired GPGStatus = "expired" // good, but the key or signature expired
	GPGRevoked GPGStatus = "revoked" // good, but the key was revoked
	GPGError   GPGStatus = "error"
)

// GPGResult is a checked signature.
type GPGResult struct {
	Status      GPGStatus
	KeyID       string
	Fingerprint string
	Signer      string // the key's user id
	// Trust is gpg's trust in the key: "" unknown, "marginal", "full",
	// "ultimate", "never". A good signature by an untrusted key only
	// proves the file is from whoever holds that key.
	Trust string
}

// GPGBin is gpg on PATH, or "".
func GPGBin() string {
	for _, n := range []string{"gpg", "gpg2"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

// VerifyGPG runs gpg --verify on a detached signature (or, sig == file,
// a clearsigned file). env adds to gpg's environment (tests: GNUPGHOME).
func VerifyGPG(ctx context.Context, bin, sig, file string, env []string) (GPGResult, error) {
	if bin == "" {
		return GPGResult{}, errors.New("gpg is not installed")
	}
	args := []string{"--batch", "--no-tty", "--status-fd", "1", "--verify", sig}
	if file != sig {
		args = append(args, file)
	}
	c := exec.CommandContext(ctx, bin, args...)
	c.Env = append(os.Environ(), env...)
	platform.HideWindow(c)
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	runErr := c.Run()
	r := ParseGPGStatus(out.String())
	if r.Status == "" {
		r.Status = GPGError
		msg := strings.TrimSpace(errb.String())
		if msg == "" && runErr != nil {
			msg = runErr.Error()
		}
		return r, errors.New(msg)
	}
	return r, nil
}

// ParseGPGStatus reads gpg's --status-fd lines.
func ParseGPGStatus(s string) GPGResult {
	var r GPGResult
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(strings.TrimPrefix(l, "[GNUPG:] "))
		if len(f) == 0 || !strings.HasPrefix(l, "[GNUPG:] ") {
			continue
		}
		rest := func(i int) string { return strings.Join(f[i:], " ") }
		switch f[0] {
		case "GOODSIG":
			if r.Status == "" {
				r.Status = GPGGood
			}
			if len(f) > 1 {
				r.KeyID, r.Signer = f[1], rest(2)
			}
		case "EXPSIG", "EXPKEYSIG":
			r.Status = GPGExpired
			if len(f) > 1 {
				r.KeyID, r.Signer = f[1], rest(2)
			}
		case "REVKEYSIG":
			r.Status = GPGRevoked
			if len(f) > 1 {
				r.KeyID, r.Signer = f[1], rest(2)
			}
		case "BADSIG":
			r.Status = GPGBad
			if len(f) > 1 {
				r.KeyID, r.Signer = f[1], rest(2)
			}
		case "ERRSIG":
			if r.Status == "" {
				r.Status = GPGError
			}
			if len(f) > 1 {
				r.KeyID = f[1]
			}
			if len(f) > 6 && f[6] == "9" {
				r.Status = GPGNoKey
			}
			if len(f) > 7 && f[7] != "-" {
				r.Fingerprint = f[7]
			}
		case "NO_PUBKEY":
			r.Status = GPGNoKey
			if len(f) > 1 {
				r.KeyID = f[1]
			}
		case "VALIDSIG":
			if len(f) > 1 {
				r.Fingerprint = f[1]
			}
		case "TRUST_UNDEFINED":
			r.Trust = ""
		case "TRUST_NEVER":
			r.Trust = "never"
		case "TRUST_MARGINAL":
			r.Trust = "marginal"
		case "TRUST_FULLY":
			r.Trust = "full"
		case "TRUST_ULTIMATE":
			r.Trust = "ultimate"
		}
	}
	return r
}
