package agecrypt

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"golang.org/x/crypto/ssh"

	"twinfm/internal/ops"
	"twinfm/internal/vfs"
)

func setup(t *testing.T, content []byte) (vfs.FS, string) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	return vfs.NewLocal(), vfs.FromOS(dir)
}

func roundTrip(t *testing.T, rs []age.Recipient, ids []age.Identity, want Kind) {
	t.Helper()
	content := bytes.Repeat([]byte("a line of notes\n"), 10000) // more than one 64 KB piece
	f, dir := setup(t, content)
	src, enc, dec := f.Join(dir, "notes.txt"), f.Join(dir, "notes.txt.age"), f.Join(dir, "notes.copy")
	var pr ops.Progress
	if err := EncryptFile(context.Background(), f, src, enc, rs, &pr); err != nil {
		t.Fatal(err)
	}
	if k, _ := ReadKind(f, enc); k != want {
		t.Errorf("kind %v", k)
	}
	if pr.DoneBytes.Load() <= int64(len(content)) || pr.DoneFiles.Load() != 1 {
		t.Errorf("progress %d %d", pr.DoneBytes.Load(), pr.DoneFiles.Load())
	}
	if err := DecryptFile(context.Background(), f, enc, dec, ids, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.FromSlash(dec))
	if !bytes.Equal(got, content) {
		t.Error("not the same after decrypting")
	}
	// the file to write is never overwritten
	if err := DecryptFile(context.Background(), f, enc, dec, ids, nil); !errors.Is(err, ErrExists) {
		t.Errorf("over an existing file: %v", err)
	}
}

func TestPassword(t *testing.T) {
	if _, err := PasswordRecipient("short"); err == nil {
		t.Error("a short password was taken")
	}
	r, err := PasswordRecipient("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := age.NewScryptIdentity("correct horse battery")
	roundTrip(t, []age.Recipient{r}, []age.Identity{id}, Password)
}

func TestAgeKey(t *testing.T) {
	k, _ := age.GenerateX25519Identity()
	rs, err := ParseRecipients("# my key\n\n" + k.Recipient().String() + "\n")
	if err != nil {
		t.Fatal(err)
	}
	ids, err := ParseIdentities([]byte("# created: now\n"+k.String()+"\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, rs, ids, Keys)
}

func sshKey(t *testing.T, passphrase string) (pub string, priv []byte) {
	pk, sk, _ := ed25519.GenerateKey(rand.Reader)
	var b *pem.Block
	var err error
	if passphrase == "" {
		b, err = ssh.MarshalPrivateKey(sk, "test")
	} else {
		b, err = ssh.MarshalPrivateKeyWithPassphrase(sk, "test", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	sp, _ := ssh.NewPublicKey(pk)
	return string(ssh.MarshalAuthorizedKey(sp)), pem.EncodeToMemory(b)
}

func TestSSHKey(t *testing.T) {
	pub, priv := sshKey(t, "")
	rs, err := ParseRecipients(pub)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := ParseIdentities(priv, nil)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, rs, ids, Keys)
}

func TestSSHKeyWithPassphrase(t *testing.T) {
	pub, priv := sshKey(t, "key pass phrase")
	if _, err := ParseIdentities(priv, nil); !errors.Is(err, ErrNeedsPassphrase) {
		t.Fatalf("no passphrase asked: %v", err)
	}
	asked := 0
	ids, err := ParseIdentities(priv, func() ([]byte, error) { asked++; return []byte("key pass phrase"), nil })
	if err != nil {
		t.Fatal(err)
	}
	rs, _ := ParseRecipients(pub)
	roundTrip(t, rs, ids, Keys)
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
}

func TestWrongKeyAndDamage(t *testing.T) {
	k, _ := age.GenerateX25519Identity()
	other, _ := age.GenerateX25519Identity()
	f, dir := setup(t, bytes.Repeat([]byte("x"), 200000))
	src, enc, dec := f.Join(dir, "notes.txt"), f.Join(dir, "notes.txt.age"), f.Join(dir, "out")
	if err := EncryptFile(context.Background(), f, src, enc, []age.Recipient{k.Recipient()}, nil); err != nil {
		t.Fatal(err)
	}
	if err := DecryptFile(context.Background(), f, enc, dec, []age.Identity{other}, nil); !errors.Is(err, ErrWrongKey) {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := os.Stat(filepath.FromSlash(dec)); err == nil {
		t.Error("a file was left after a wrong key")
	}
	// one byte changed in the second piece: the first is written, then
	// the failure; nothing may stay
	b, _ := os.ReadFile(filepath.FromSlash(enc))
	b[len(b)-100] ^= 1
	os.WriteFile(filepath.FromSlash(enc), b, 0o600)
	err := DecryptFile(context.Background(), f, enc, dec, []age.Identity{k}, nil)
	if err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("damaged: %v", err)
	}
	if _, err := os.Stat(filepath.FromSlash(dec)); err == nil {
		t.Error("a partial file was left")
	}
	if _, err := DecryptBytes(b, []age.Identity{k}); err == nil {
		t.Error("damaged bytes decrypted")
	}
}

func TestParse(t *testing.T) {
	if _, err := ParseRecipients("age1notakey\nhello\n"); err == nil || !strings.Contains(err.Error(), "line 1") || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("%v", err)
	}
	if _, err := ParseRecipients("# only a comment\n"); err == nil {
		t.Error("nothing given")
	}
	if _, err := ParseIdentities([]byte("hello"), nil); err == nil {
		t.Error("not a key")
	}
	if KindOf([]byte("PK\x03\x04")) != NotAge {
		t.Error("zip as age")
	}
	for in, want := range map[string]string{"a.txt.age": "a.txt", "B.AGE": "B", "x.bin": "x.bin.decrypted", ".age": ".age.decrypted"} {
		if got := PlainName(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestWrongPassword(t *testing.T) {
	f, dir := setup(t, []byte("secret notes\n"))
	src, enc, dec := f.Join(dir, "notes.txt"), f.Join(dir, "notes.txt.age"), f.Join(dir, "out")
	r, _ := PasswordRecipient("correct horse battery")
	if err := EncryptFile(context.Background(), f, src, enc, []age.Recipient{r}, nil); err != nil {
		t.Fatal(err)
	}
	wrong, _ := age.NewScryptIdentity("wrong horse battery")
	if err := DecryptFile(context.Background(), f, enc, dec, []age.Identity{wrong}, nil); !errors.Is(err, ErrWrongKey) {
		t.Errorf("wrong password: %v", err)
	}
	b, _ := os.ReadFile(filepath.FromSlash(enc))
	if _, err := DecryptBytes(b, []age.Identity{wrong}); !errors.Is(err, ErrWrongKey) {
		t.Errorf("in memory: %v", err)
	}
	right, _ := age.NewScryptIdentity("correct horse battery")
	if got, err := DecryptBytes(b, []age.Identity{right}); err != nil || string(got) != "secret notes\n" {
		t.Errorf("%q %v", got, err)
	}
}
