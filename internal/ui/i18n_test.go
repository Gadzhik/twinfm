package ui

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"twinfm/internal/codec"
	"twinfm/internal/dockeraudit"
	"twinfm/internal/firewall"
	"twinfm/internal/harden"
	"twinfm/internal/lan"
	"twinfm/internal/mailcheck"
	"twinfm/internal/maldoc"
	"twinfm/internal/memdump"
	"twinfm/internal/prochunt"
	"twinfm/internal/progcap"
	"twinfm/internal/sandbox"
	"twinfm/internal/sitecheck"
	"twinfm/internal/timeline"

	"twinfm/docs"
)

// untranslated are shown strings that stay the same in every language.
var untranslated = map[string]bool{
	"Git": true, "TwinFM": true, "rclone": true, "rclone.org/downloads": true, "[N].[E]": true,
	"s3.amazonaws.com / minio.local:9000 / <account>.r2.cloudflarestorage.com": true,
	".twinfm-ren-%d-%s": true, ", %.3g fps": true,
}

var verbRe = regexp.MustCompile(`%(\[\d+\])?[-+# 0]*[\d.]*[a-zA-Z%]`)

// needsWords reports whether s has words to translate (not only format
// verbs, numbers and symbols).
func needsWords(s string) bool {
	s = verbRe.ReplaceAllString(s, "")
	return regexp.MustCompile(`[A-Za-z]{2,}`).MatchString(s)
}

// TestTranslations checks that every string wrapped in tr() and every
// command title has a Russian translation, and that translations keep the
// format verbs of the English text.
func TestTranslations(t *testing.T) {
	b, err := os.ReadFile("i18n/ru.json")
	if err != nil {
		t.Fatal(err)
	}
	ru := map[string]string{}
	if err := json.Unmarshal(b, &ru); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{} // string → where
	files, _ := filepath.Glob("*.go")
	for _, fn := range files {
		if strings.HasSuffix(fn, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, fn, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			id, ok := c.Fun.(*ast.Ident)
			if !ok || (id.Name != "tr" && id.Name != "trAI" && id.Name != "plural") {
				return true
			}
			arg := c.Args[len(c.Args)-1]
			if l, ok := arg.(*ast.BasicLit); ok && l.Kind == token.STRING {
				s, _ := strconv.Unquote(l.Value)
				if id.Name == "plural" {
					s = "plural:" + s
				}
				want[s] = fset.Position(l.Pos()).String()
			}
			return true
		})
	}
	for _, k := range []string{"F2 Rename", "F3 View", "F4 Edit", "F5 Copy", "F6 Move", "F7 MkDir", "F8 Delete", "F9 Terminal", "F10 Quit"} {
		want[k] = "app.go: F-key bar"
	}
	for _, s := range timeline.Texts {
		want[s] = "timeline"
	}
	for _, s := range prochunt.Texts {
		want[s] = "prochunt"
	}
	for _, s := range harden.Texts { // shown through tr(c.Title) and the like
		want[s] = "harden"
	}
	for _, s := range maldoc.Texts {
		want[s] = "maldoc"
	}
	for _, s := range mailcheck.Texts {
		want[s] = "mailcheck"
	}
	for _, s := range progcap.Texts() {
		want[s] = "progcap"
	}
	for _, s := range lan.Texts {
		want[s] = "lan"
	}
	for _, s := range sitecheck.Texts {
		want[s] = "sitecheck"
	}
	for _, s := range dockeraudit.Texts {
		want[s] = "dockeraudit"
	}
	for _, s := range firewall.Texts {
		want[s] = "firewall"
	}
	for _, s := range decoyTexts {
		want[s] = "decoys"
	}
	for _, s := range sandbox.Texts {
		want[s] = "sandbox"
	}
	for _, p := range palettes {
		want[p.name] = "themes"
	}
	for _, s := range memdump.Texts {
		want[s] = "memdump"
	}
	for _, s := range append(append([]string(nil), codec.JWTTexts...), codec.HashTexts...) {
		want[s] = "codec report"
	}
	for _, o := range codec.Ops { // shown through tr(o.Name)
		want[o.Name] = "codec: " + o.ID
	}
	for _, act := range defaultActions() {
		want[act.Title] = "keymap.go: " + act.ID
		want["group:"+act.Group] = "keymap.go: group"
	}
	for s, where := range want {
		if untranslated[s] || !needsWords(s) {
			continue
		}
		tr, ok := ru[s]
		if !ok {
			t.Errorf("%s: no Russian for %q", where, s)
			continue
		}
		if strings.HasPrefix(s, "plural:") {
			if strings.Count(tr, "|") != 2 {
				t.Errorf("%q: want three forms", s)
			}
			continue
		}
		if a, b := verbs(s), verbs(tr); a != b {
			t.Errorf("%q: format verbs %q, translation has %q", s, a, b)
		}
	}
}

// verbs lists the format verbs of s in argument order.
func verbs(s string) string {
	var out []string
	next := 1
	byArg := map[int]string{}
	for _, m := range verbRe.FindAllStringSubmatch(s, -1) {
		v := m[0]
		if strings.HasSuffix(v, "%%") || v == "%%" {
			continue
		}
		arg := next
		if m[1] != "" {
			arg, _ = strconv.Atoi(strings.Trim(m[1], "[]"))
			v = strings.Replace(v, m[1], "", 1)
		}
		byArg[arg] = v[len(v)-1:]
		next = arg + 1
	}
	for i := 1; i <= len(byArg); i++ {
		out = append(out, byArg[i])
	}
	return strings.Join(out, ",")
}

// English unless the settings say otherwise, whatever the system speaks.
func TestDefaultLanguage(t *testing.T) {
	os.Unsetenv("TWINFM_LANG")
	defer func() { os.Setenv("TWINFM_LANG", "en"); setLanguage("") }()
	setLanguage("")
	if curLang != "en" || catalog != nil {
		t.Errorf("default %q", curLang)
	}
	setLanguage("ru")
	if curLang != "ru" {
		t.Errorf("ru gave %q", curLang)
	}
	if g := docs.Guide("ru"); !strings.Contains(g, "Руководство") || docs.Guide("en") == g {
		t.Error("guide not built in")
	}
}

func TestPluralRussian(t *testing.T) {
	os.Setenv("TWINFM_LANG", "ru")
	setLanguage("")
	defer func() { os.Setenv("TWINFM_LANG", "en"); setLanguage("") }()
	for n, want := range map[int]string{1: "1 файл", 2: "2 файла", 5: "5 файлов", 11: "11 файлов", 21: "21 файл", 22: "22 файла", 112: "112 файлов"} {
		if got := plural(n, "file"); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
	// the watch notification's count ("1 lines" before)
	for n, want := range map[int]string{1: "1 строка", 3: "3 строки", 7: "7 строк"} {
		if got := plural(n, "line"); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
	if tr("Copy") != "Копировать" {
		t.Error("catalog not loaded")
	}
}
