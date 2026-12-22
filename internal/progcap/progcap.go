// Package progcap tells what a program can do — connect to the network,
// start programs, read the keyboard, put code into other programs — from
// what it imports, the Go functions it holds and the words in it. The
// program is never run. A capability is a possibility, with its evidence;
// it says nothing of intent: a debugger reads other programs' memory too.
package progcap

import (
	"bytes"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"twinfm/internal/maldoc"
)

// MaxSize is the largest program read.
const MaxSize = 512 << 20

var otherTexts = []string{
	"Linux program (ELF)", "Linux library (ELF)", "Windows program (PE)", "Windows library (DLL)", "macOS program (Mach-O)", "macOS library (Mach-O)",
	"written in Go (%s)", "a .NET program: its calls are read from the names in it", "written in Rust",
	"imports %d functions from %d libraries",
	"imports almost nothing but the functions to find others: it looks for what it needs while running, as packed programs do",
	"holds no names of the functions it calls (static and stripped): only the words in it are judged",
	"names internet addresses (%d)",
}

// IsProgram tells whether data starts like a program (ELF, PE, Mach-O).
func IsProgram(head []byte) bool {
	if len(head) < 4 {
		return false
	}
	switch {
	case bytes.HasPrefix(head, []byte("\x7fELF")), bytes.HasPrefix(head, []byte("MZ")):
		return true
	}
	switch string(head[:4]) {
	case "\xfe\xed\xfa\xce", "\xce\xfa\xed\xfe", "\xfe\xed\xfa\xcf", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe":
		return true
	}
	return false
}

type prog struct {
	imports map[string]bool // lower case, without A/W, Ex and leading _
	libs    map[string]bool
	words   []string
	isGo    bool
	dotnet  bool
	set     map[string]bool
}

