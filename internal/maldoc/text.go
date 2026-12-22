package maldoc

import (
	"bytes"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Scripts, HTML and SVG: what their code does; HTML that builds a file
// in the browser (HTML smuggling).

// b64Big: a run of base64 long enough to be a carried file (15 KB).
func b64Big(s string) bool {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' {
			if n++; n >= 20000 {
				return true
			}
		} else {
			n = 0
		}
	}
	return false
}

var scriptRe = regexp.MustCompile(`(?is)<script\b[^>]*>(.*?)</script>`)

var scriptExt = map[string]string{".js": "JavaScript", ".jse": "JavaScript (encoded)", ".vbs": "VBScript", ".vbe": "VBScript (encoded)",
	".wsf": "Windows script", ".ps1": "PowerShell script", ".psm1": "PowerShell script", ".bat": "Batch script", ".cmd": "Batch script",
	".hta": "HTML application (.hta)", ".sh": "Shell script", ".py": "Python script", ".vba": "VBA code", ".bas": "VBA code", ".url": "Internet shortcut"}

func textFile(r *Report, name string, data []byte, where string) string {
	ext := strings.ToLower(filepath.Ext(name))
	head := data[:min(len(data), 4096)]
	low := bytes.ToLower(head)
	isHTML := ext == ".html" || ext == ".htm" || ext == ".xhtml" || ext == ".shtml" || ext == ".svg" || ext == ".hta" ||
		bytes.Contains(low, []byte("<html")) || bytes.Contains(low, []byte("<svg"))
	kind, script := scriptExt[ext]
	if !script && !isHTML {
		return ""
	}
	if !utf8.Valid(head) && !bytes.Contains(low, []byte("<")) && ext != ".jse" && ext != ".vbe" {
		return kind
	}
	text := string(data)
	if ext == ".hta" {
		r.add(Bad, where, "", "an HTML application: Windows runs it with full rights, outside the browser")
	}
	if ext == ".jse" || ext == ".vbe" || strings.Contains(text, "#@~^") {
		r.add(Bad, where, "", "script code encoded to hide it (Windows Script Encoder)")
	}
	if ext == ".url" {
		for _, l := range strings.Split(text, "\n") {
			l = strings.TrimSpace(l)
			if strings.HasPrefix(strings.ToLower(l), "url=") {
				u := l[4:]
				r.add(Info, where, u, "an internet shortcut to %s", u)
				if lowu := strings.ToLower(u); strings.HasPrefix(lowu, "file:") || strings.HasPrefix(lowu, `\\`) || strings.Contains(lowu, "search-ms:") {
					r.add(Bad, where, u, "a shortcut to a network share or a Windows handler: it can run a program from outside")
				}
			}
		}
		return kind
	}
	if isHTML {
		if kind == "" {
			kind = "Web page"
			if ext == ".svg" {
				kind = "SVG picture"
			}
		}
		l := strings.ToLower(text)
		scripts := strings.Count(l, "<script")
		if ext == ".svg" && scripts > 0 {
			r.add(Warn, where, "", "a picture with scripts in it")
		}
		// HTML smuggling: a file carried in the page, built into a Blob and
		// handed to the browser to save
		if strings.Contains(l, "blob(") && strings.Contains(l, "createobjecturl(") &&
			(strings.Contains(l, ".download") || strings.Contains(l, "download=") || strings.Contains(l, "mssaveoropenblob")) {
			if b64Big(text) {
				r.add(Bad, where, "", "carries a file and saves it from the browser (HTML smuggling), which gets past mail filters")
			} else if strings.Contains(l, "atob(") || strings.Contains(l, "fromcharcode") {
				r.add(Warn, where, "", "builds a file inside the browser and offers to save it (the way HTML smuggling gets past mail filters)")
			}
		}
		if strings.Contains(l, "<form") && (strings.Contains(l, `type="password"`) || strings.Contains(l, "type='password'") || strings.Contains(l, "type=password")) {
			r.add(Warn, where, "", "a page that asks for a password, opened from a file: the usual look of a phishing page")
		}
		if strings.Contains(l, `http-equiv="refresh"`) || strings.Contains(l, "window.location") || strings.Contains(l, "location.href") {
			r.add(Info, where, "", "sends the browser on to another address")
		}
		lang := BrowserJS
		if ext == ".hta" {
			lang = JScript
		}
		var code strings.Builder
		for _, m := range scriptRe.FindAllStringSubmatch(text, 500) {
			code.WriteString(m[1] + "\n")
		}
		if code.Len() > 0 {
			analyzeCode(r, code.String(), join(where, "scripts"), lang)
		}
		r.urls(text)
		return kind
	}
	// a .js is Windows Script Host code only when it uses WScript;
	// otherwise it is a web page's or node's
	lang := BrowserJS
	if ext == ".jse" || ext == ".wsf" || strings.Contains(text, "WScript.") {
		lang = JScript
	}
	switch ext {
	case ".vbs", ".vbe", ".vba", ".bas":
		lang = VBA
	case ".ps1", ".psm1":
		lang = PowerShell
	case ".bat", ".cmd":
		lang = Batch
	case ".sh", ".py":
		r.urls(text)
		return kind
	}
	analyzeCode(r, text, where, lang)
	return kind
}
