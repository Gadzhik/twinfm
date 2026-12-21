// Package agecrypt encrypts and decrypts files in the age format
// (age-encryption.org/v1), with a password or with public keys (age's
// own and SSH ones), on any file system the panels show. A file made
// here opens with the age and rage programs, and theirs open here.
package agecrypt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"filippo.io/age"
	"filippo.io/age/agessh"
	"golang.org/x/crypto/ssh"

	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

// Ext is the name ending of an encrypted file.
const Ext = ".age"

// Kind of an encrypted file: how it opens.
type Kind int

const (
	NotAge   Kind = iota
	Password      // a password (scrypt)
	Keys          // a private key: age's own or an SSH one
)

const magic = "age-encryption.org/v1\n"

// KindOf reads a file's header: whether it is age, and with what it opens.
// A password file has one "-> scrypt" stanza and nothing else (age's rule).
func KindOf(header []byte) Kind {
	if !bytes.HasPrefix(header, []byte(magic)) {
		return NotAge
	}
	if bytes.Contains(header, []byte("\n-> scrypt ")) {
		return Password
	}
	return Keys
}

// ReadKind reads the start of a file and tells its kind.
func ReadKind(f vfs.FS, p string) (Kind, error) {
	r, err := f.Open(p)
	if err != nil {
		return NotAge, err
	}
	defer r.Close()
	b := make([]byte, 512)
	n, _ := io.ReadFull(r, b)
	return KindOf(b[:n]), nil
}

// MinPassword is the shortest password taken: scrypt slows guessing, it
// cannot save a short password.
const MinPassword = 10

// PasswordRecipient encrypts with a password.
func PasswordRecipient(pw string) (age.Recipient, error) {
	if len([]rune(pw)) < MinPassword {
		return nil, fmt.Errorf("the password is shorter than %d characters", MinPassword)
	}
	return age.NewScryptRecipient(pw)
}

// ParseRecipients reads public keys, one a line: age1…, ssh-ed25519 and
// ssh-rsa (as in .pub and authorized_keys files); "#" lines and empty
// ones are skipped. Each bad line is named.
func ParseRecipients(text string) ([]age.Recipient, error) {
	var out []age.Recipient
	var bad []string
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	n := 0
	for sc.Scan() {
		n++
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		var r age.Recipient
		var err error
		switch {
		case strings.HasPrefix(l, "age1"):
			r, err = age.ParseX25519Recipient(l)
		case strings.HasPrefix(l, "ssh-"):
			r, err = agessh.ParseRecipient(l)
		default:
			err = errors.New("not a public key (age1… or ssh-ed25519 / ssh-rsa)")
		}
		if err != nil {
			bad = append(bad, fmt.Sprintf("line %d: %v", n, err))
			continue
		}
		out = append(out, r)
	}
	if len(bad) > 0 {
		return nil, errors.New(strings.Join(bad, "; "))
	}
	if len(out) == 0 {
		return nil, errors.New("no public key given")
	}
	return out, nil
}

// ErrNeedsPassphrase: the SSH key is encrypted; pass its passphrase.
var ErrNeedsPassphrase = errors.New("the key is protected by a passphrase")

// ParseIdentities reads private keys: an age key file (AGE-SECRET-KEY-…
// lines) or an SSH private key (ed25519 or RSA). An encrypted SSH key
// needs its passphrase: passphrase is called when one is needed (nil
// gives ErrNeedsPassphrase).
func ParseIdentities(data []byte, passphrase func() ([]byte, error)) ([]age.Identity, error) {
	if bytes.Contains(data, []byte("AGE-SECRET-KEY-")) {
		return age.ParseIdentities(bytes.NewReader(data))
	}
	if !bytes.Contains(data, []byte("PRIVATE KEY")) {
		return nil, errors.New("not a private key (an age key file or an SSH private key)")
	}
	id, err := agessh.ParseIdentity(data)
	if err == nil {
		return []age.Identity{id}, nil
	}
	var missing *ssh.PassphraseMissingError
	if !errors.As(err, &missing) {
		return nil, err
	}
	if missing.PublicKey == nil {
		return nil, errors.New("this encrypted SSH key has no public key in it: convert it with ssh-keygen -p -o")
	}
	if passphrase == nil {
		return nil, ErrNeedsPassphrase
	}
	eid, err := agessh.NewEncryptedSSHIdentity(missing.PublicKey, data, passphrase)
	if err != nil {
		return nil, err
	}
	return []age.Identity{eid}, nil
}