// Scan reads one program.
func Scan(path string) (*maldoc.Report, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Size() > MaxSize {
		return nil, fmt.Errorf("bigger than %d MB", MaxSize>>20)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	head := make([]byte, 4)
	_, err = io.ReadFull(f, head)
	f.Close()
	if err != nil || !IsProgram(head) {
		return nil, ErrNotProgram
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r := &maldoc.Report{Path: path}
	p := &prog{imports: map[string]bool{}, libs: map[string]bool{}}
	rd := bytes.NewReader(data)
	nimp := 0
	switch {
	case bytes.HasPrefix(data, []byte("\x7fELF")):
		f, err := elf.NewFile(rd)
		if err != nil {
			return nil, err
		}
		r.Kind = "Linux program (ELF)"
		if f.Type == elf.ET_DYN {
			if f.Section(".interp") == nil {
				r.Kind = "Linux library (ELF)"
			}
		}
		syms, _ := f.ImportedSymbols()
		for _, s := range syms {
			p.addImport(s.Name)
			if s.Library != "" {
				p.libs[s.Library] = true
			}
		}
		nimp = len(syms)
		if libs, err := f.ImportedLibraries(); err == nil {
			for _, l := range libs {
				p.libs[l] = true
			}
		}
		if nimp == 0 {
			// a static program: its own function names, if kept
			if ss, err := f.Symbols(); err == nil {
				for _, s := range ss {
					if elf.ST_TYPE(s.Info) == elf.STT_FUNC {
						p.addImport(s.Name)
						nimp++
					}
				}
			}
		}
	case bytes.HasPrefix(data, []byte("MZ")):
		f, err := pe.NewFile(rd)
		if err != nil {
			return nil, ErrNotProgram
		}
		r.Kind = "Windows program (PE)"
		if f.Characteristics&pe.IMAGE_FILE_DLL != 0 {
			r.Kind = "Windows library (DLL)"
		}
		syms, _ := f.ImportedSymbols()
		for _, s := range syms {
			name, lib, _ := strings.Cut(s, ":")
			p.addImport(name)
			p.libs[strings.ToLower(lib)] = true
		}
		nimp = len(syms)
		p.dotnet = dotnet(f)
	default:
		f, err := macho.NewFile(rd)
		if err != nil {
			ff, ferr := macho.NewFatFile(rd)
			if ferr != nil || len(ff.Arches) == 0 {
				return nil, ErrNotProgram
			}
			f = ff.Arches[0].File
		}
		r.Kind = "macOS program (Mach-O)"
		if f.Type == macho.TypeDylib || f.Type == macho.TypeBundle {
			r.Kind = "macOS library (Mach-O)"
		}
		syms, _ := f.ImportedSymbols()
		for _, s := range syms {
			p.addImport(s)
		}
		nimp = len(syms)
		if libs, err := f.ImportedLibraries(); err == nil {
			for _, l := range libs {
				p.libs[l] = true
			}
		}
	}
	p.words = words(data)
	if bi, err := buildinfo.Read(rd); err == nil {
		p.isGo = true
		r.Findings = append(r.Findings, maldoc.Finding{Level: maldoc.Info, Text: "written in Go (%s)", Args: []any{bi.GoVersion}, Detail: bi.Path})
	} else if p.dotnet {
		r.Findings = append(r.Findings, maldoc.Finding{Level: maldoc.Info, Text: "a .NET program: its calls are read from the names in it"})
	} else if p.hasWord(rustRe) {
		r.Findings = append(r.Findings, maldoc.Finding{Level: maldoc.Info, Text: "written in Rust"})
	}
	if nimp > 0 {
		libs := make([]string, 0, len(p.libs))
		for l := range p.libs {
			libs = append(libs, l)
		}
		sort.Strings(libs)
		r.Findings = append(r.Findings, maldoc.Finding{Level: maldoc.Info, Text: "imports %d functions from %d libraries", Args: []any{nimp, len(libs)}, Detail: strings.Join(libs, ", ")})
	}
	switch {
	case strings.HasPrefix(r.Kind, "Windows") && !p.dotnet && nimp > 0 && nimp <= 8 && p.has("getprocaddress") && (p.has("loadlibrary") || p.has("loadlibraryex")):
		r.Findings = append(r.Findings, maldoc.Finding{Level: maldoc.Warn, Text: "imports almost nothing but the functions to find others: it looks for what it needs while running, as packed programs do"})
	case nimp == 0 && !p.isGo && !p.dotnet:
		r.Findings = append(r.Findings, maldoc.Finding{Level: maldoc.Info, Text: "holds no names of the functions it calls (static and stripped): only the words in it are judged"})
	}
	p.judge(r)
	sort.SliceStable(r.Findings, func(i, j int) bool { return r.Findings[i].Level > r.Findings[j].Level })
	return r, nil
}

var rustRe = regexp.MustCompile(`^/rustc/[0-9a-f]{40}/|rust_panic|rust_begin_unwind`)

// ErrNotProgram is returned for a file that is not a program.
var ErrNotProgram = fmt.Errorf("not a program (ELF, PE or Mach-O)")

// dotnet: the PE has a CLR header.
func dotnet(f *pe.File) bool {
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader32:
		return len(oh.DataDirectory) > 14 && oh.DataDirectory[14].VirtualAddress != 0
	case *pe.OptionalHeader64:
		return len(oh.DataDirectory) > 14 && oh.DataDirectory[14].VirtualAddress != 0
	}
	return false
}

func norm(name string) string {
	if i := strings.IndexByte(name, '@'); i > 0 {
		name = name[:i]
	}
	return strings.ToLower(strings.TrimLeft(name, "_"))
}

func (p *prog) addImport(name string) {
	if name != "" {
		p.imports[norm(name)] = true
	}
}

// has: imported under the name, or its A/W/Ex/2 forms (CreateProcessW…).
func (p *prog) has(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"", "a", "w", "ex", "exa", "exw", "2", "64"} {
		if p.imports[n+s] {
			return true
		}
	}
	return false
}

func (p *prog) hasWord(re *regexp.Regexp) bool {
	for _, w := range p.words {
		if re.MatchString(w) {
			return true
		}
	}
	return false
}

