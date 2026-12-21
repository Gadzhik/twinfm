//go:build !windows

package permaudit

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
)

func key(t *testing.T, p string, k any, pass string, mode os.FileMode) {
	t.Helper()
	var b *pem.Block
	var err error
	if pass == "" {
		b, err = ssh.MarshalPrivateKey(k, "test")
	} else {
		b, err = ssh.MarshalPrivateKeyWithPassphrase(k, "test", []byte(pass))
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, pem.EncodeToMemory(b), mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(p, mode)
}

func has(fs []Finding, path, problem string) (Finding, bool) {
	for _, f := range fs {
		if f.Path == path && f.Problem == problem {
			return f, true
		}
	}
	return Finding{}, false
}

func TestAudit(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	home := t.TempDir()
	os.Chmod(home, 0o755) // open to pass through: world-writable files count
	ssh := filepath.Join(home, ".ssh")
	os.Mkdir(ssh, 0o755)
	os.Chmod(ssh, 0o755)
	_, edKey, _ := ed25519.GenerateKey(rand.Reader)
	key(t, filepath.Join(ssh, "id_ed25519"), edKey, "", 0o644)
	_, edKey2, _ := ed25519.GenerateKey(rand.Reader)
	key(t, filepath.Join(ssh, "id_safe"), edKey2, "a passphrase", 0o600)
	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	key(t, filepath.Join(ssh, "id_old"), small, "", 0o600)
	os.WriteFile(filepath.Join(ssh, "authorized_keys"), []byte("ssh-ed25519 AAAA test\n"), 0o666)
	os.Chmod(filepath.Join(ssh, "authorized_keys"), 0o666)
	os.WriteFile(filepath.Join(home, ".netrc"), []byte("machine example.invalid login x password y\n"), 0o644)
	os.WriteFile(filepath.Join(home, "shared.txt"), nil, 0o666)
	os.Chmod(filepath.Join(home, "shared.txt"), 0o666)
	os.MkdirAll(filepath.Join(home, ".cache", "x"), 0o755)
	os.WriteFile(filepath.Join(home, ".cache", "x", "skip.txt"), nil, 0o666) // .cache is skipped
	os.Chmod(filepath.Join(home, ".cache", "x", "skip.txt"), 0o666)
	odd := filepath.Join(home, "bin", "helper")
	os.MkdirAll(filepath.Dir(odd), 0o755)
	os.WriteFile(odd, []byte("#!/bin/sh\n"), 0o755)
	os.Chmod(odd, 0o755|os.ModeSetuid)
	open := filepath.Join(t.TempDir(), "openbin")
	os.Mkdir(open, 0o777)
	os.Chmod(open, 0o777)
	linkToOk := filepath.Join(t.TempDir(), "ln")
	os.Symlink("/usr/bin", linkToOk) // a link (0777 itself) to a fine folder

	fs := Audit(Env{Home: home, Path: "/usr/bin::" + open + ":" + linkToOk})
	for _, c := range []struct {
		path, problem string
		fix           os.FileMode
	}{
		{ssh, SSHDirOpen, 0o700},
		{filepath.Join(ssh, "id_ed25519"), KeyReadable, 0o600},
		{filepath.Join(ssh, "id_ed25519"), KeyNoPassphrase, 0},
		{filepath.Join(ssh, "id_old"), KeyNoPassphrase, 0},
		{filepath.Join(ssh, "id_old"), KeyWeakRSA, 0},
		{filepath.Join(ssh, "authorized_keys"), AuthKeysOpen, 0o644},
		{filepath.Join(home, ".netrc"), CredReadable, 0o600},
		{filepath.Join(home, "shared.txt"), WorldWritable, 0o664},
		{odd, SetuidOdd, 0o755},
		{open, PathWritable, 0o755},
		{"", PathRelative, 0},
	} {
		f, ok := has(fs, c.path, c.problem)
		if !ok {
			t.Errorf("missing: %s %s", c.path, c.problem)
			continue
		}
		if f.Fix != c.fix {
			t.Errorf("%s %s: fix %v, want %v", c.path, c.problem, f.Fix, c.fix)
		}
	}
	for _, f := range fs {
		switch {
		case f.Path == filepath.Join(ssh, "id_safe"):
			t.Errorf("the protected key reported: %+v", f)
		case f.Path == linkToOk:
			t.Errorf("a link to /usr/bin reported: %+v", f)
		case filepath.Base(f.Path) == "skip.txt":
			t.Errorf(".cache walked: %+v", f)
		}
	}
	// fixing
	f, _ := has(fs, filepath.Join(ssh, "id_ed25519"), KeyReadable)
	if err := Fix(f); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(f.Path); info.Mode().Perm() != 0o600 {
		t.Errorf("fixed mode %v", info.Mode())
	}
	if _, ok := has(Audit(Env{Home: home}), f.Path, KeyReadable); ok {
		t.Error("still reported after the fix")
	}
	os.Chmod(odd, 0o755)
}

// In a home folder closed to others, a world-writable file is only
// noted.
func TestClosedHome(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	home := t.TempDir()
	os.Chmod(home, 0o700)
	p := filepath.Join(home, "lib.so")
	os.WriteFile(p, nil, 0o777)
	os.Chmod(p, 0o777)
	f, ok := has(Audit(Env{Home: home}), p, WorldWritable)
	if !ok || f.Severity != Info || f.Detail != ClosedHome {
		t.Errorf("%+v %v", f, ok)
	}
}
