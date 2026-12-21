// Package secrets finds keys, tokens and passwords left in files and in a
// git repository's history, on this computer: nothing is sent anywhere,
// and a secret is never shown whole.
package secrets

import (
	"bytes"
	"crypto/sha256"
	"math"
	"path"
	"regexp"
	"strings"
)

// Finding is one secret found.
type Finding struct {
	Path   string  // the file, relative to the folder scanned
	Line   int     // 1-based; 0 for a file that is a secret by its name
	Rule   string  // what it is: "GitHub token", "private key"…
	Shown  string  // the secret's start: its known prefix and a few characters, then "…"; a key block's header; "" for a whole file
	Len    int     // the secret's length; 0 for a key block
	sum    [8]byte // of the whole secret: the same one found again
	Sure   bool    // a format of its own (a prefix, a key block); not sure: a value given to a name like "password"
	Commit string  // in a git history: the commit that added it
	Date   string  // and its date
	Test   bool    // in a test, example or fixture file: often fake
}

type rule struct {
	name    string
	re      *regexp.Regexp
	keyword string // a cheap check before the expression
	group   int    // the secret's group in re (0: all of it)
	keep    int    // characters of the secret shown
	check   func(s string) bool
}

// rules: formats with a prefix of their own, as their makers document
// them, so a match is very likely what it says.
var rules = []rule{
	{name: "private key", re: regexp.MustCompile(`-----BEGIN ((?:RSA|DSA|EC|OPENSSH|PGP|ENCRYPTED) )?PRIVATE KEY( BLOCK)?-----`), keyword: "PRIVATE KEY", keep: 40},
	{name: "AWS access key", re: regexp.MustCompile(`\b((?:AKIA|ASIA|ABIA|ACCA)[A-Z2-7]{16})\b`), keyword: "A", group: 1, keep: 8},
	{name: "GitHub token", re: regexp.MustCompile(`\b(gh[pousr]_[0-9A-Za-z]{36})\b`), keyword: "_", group: 1, keep: 8},
	{name: "GitHub token (fine-grained)", re: regexp.MustCompile(`\b(github_pat_[0-9A-Za-z_]{82})\b`), keyword: "github_pat_", group: 1, keep: 15},
	{name: "GitLab token", re: regexp.MustCompile(`\b(glpat-[0-9A-Za-z_-]{20,})`), keyword: "glpat-", group: 1, keep: 10},
	{name: "Slack token", re: regexp.MustCompile(`\b(xox[abposr]-[0-9A-Za-z-]{10,})`), keyword: "xox", group: 1, keep: 8},
	{name: "Slack webhook", re: regexp.MustCompile(`https://hooks\.slack\.com/services/T[0-9A-Z]{6,}/B[0-9A-Z]{6,}/[0-9A-Za-z]{20,}`), keyword: "hooks.slack.com", keep: 40},
	{name: "Stripe secret key", re: regexp.MustCompile(`\b((?:sk|rk)_live_[0-9A-Za-z]{20,})`), keyword: "_live_", group: 1, keep: 12},
	{name: "Google API key", re: regexp.MustCompile(`\b(AIza[0-9A-Za-z_-]{35})\b`), keyword: "AIza", group: 1, keep: 8},
	{name: "Anthropic API key", re: regexp.MustCompile(`\b(sk-ant-[a-z0-9]{2,10}-[0-9A-Za-z_-]{80,})`), keyword: "sk-ant-", group: 1, keep: 14},
	{name: "OpenAI API key", re: regexp.MustCompile(`\b(sk-(?:proj|svcacct|admin)-[0-9A-Za-z_-]{40,}|sk-[0-9A-Za-z]{20}T3BlbkFJ[0-9A-Za-z]{20})`), keyword: "sk-", group: 1, keep: 10},
	{name: "Hugging Face token", re: regexp.MustCompile(`\b(hf_[A-Za-z]{34})\b`), keyword: "hf_", group: 1, keep: 7},
	{name: "Telegram bot token", re: regexp.MustCompile(`\b(\d{6,12}:AA[0-9A-Za-z_-]{33})\b`), keyword: ":AA", group: 1, keep: 12},
	{name: "SendGrid key", re: regexp.MustCompile(`\b(SG\.[0-9A-Za-z_-]{22}\.[0-9A-Za-z_-]{43})\b`), keyword: "SG.", group: 1, keep: 8},
	{name: "npm token", re: regexp.MustCompile(`\b(npm_[0-9A-Za-z]{36})\b`), keyword: "npm_", group: 1, keep: 8},
	{name: "PyPI token", re: regexp.MustCompile(`\b(pypi-AgEIcHlwaS5vcmc[0-9A-Za-z_-]{50,})`), keyword: "pypi-", group: 1, keep: 10},
	{name: "DigitalOcean token", re: regexp.MustCompile(`\b(do[opr]_v1_[a-f0-9]{64})\b`), keyword: "_v1_", group: 1, keep: 10},
	{name: "Shopify token", re: regexp.MustCompile(`\b(shp(?:at|ca|pa|ss)_[a-fA-F0-9]{32})\b`), keyword: "shp", group: 1, keep: 9},
	{name: "Azure storage key", re: regexp.MustCompile(`AccountKey=([0-9A-Za-z+/]{86}==)`), keyword: "AccountKey=", group: 1, keep: 6},
	{name: "password in a link", re: regexp.MustCompile(`\b[a-z][a-z0-9+.-]{1,20}://[^\s:/@"'<>]{1,64}:([^\s/@"'<>]{3,128})@[0-9A-Za-z.-]+`), keyword: "://", group: 1, keep: 2, check: linkPassword},
}

