// Package maldoc looks for what makes a document dangerous to open:
// macros (VBA, Excel 4.0), automatic actions, scripts in PDFs, embedded
// objects and programs, links that fetch templates or code from the web,
// Windows shortcuts that run commands, and names that hide what a file
// is. It reads files only; nothing is run or sent.
package maldoc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Level is how bad a finding is.
type Level int

const (
	Info Level = iota
	Warn
	Bad
)

// Finding is one thing found. Text is a format for Args, in English, to
// be translated; Detail is shown as it is (a line of code, a link).
type Finding struct {
	Level  Level
	Text   string
	Args   []any
	Detail string
	Where  string // inside the file: a module, a part, a member of an archive
}

// Report is what was found in one file.
type Report struct {
	Path     string
	Kind     string // what the file is, from its content (one of Texts)
	Findings []Finding
	Modules  []Module // macro sources
	URLs     []string
}

// Worst is the report's highest level, -1 with no findings.
func (r *Report) Worst() Level {
	w := Level(-1)
	for _, f := range r.Findings {
		if f.Level > w {
			w = f.Level
		}
	}
	return w
}

func (r *Report) add(l Level, where, detail, text string, args ...any) {
	for _, f := range r.Findings { // one line for the same thing
		if f.Level == l && f.Text == text && f.Where == where && fmt.Sprintf("%v", f.Args) == fmt.Sprintf("%v", args) {
			return
		}
	}
	r.Findings = append(r.Findings, Finding{Level: l, Text: text, Args: args, Detail: detail, Where: where})
}

var urlRe = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s"'<>()\\]{3,300}`)

func (r *Report) urls(s string) {
	for _, u := range urlRe.FindAllString(s, 200) {
		u = strings.TrimRight(u, ".,;")
		if len(r.URLs) >= 200 {
			return
		}
		dup := false
		for _, x := range r.URLs {
			dup = dup || x == u
		}
		if !dup {
			r.URLs = append(r.URLs, u)
		}
	}
}

// MaxSize is the biggest file read.
const MaxSize = 100 << 20

// Scan reads one file.
func Scan(path string) (*Report, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > MaxSize {
		return nil, fmt.Errorf("bigger than %d MB", MaxSize>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r := &Report{Path: path}
	scanData(r, filepath.Base(path), data, "", 0)
	sortFindings(r)
	return r, nil
}

func sortFindings(r *Report) {
	sort.SliceStable(r.Findings, func(i, j int) bool { return r.Findings[i].Level > r.Findings[j].Level })
}

var (
	lnkMagic = []byte{0x4C, 0, 0, 0, 0x01, 0x14, 0x02, 0, 0, 0, 0, 0, 0xC0, 0, 0, 0, 0, 0, 0, 0x46}
	zipMagic = []byte("PK\x03\x04")
)

// scanData looks at data named name; where says where it sits (an
// archive member), depth how deep in archives.
func scanData(r *Report, name string, data []byte, where string, depth int) {
	checkName(r, name, data, where)
	head := data[:min(len(data), 1024)]
	kind := ""
	switch {
	case isCFB(data):
		kind = ole(r, name, data, where, depth)
	case bytes.HasPrefix(data, zipMagic):
		kind = zipFile(r, name, data, where, depth)
	case bytes.Contains(head, []byte("%PDF-")):
		kind = "PDF document"
		pdf(r, data, where)
	case bytes.HasPrefix(data, []byte(`{\rt`)):
		kind = "RTF document"
		rtf(r, data, where)
	case bytes.HasPrefix(data, lnkMagic):
		kind = "Windows shortcut (.lnk)"
		lnk(r, data, where)
	case bytes.HasPrefix(data, []byte("MZ")):
		kind = "Windows program"
	case len(data) > 0x8006 && string(data[0x8001:0x8006]) == "CD001":
		kind = "Disk image (ISO)"
		r.add(Warn, where, "", "a disk image: Windows opens it as a drive, and the files in it lose the mark of coming from the internet")
	default:
		kind = textFile(r, name, data, where)
	}
	if where == "" || r.Kind == "" && depth == 0 {
		r.Kind = kind
	}
}

// exts that run code when opened on Windows.
var runs = map[string]bool{".exe": true, ".scr": true, ".pif": true, ".com": true, ".cpl": true, ".msi": true, ".msp": true,
	".bat": true, ".cmd": true, ".ps1": true, ".vbs": true, ".vbe": true, ".js": true, ".jse": true, ".wsf": true, ".wsh": true,
	".hta": true, ".lnk": true, ".jar": true, ".reg": true, ".chm": true, ".appref-ms": true, ".application": true, ".url": true,
	".iso": true, ".img": true, ".vhd": true, ".vhdx": true, ".one": true, ".xll": true, ".library-ms": true, ".search-ms": true, ".settingcontent-ms": true}

var looks = map[string]bool{".pdf": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
	".txt": true, ".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".rtf": true, ".odt": true, ".zip": true, ".rar": true,
	".mp3": true, ".mp4": true, ".avi": true, ".csv": true, ".html": true, ".htm": true}

func checkName(r *Report, name string, data []byte, where string) {
	if strings.ContainsAny(name, "\u202E\u202D\u2066\u2067\u2068") {
		r.add(Bad, where, name, "the name holds a character that shows it backwards, to hide its real ending")
	}
	ext := strings.ToLower(filepath.Ext(name))
	inner := strings.ToLower(filepath.Ext(strings.TrimSuffix(name, filepath.Ext(name))))
	if runs[ext] && looks[inner] {
		r.add(Bad, where, name, "a double ending: it looks like %s but is %s", inner, ext)
	} else if runs[ext] {
		// a sign in a mail or an archive; in a folder of one's own, a fact
		l := Info
		if where != "" {
			l = Warn
		}
		r.add(l, where, "", "a kind of file that runs code when opened on Windows (%s)", ext)
	}
	if strings.Contains(name, strings.Repeat(" ", 8)) {
		r.add(Warn, where, "", "the name is padded with spaces, to push its real ending out of sight")
	}
	if bytes.HasPrefix(data, []byte("MZ")) && ext != "" && !runs[ext] && ext != ".dll" && ext != ".sys" && ext != ".ocx" && ext != ".drv" && ext != ".efi" && ext != ".mui" {
		r.add(Bad, where, "", "a Windows program named as %s", ext)
	}
}