// words are the runs of text in the program (ASCII and UTF-16), at least
// 5 characters long; at most 2 million.
func words(b []byte) []string {
	seen := map[string]bool{}
	var out []string
	keep := func(s string) {
		if len(out) < 2_000_000 && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	start := -1
	for i := 0; i <= len(b); i++ {
		if i < len(b) && b[i] >= 0x20 && b[i] < 0x7f {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 && i-start >= 5 {
			keep(string(b[start:i]))
		}
		start = -1
	}
	// UTF-16LE, read at even offsets
	for i := 0; i+1 < len(b); {
		j := i
		for j+1 < len(b) && b[j] >= 0x20 && b[j] < 0x7f && b[j+1] == 0 {
			j += 2
		}
		if (j-i)/2 >= 5 {
			s := make([]byte, 0, (j-i)/2)
			for k := i; k < j; k += 2 {
				s = append(s, b[k])
			}
			keep(string(s))
			i = j
		} else {
			i += 2 // UTF-16 texts start at even places
		}
	}
	return out
}

var (
	urlRe  = regexp.MustCompile(`(?i)\b(https?|ftp)://[a-z0-9.-]+(:\d+)?(/[^\s"'<>]*)?`)
	skipRe = regexp.MustCompile(`(?i)://([a-z0-9-]+\.)*(w3\.org|xmlsoap\.org|schemas\.microsoft\.com|schemas\.openxmlformats\.org|purl\.org|ns\.adobe\.com|digicert\.com|verisign\.com|symantec\.com|sectigo\.com|globalsign\.(com|net)|usertrust\.com|comodoca\.com|microsoft\.com/pki|apple\.com/appleca|letsencrypt\.org|gnu\.org|openssl\.org)\b`)
)

func (p *prog) judge(r *maldoc.Report) {
	for _, ru := range rules {
		var ev []string
		ok := false
		// imports, by groups
		if len(ru.all) > 0 {
			var got []string
			kind := "imports: %s"
			all := true
			for _, g := range ru.all {
				hit := ""
				for _, n := range g {
					if p.has(n) {
						hit = n
						break
					}
				}
				if hit == "" && ru.names && p.dotnet {
					for _, n := range g {
						if p.wordIs(n) {
							hit, kind = n, "names in it: %s"
							break
						}
					}
				}
				if hit == "" {
					all = false
					break
				}
				got = append(got, hit)
			}
			if all {
				ok = true
				ev = append(ev, fmt.Sprintf(kind, strings.Join(got, ", ")))
			}
		}
		if p.isGo && len(ru.gofn) > 0 {
			var got []string
			for _, w := range p.words {
				for _, g := range ru.gofn {
					if strings.HasPrefix(w, g) && (len(w) == len(g) || strings.HasSuffix(g, ".") || !isIdent(w[len(g)])) &&
						!strings.Contains(w[len(g):], "wrap") && !strings.Contains(w[len(g):], ".func") {
						got = append(got, w)
						break
					}
				}
				if len(got) >= 5 {
					break
				}
			}
			if len(got) > 0 {
				ok = true
				ev = append(ev, fmt.Sprintf("Go functions: %s", strings.Join(got, ", ")))
			}
		}
		if len(ru.strs) > 0 {
			var got []string
			for _, w := range p.words {
				for _, x := range ru.strs {
					if loc := x.FindStringIndex(w); loc != nil {
						// the match with a little around it: in Go programs
						// the texts run together
						a, b := max(0, loc[0]-20), min(len(w), loc[1]+40)
						got = append(got, w[a:b])
						break
					}
				}
				if len(got) >= 5 {
					break
				}
			}
			if len(got) > 0 {
				// a rule with imports and words needs both
				if len(ru.all) > 0 && !ok {
					continue
				}
				ok = true
				ev = append(ev, fmt.Sprintf("words in it: %s", strings.Join(got, " | ")))
			} else if len(ru.all) > 0 && len(ru.strs) > 0 {
				continue
			}
		}
		if ok {
			r.Findings = append(r.Findings, maldoc.Finding{Level: ru.level, Text: ru.text, Detail: strings.Join(ev, "; ")})
		}
	}
	if p.isGo {
		// Go keeps its texts one after another without an end mark:
		// where an address ends cannot be told, so none are listed
		return
	}
	var urls []string
	seen := map[string]bool{}
	for _, w := range p.words {
		for _, u := range urlRe.FindAllString(w, 5) {
			if !skipRe.MatchString(u) && !seen[u] && len(urls) < 200 {
				seen[u] = true
				urls = append(urls, u)
			}
		}
	}
	if len(urls) > 0 {
		r.URLs = urls
		r.Findings = append(r.Findings, maldoc.Finding{Level: maldoc.Info, Text: "names internet addresses (%d)", Args: []any{len(urls)}, Detail: strings.Join(urls[:min(len(urls), 20)], "\n")})
	}
}

func (p *prog) wordIs(name string) bool {
	for _, s := range []string{"", "A", "W", "Ex", "ExA", "ExW"} {
		if p.wordSet()[name+s] {
			return true
		}
	}
	return false
}

func (p *prog) wordSet() map[string]bool {
	if p.set == nil {
		p.set = make(map[string]bool, len(p.words))
		for _, w := range p.words {
			p.set[w] = true
		}
	}
	return p.set
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
