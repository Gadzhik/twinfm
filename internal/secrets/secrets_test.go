package secrets

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/vfs"
)

// The made-up secrets are put together at run time, so that this file
// holds none of their shapes whole (scanners of pushed code would stop it).
func j(parts ...string) string { return strings.Join(parts, "") }

var (
	fakeGitHub = j("gh", "p_", "aB3dE5fG7hJ9kL1mN3pQ5rS7tU9vW1xY3zA5")
	fakeAWS    = j("AK", "IA", "QWERTY2345ABCDEF")
	fakeStripe = j("sk", "_live_", "4eC39HqLyjWDarjtT1zdp7dc")
	fakeKey    = j("-----BEGIN OPENSSH ", "PRIVATE KEY-----\n", strings.Repeat("b3BlbnNzaC1rZXktdjEAAAAA", 3))
	fakeRand   = "Zq8xT2vL9pK4wR7m"
)

func TestScanText(t *testing.T) {
	text := strings.Join([]string{
		"token: " + fakeGitHub,                                    // 1 sure
		"aws_access_key_id = " + fakeAWS,                          // 2 sure
		"STRIPE=" + fakeStripe,                                    // 3 sure
		"DB_PASSWORD=" + fakeRand,                                 // 4 a value of a secret's name
		"password = changeme123",                                  // 5 a placeholder
		"api_key: ${API_KEY}",                                     // 6 from the environment
		"secret = os.getenv(\"SECRET\")",                          // 8
		"token = getToken()",                                      // 8 code
		"password: hunter2hunter",                                 // 9 a word, not random
		"url: postgres://app:" + fakeRand + "@db.example.com/app", // 10 sure
		"url: https://user:password@example.com",                  // 11 a placeholder
		"aws: " + j("AKIA", "IOSFODNN7EXAMPLE"),                   // 12 AWS's documented example
		"session_secret = 'abcdefghijklmnop'",                     // 13 low entropy, no digits
		`"description": "PEM key. Example: -----BEGIN RSA ` + `PRIVATE KEY----- <key> -----END"`, // 14 no key in it
		"db: mongodb://myuser:mypass@localhost:40001/mydb",                                       // 15 an example's password
		"db: postgres://u:••••••••@db/x and postgres://user:пароль@host",                         // 16 a mask, a word
		fakeKey, // 17 sure, its body on 18
	}, "\n")
	got := ScanText("config/app.env", []byte(text))
	lines := map[int]Finding{}
	for _, f := range got {
		lines[f.Line] = f
		if strings.Contains(f.Shown, fakeGitHub) || strings.Contains(f.Shown, fakeRand) || strings.Contains(f.Shown, fakeStripe) {
			t.Errorf("shown whole: %+v", f)
		}
	}
	for _, n := range []int{1, 2, 3, 10, 17} {
		if f, ok := lines[n]; !ok || !f.Sure {
			t.Errorf("line %d: %+v", n, f)
		}
	}
	if f, ok := lines[4]; !ok || f.Sure || f.Rule != "value of DB_PASSWORD" {
		t.Errorf("line 4: %+v", f)
	}
	for _, n := range []int{5, 6, 7, 8, 9, 11, 12, 13, 14, 15, 16, 18} {
		if f, ok := lines[n]; ok {
			t.Errorf("line %d is no secret: %+v", n, f)
		}
	}
	if lines[1].Rule != "GitHub token" || !strings.HasPrefix(lines[1].Shown, "ghp_") || lines[1].Len != 40 {
		t.Errorf("%+v", lines[1])
	}
	if lines[1].Test {
		t.Error("config/ is no test folder")
	}
	if f := ScanText("internal/x/fixtures/keys.txt", []byte(fakeKey)); len(f) != 1 || !f[0].Test {
		t.Errorf("fixture: %+v", f)
	}
}

func TestByName(t *testing.T) {
	for name, want := range map[string]bool{"id_ed25519": true, "id_ed25519.pub": false, "cert.p12": true, "notes.txt": false, ".netrc": true} {
		if got := ByName(name) != ""; got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestScanDir(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".env", "GITHUB_TOKEN="+fakeGitHub+"\n")
	write("node_modules/pkg/test.js", "const k = '"+fakeStripe+"'\n") // others' code: skipped
	write("go.sum", "example.com/m v1.0.0 h1:"+fakeRand+"=\n")
	write("keys/id_rsa", fakeKey+"\n")
	write("keys/id_dsa", "an old key, its name tells\n")
	write("pic.bin", "\x00\x01"+fakeGitHub)
	var got []Finding
	if err := ScanDir(context.Background(), vfs.NewLocal(), dir, nil, func(f Finding) { got = append(got, f) }); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range got {
		names = append(names, f.Path+":"+f.Rule)
	}
	want := []string{".env:GitHub token", "keys/id_dsa:SSH private key", "keys/id_rsa:private key"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("got %v", names)
	}
}

func TestScanHistory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	date := "2026-01-02T10:00:00Z"
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		// a repository of its own: no user config, no hooks
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "README"), []byte("hello\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "deploy.sh"), []byte("#!/bin/sh\nexport TOKEN="+fakeGitHub+"\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "add")
	os.WriteFile(filepath.Join(dir, "deploy.sh"), []byte("#!/bin/sh\nexport TOKEN=$TOKEN\n"), 0o644)
	git("commit", "-q", "-am", "remove the token")
	// put back later: still reported once, at the commit that added it first
	os.WriteFile(filepath.Join(dir, "deploy.sh"), []byte("#!/bin/sh\n\nexport TOKEN="+fakeGitHub+"\n"), 0o644)
	date = "2026-03-04T10:00:00Z"
	git("commit", "-q", "-am", "back again")
	var got []Finding
	if err := ScanHistory(context.Background(), dir, func(f Finding) { got = append(got, f) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Path != "deploy.sh" || got[0].Line != 2 || got[0].Rule != "GitHub token" || got[0].Date != "2026-01-02" || len(got[0].Commit) != 40 {
		t.Errorf("%+v", got)
	}
}

func TestKeyBody(t *testing.T) {
	b64 := strings.Repeat("MIIEowIBAAKCAQEAy6ItnWZJ", 2)
	for s, want := range map[string]bool{
		"\n" + b64 + "\n":                                                true, // a .pem
		`\n` + b64[:30] + `\n` + b64[30:] + `"`:                          true, // in a JSON string
		"\\n\" +\n\t\"" + b64 + "\\n\"":                                  true, // joined in code
		"\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,0A1B\n\n" + b64: true,
		" <key> -----END RSA PRIVATE KEY-----":                           false, // an example
		"\n-----END PRIVATE KEY-----\n" + b64:                            false,
		`", "type": "string"`:                                            false,
	} {
		if keyBody(s) != want {
			t.Errorf("%q: %v", s[:min(len(s), 40)], !want)
		}
	}
}