// counter counts bytes for the progress bar.
type counter struct {
	w  io.Writer
	pr *ops.Progress
}

func (c counter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	if c.pr != nil {
		c.pr.DoneBytes.Add(int64(n))
	}
	return n, err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
	pr  *ops.Progress
}

func (c ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	if c.pr != nil {
		if err := c.pr.Wait(c.ctx); err != nil { // paused
			return 0, err
		}
	}
	return c.r.Read(b)
}

// EncryptFile writes src encrypted to dst (which must not exist). A
// partial dst is removed on failure.
func EncryptFile(ctx context.Context, f vfs.FS, src, dst string, rs []age.Recipient, pr *ops.Progress) error {
	return transform(ctx, f, src, dst, pr, func(in io.Reader, out io.Writer) error {
		w, err := age.Encrypt(out, rs...)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, in); err != nil {
			return err
		}
		return w.Close()
	})
}

// ErrWrongKey: none of the keys or the password opens the file.
var ErrWrongKey = errors.New("the password or key does not open this file")

// DecryptFile writes src decrypted to dst (which must not exist). age
// checks every 64 KB piece: a changed file fails there, and the partial
// dst is removed.
func DecryptFile(ctx context.Context, f vfs.FS, src, dst string, ids []age.Identity, pr *ops.Progress) error {
	return transform(ctx, f, src, dst, pr, func(in io.Reader, out io.Writer) error {
		r, err := age.Decrypt(in, ids...)
		if err != nil {
			var none *age.NoIdentityMatchError
			if errors.As(err, &none) || strings.Contains(err.Error(), "incorrect passphrase") {
				return ErrWrongKey
			}
			return err
		}
		if _, err := io.Copy(out, r); err != nil {
			return fmt.Errorf("the file is damaged or was changed: %w", err)
		}
		return nil
	})
}

// DecryptBytes decrypts a small file in memory (to view it without
// writing the plain text anywhere).
func DecryptBytes(data []byte, ids []age.Identity) ([]byte, error) {
	r, err := age.Decrypt(bytes.NewReader(data), ids...)
	if err != nil {
		var none *age.NoIdentityMatchError
		if errors.As(err, &none) || strings.Contains(err.Error(), "incorrect passphrase") {
			return nil, ErrWrongKey
		}
		return nil, err
	}
	return io.ReadAll(r)
}

// ErrExists: the file to write is there already.
var ErrExists = errors.New("already exists")

func transform(ctx context.Context, f vfs.FS, src, dst string, pr *ops.Progress, do func(io.Reader, io.Writer) error) error {
	if _, err := f.Stat(dst); err == nil {
		return fmt.Errorf("%s %w", vfs.Base(dst), ErrExists)
	}
	in, err := f.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if pr != nil {
		pr.SetCurrent(vfs.Base(src))
	}
	out, err := f.Create(dst)
	if err != nil {
		return err
	}
	err = do(ctxReader{ctx, in, pr}, counter{out, pr})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		f.Remove(dst)
		return err
	}
	if pr != nil {
		pr.DoneFiles.Add(1)
	}
	return nil
}

// PlainName is the name a decrypted file gets: without ".age".
func PlainName(name string) string {
	if strings.HasSuffix(strings.ToLower(name), Ext) && len(name) > len(Ext) {
		return name[:len(name)-len(Ext)]
	}
	return name + ".decrypted"
}
