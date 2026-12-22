package verify

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// sum runs the system's sha256sum / md5sum, an independent check.
func sum(t *testing.T, tool, p string) string {
	out, err := exec.Command(tool, p).Output()
	if err != nil {
		t.Skip(tool + " missing")
	}
	// GNU marks a line whose name has a backslash (any Windows path) with one
	return strings.TrimPrefix(strings.Fields(string(out))[0], `\`)
}

func TestChecksums(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "tool-1.0.tar.gz")
	os.WriteFile(f, []byte("pretend release"), 0o644)
	sha := sum(t, "sha256sum", f)
	md := sum(t, "md5sum", f)
	ctx := context.Background()
	if got, _ := HashFile(ctx, f, SHA256); got != sha {
		t.Fatalf("sha256 %s, sha256sum %s", got, sha)
	}
	os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(strings.Repeat("0", 64)+"  other.zip\n"+sha+" *./tool-1.0.tar.gz\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "CHECKSUMS.txt"), []byte("MD5 (tool-1.0.tar.gz) = "+md+"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "tool-1.0.tar.gz.sha256"), []byte(strings.ToUpper(sha)+"\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "README.md"), []byte(sha+"  tool-1.0.tar.gz\n"), 0o644) // not a sums file
	fs := FindSums(f)
	if len(fs) != 3 || fs[2].Alg != MD5 || !fs[2].Alg.Weak() {
		t.Fatalf("%+v", fs)
	}
	for _, x := range fs {
		c, err := CheckHash(ctx, f, x.Hash, x.From)
		if err != nil || !c.Matches {
			t.Errorf("%s: %+v %v", x.From, c, err)
		}
	}
	// a pasted hash, with a prefix and spaces
	c, err := CheckHash(ctx, f, "sha256: "+strings.ToUpper(sha[:32])+" "+sha[32:], "")
	if err != nil || !c.Matches || c.Alg != SHA256 {
		t.Errorf("%+v %v", c, err)
	}
	bad := "1" + sha[1:]
	if c, _ := CheckHash(ctx, f, bad, ""); c.Matches {
		t.Error("a wrong hash matched")
	}
	if _, err := CheckHash(ctx, f, "not a hash", ""); err == nil {
		t.Error("nonsense taken")
	}
}

func TestParseSums(t *testing.T) {
	h := strings.Repeat("ab", 32)
	ss := ParseSums("-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA256\n\n" + h + "  a b.iso\nSHA512 (x) = " + strings.Repeat("c", 128) + "\nSHA256 (y) = " + strings.Repeat("d", 32) + "\n")
	if len(ss) != 2 || ss[0].Name != "a b.iso" || ss[1].Alg != SHA512 {
		t.Errorf("%+v", ss) // the SHA256 line with a 32-character hash is wrong and skipped
	}
}

func TestMinisign(t *testing.T) {
	pub, _ := os.ReadFile("testdata/test.pub")
	key, err := ParseMinisignKey(string(pub))
	if err != nil || key.IDString() != "D2C3DA1DF9F63886" {
		t.Fatalf("%v %s", err, key.IDString())
	}
	for _, c := range []struct {
		file, comment string
		pre           bool
	}{
		{"testdata/release.tar", "TwinFM test release", true},
		{"testdata/legacy.tar", "legacy test", false},
	} {
		sig, _ := os.ReadFile(c.file + ".minisig")
		r, err := VerifyMinisign(key, string(sig), c.file)
		if err != nil || r.TrustedComment != c.comment || r.Prehashed != c.pre {
			t.Errorf("%s: %+v %v", c.file, r, err)
		}
	}
	// a changed file, a changed comment, another key
	dir := t.TempDir()
	data, _ := os.ReadFile("testdata/release.tar")
	os.WriteFile(filepath.Join(dir, "release.tar"), append(data, '!'), 0o644)
	sig, _ := os.ReadFile("testdata/release.tar.minisig")
	if _, err := VerifyMinisign(key, string(sig), filepath.Join(dir, "release.tar")); !errors.Is(err, ErrBadSignature) {
		t.Errorf("changed file: %v", err)
	}
	forged := strings.Replace(string(sig), "TwinFM test release", "TwinFM test release 2", 1)
	if _, err := VerifyMinisign(key, forged, "testdata/release.tar"); err == nil {
		t.Error("a changed trusted comment passed")
	}
	other := key
	other.ID++
	if _, err := VerifyMinisign(other, string(sig), "testdata/release.tar"); !errors.Is(err, ErrWrongKey) {
		t.Errorf("other key: %v", err)
	}
	if _, err := ParseMinisignKey("untrusted comment: x\nnot base64!"); err == nil {
		t.Error("nonsense key taken")
	}
	if g, m := Signatures("testdata/release.tar"); len(g) != 0 || len(m) != 1 {
		t.Errorf("%v %v", g, m)
	}
}

func TestGPG(t *testing.T) {
	bin := GPGBin()
	if bin == "" || runtime.GOOS == "windows" {
		t.Skip("no gpg")
	}
	home := filepath.Join(t.TempDir(), "g") // a short path: gpg-agent's socket
	os.Mkdir(home, 0o700)
	env := []string{"GNUPGHOME=" + home}
	run := func(args ...string) {
		t.Helper()
		c := exec.Command(bin, append([]string{"--batch", "--pinentry-mode", "loopback", "--passphrase", ""}, args...)...)
		c.Env = append(os.Environ(), env...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("gpg %v: %v %s", args, err, out)
		}
	}
	defer func() {
		c := exec.Command("gpgconf", "--kill", "gpg-agent")
		c.Env = append(os.Environ(), env...)
		c.Run()
	}()
	run("--quick-gen-key", "TwinFM Test <test@example.invalid>", "ed25519", "sign", "never")
	dir := t.TempDir()
	f := filepath.Join(dir, "app.bin")
	os.WriteFile(f, []byte("signed bytes"), 0o644)
	run("--detach-sign", "--armor", "-o", f+".asc", f)
	ctx := context.Background()
	r, err := VerifyGPG(ctx, bin, f+".asc", f, env)
	if err != nil || r.Status != GPGGood || !strings.Contains(r.Signer, "TwinFM Test") || len(r.Fingerprint) != 40 || r.Trust != "ultimate" {
		t.Fatalf("%+v %v", r, err)
	}
	os.WriteFile(f, []byte("signed bytes, changed"), 0o644)
	if r, _ := VerifyGPG(ctx, bin, f+".asc", f, env); r.Status != GPGBad {
		t.Errorf("changed: %+v", r)
	}
	// someone without the key
	empty := filepath.Join(t.TempDir(), "e")
	os.Mkdir(empty, 0o700)
	os.WriteFile(f, []byte("signed bytes"), 0o644)
	r, _ = VerifyGPG(ctx, bin, f+".asc", f, []string{"GNUPGHOME=" + empty})
	if r.Status != GPGNoKey || r.KeyID == "" {
		t.Errorf("no key: %+v", r)
	}
	c := exec.Command("gpgconf", "--kill", "gpg-agent")
	c.Env = append(os.Environ(), "GNUPGHOME="+empty)
	c.Run()
}

func TestOrigin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("xattrs: Linux")
	}
	f := filepath.Join(t.TempDir(), "x")
	os.WriteFile(f, nil, 0o644)
	if err := exec.Command("setfattr", "-n", "user.xdg.origin.url", "-v", "https://example.invalid/x", f).Run(); err != nil {
		t.Skip("setfattr / user xattrs not available here")
	}
	if u, r := Origin(f); u != "https://example.invalid/x" || r != "" {
		t.Errorf("%q %q", u, r)
	}
}