// assignRe: a value given to a name that ends in a word for a secret
// (DB_PASSWORD, apiKey, client_secret; not tokenSize), in a config, an
// .env or code. Not sure: the value must look random.
var assignRe = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|apikey|access[_-]?key|secret[_-]?key|private[_-]?key))["']?\s*(?:=|:=|:|=>)\s*(["'` + "`" + `]?)([0-9A-Za-z][^\s"'` + "`" + `<>{}()\[\]$;,&|]{7,119})`)

// codeExts are program sources: in them a value is a string only in
// quotes; without, it is an expression (a name, a call).
var codeExts = map[string]bool{".go": true, ".rs": true, ".py": true, ".js": true, ".mjs": true, ".ts": true, ".tsx": true, ".jsx": true,
	".java": true, ".kt": true, ".scala": true, ".c": true, ".h": true, ".cc": true, ".cpp": true, ".hpp": true, ".cs": true, ".rb": true,
	".php": true, ".swift": true, ".dart": true, ".lua": true, ".pl": true}

var envNameRe = regexp.MustCompile(`^[A-Z0-9_]+$`)

// placeholders are values that stand for a secret in examples.
var placeholders = []string{"example", "changeme", "change_me", "your", "xxxx", "****", "<", "${", "{{", "%(", "placeholder", "dummy", "redacted", "secret", "password", "token", "foobar", "null", "none", "true", "false", "undefined", "process.env", "os.getenv", "getenv", "environ", "config.", "settings.", "env."}

// linkPassword: a password in a link is ASCII (not "пароль" or a mask
// like "••••") and no example's.
func linkPassword(s string) bool {
	for _, r := range s {
		if r > '~' {
			return false
		}
	}
	return notPlaceholder(s)
}

// keyBody tells whether base64 of a key comes right after a key block's
// header: on the next lines, or after "\n" in a JSON or code string;
// "Proc-Type:" and "DEK-Info:" lines of an encrypted key may come first.
func keyBody(s string) bool {
	s = strings.ReplaceAll(s, `\n`, "\n")
	run := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+' && run > 0, c == '/', c == '=':
			if run == 0 {
				// a header line "Name: value" is skipped whole
				if e := strings.IndexByte(s[i:], '\n'); e > 0 && strings.Contains(s[i:i+e], ": ") {
					i += e
					continue
				}
			}
			run++
			if run >= 40 {
				return true
			}
		case c == '\n', c == '\r', c == ' ', c == '\t', c == '"', c == '\'', c == '+', c == '`':
			// line breaks, quotes and joins of a key put in code
		default:
			return false
		}
	}
	return false
}

// linkPlaceholders are passwords of examples in links.
var linkPlaceholders = map[string]bool{"pass": true, "mypass": true, "passwd": true, "pwd": true, "pw": true, "test": true, "user": true,
	"admin": true, "root": true, "guest": true, "demo": true, "1234": true, "12345": true, "123456": true, "secret": true, "qwerty": true}

func notPlaceholder(s string) bool {
	if linkPlaceholders[strings.ToLower(s)] {
		return false
	}
	l := strings.ToLower(s)
	for _, p := range placeholders {
		if strings.Contains(l, p) {
			return false
		}
	}
	// the same character again and again
	if strings.Count(l, string(l[0])) == len(l) {
		return false
	}
	return true
}

