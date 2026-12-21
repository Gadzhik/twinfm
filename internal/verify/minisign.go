package verify

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// minisign (Ed25519) signatures, the classic format: "Ed" signs the file
// itself (legacy), "ED" signs its BLAKE2b-512 hash. The newer post-quantum
// format is not read.

// MinisignKey is a minisign public key.
type MinisignKey struct {
	ID  uint64
	Key ed25519.PublicKey
}

// IDString is the key id as minisign prints it.
func (k MinisignKey) IDString() string { return fmt.Sprintf("%016X", k.ID) }

// ParseMinisignKey reads a public key: the base64 line, or a .pub file's
// text (with its "untrusted comment:" line).
func ParseMinisignKey(text string) (MinisignKey, error) {
	var line string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "untrusted comment:") {
			line = l
			break
		}
	}
	b, err := base64.StdEncoding.DecodeString(line)
	if err != nil || len(b) != 42 || string(b[:2]) != "Ed" {
		return MinisignKey{}, errors.New("not a minisign public key (RWS… in base64)")
	}
	return MinisignKey{ID: binary.LittleEndian.Uint64(b[2:10]), Key: ed25519.PublicKey(b[10:42])}, nil
}

// MinisignResult is a verified signature.
type MinisignResult struct {
	KeyID          string
	TrustedComment string // signed with the file: often its name and time
	Prehashed      bool
}

var (
	ErrWrongKey     = errors.New("the signature was made with another key")
	ErrBadSignature = errors.New("the signature does not match the file: it was changed, or the signature is not for it")
)

// VerifyMinisign checks file against a .minisig signature and a key.
func VerifyMinisign(key MinisignKey, sigText string, file string) (MinisignResult, error) {
	sc := bufio.NewScanner(strings.NewReader(sigText))
	var lines []string
	for sc.Scan() {
		lines = append(lines, strings.TrimRight(sc.Text(), "\r"))
	}
	if len(lines) < 4 || !strings.HasPrefix(lines[0], "untrusted comment:") || !strings.HasPrefix(lines[2], "trusted comment: ") {
		return MinisignResult{}, errors.New("not a minisign signature")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[1]))
	if err != nil || len(sig) != 74 {
		return MinisignResult{}, errors.New("not a minisign signature (or the newer post-quantum kind, not read)")
	}
	alg := string(sig[:2])
	if alg != "Ed" && alg != "ED" {
		return MinisignResult{}, fmt.Errorf("unknown minisign signature kind %q", alg)
	}
	if id := binary.LittleEndian.Uint64(sig[2:10]); id != key.ID {
		return MinisignResult{}, fmt.Errorf("%w (%016X, the key is %s)", ErrWrongKey, id, key.IDString())
	}
	f, err := os.Open(file)
	if err != nil {
		return MinisignResult{}, err
	}
	defer f.Close()
	var msg []byte
	if alg == "ED" {
		h, _ := blake2b.New512(nil)
		if _, err := io.Copy(h, f); err != nil {
			return MinisignResult{}, err
		}
		msg = h.Sum(nil)
	} else {
		if msg, err = io.ReadAll(f); err != nil {
			return MinisignResult{}, err
		}
	}
	if !ed25519.Verify(key.Key, msg, sig[10:]) {
		return MinisignResult{}, ErrBadSignature
	}
	// the trusted comment is signed together with the signature
	trusted := strings.TrimPrefix(lines[2], "trusted comment: ")
	global, err := base64.StdEncoding.DecodeString(strings.TrimSpace(lines[3]))
	if err != nil || len(global) != 64 {
		return MinisignResult{}, errors.New("the signature's comment signature is damaged")
	}
	if !ed25519.Verify(key.Key, bytes.Join([][]byte{sig[10:], []byte(trusted)}, nil), global) {
		return MinisignResult{}, errors.New("the trusted comment was changed")
	}
	return MinisignResult{KeyID: key.IDString(), TrustedComment: trusted, Prehashed: alg == "ED"}, nil
}