// entropy is Shannon's, in bits a character.
func entropy(s string) float64 {
	n := map[rune]int{}
	for _, r := range s {
		n[r]++
	}
	e := 0.0
	for _, c := range n {
		p := float64(c) / float64(len(s))
		e -= p * math.Log2(p)
	}
	return e
}

// looksRandom: letters and digits mixed, and enough different
// characters (a word, a variable or a path is not a key).
func looksRandom(s string) bool {
	if len(s) < 12 || entropy(s) < 3.5 {
		return false
	}
	var digit, letter bool
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			letter = true
		}
	}
	if !digit || !letter || strings.ContainsAny(s, "/\\()") && !strings.ContainsAny(s, "+=") {
		return false
	}
	return true
}

// secretNames are files that are secrets by their name alone.
var secretNames = map[string]string{
	"id_rsa": "SSH private key", "id_dsa": "SSH private key", "id_ecdsa": "SSH private key", "id_ed25519": "SSH private key",
	".pgpass": "PostgreSQL passwords", ".netrc": "passwords for servers (.netrc)", ".htpasswd": "web server passwords (hashed)",
	".git-credentials": "git passwords", "credentials.json": "credentials (check what it holds)",
}

var secretExts = map[string]string{".p12": "certificate with its private key (PKCS#12)", ".pfx": "certificate with its private key (PKCS#12)",
	".jks": "Java keystore", ".keystore": "keystore", ".kdbx": "KeePass database (encrypted)", ".ppk": "PuTTY private key"}

// ByName says what a file is when its name alone makes it a secret.
func ByName(name string) string {
	low := strings.ToLower(name)
	if s, ok := secretNames[low]; ok {
		return s
	}
	return secretExts[path.Ext(low)]
}

// testPath tells files whose secrets are often fake: tests, examples,
// fixtures, documentation.
func testPath(p string) bool {
	l := strings.ToLower(p)
	for _, w := range []string{"test", "example", "sample", "fixture", "mock", "fake", "dummy", "spec", "doc", "readme", "contributing", ".md", ".rst"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// Binary tells data that is not text (a NUL in its start).
func Binary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
}

func sum(s string) (b [8]byte) {
	h := sha256.Sum256([]byte(s))
	copy(b[:], h[:])
	return b
}

// cut shows the start of a secret, never all of it: at most half.
func cut(s string, keep int) string {
	keep = min(keep, len(s)/2)
	return s[:keep] + "…"
}

// ScanText finds the secrets in a text file's lines.
func ScanText(p string, data []byte) []Finding {
	var out []Finding
	test := testPath(p)
	line := 0
	for len(data) > 0 {
		line++
		var l []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			l, data = data[:i], data[i+1:]
		} else {
			l, data = data, nil
		}
		if len(l) > 20000 {
			l = l[:20000] // a minified line: its start
		}
		out = append(out, scanLine(p, line, string(l), string(data[:min(len(data), 400)]), test)...)
	}
	return out
}

// scanLine reads one line; next is the text after it (a key block's body).
func scanLine(p string, line int, l, next string, test bool) []Finding {
	var out []Finding
	sure := false
	for _, r := range rules {
		if !strings.Contains(l, r.keyword) {
			continue
		}
		for _, ix := range r.re.FindAllStringSubmatchIndex(l, 3) {
			s := l[ix[2*r.group]:ix[2*r.group+1]]
			if r.name == "private key" && !keyBody(l[ix[1]:]+"\n"+next) {
				continue // a header in a description, with no key
			}
			if r.check != nil && !r.check(s) {
				continue
			}
			if strings.Contains(s, "EXAMPLE") { // AWS's own documentation keys
				continue
			}
			sure = true
			x := Finding{Path: p, Line: line, Rule: r.name, Shown: cut(s, r.keep), Len: len(s), sum: sum(s), Sure: true, Test: test}
			if r.name == "private key" {
				// its header is no secret; the key is the lines after it
				x.Shown, x.Len, x.sum = s, 0, sum(l[ix[1]:]+next[:min(len(next), 120)])
			}
			out = append(out, x)
		}
	}
	if sure {
		return out
	}
	code := codeExts[strings.ToLower(path.Ext(p))]
	for _, m := range assignRe.FindAllStringSubmatch(l, 3) {
		v := m[3]
		if code && m[2] == "" || envNameRe.MatchString(v) || !notPlaceholder(v) || !looksRandom(v) {
			continue
		}
		out = append(out, Finding{Path: p, Line: line, Rule: "value of " + trim(m[1], 40), Shown: cut(v, 2), Len: len(v), sum: sum(v), Test: test})
	}
	return out
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
