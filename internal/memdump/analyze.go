package memdump

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"twinfm/internal/maldoc"
	"twinfm/internal/secrets"
)

// MaxRead is how much of a dump's own data is read for texts.
const MaxRead = 1 << 30

// Segment is one piece of memory in a core file.
type Segment struct {
	Start, Size uint64
	Exec, Write bool
	File        string // the file it came from, "" for the program's own memory
	off, filesz uint64
}

// Analyze reads a Linux core dump (gcore's or the kernel's).
func Analyze(path string) (*maldoc.Report, []Segment, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	raw, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer raw.Close()
	if f.Type != elf.ET_CORE {
		return nil, nil, errors.New("not a core dump")
	}
	files, vdso := notes(f)
	var segs []Segment
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD {
			continue
		}
		s := Segment{Start: p.Vaddr, Size: p.Memsz, Exec: p.Flags&elf.PF_X != 0, Write: p.Flags&elf.PF_W != 0, off: p.Off, filesz: p.Filesz}
		for _, fm := range files {
			if s.Start >= fm.start && s.Start < fm.end {
				s.File = fm.name
				break
			}
		}
		segs = append(segs, s)
	}
	r := &maldoc.Report{Path: path, Kind: "Linux memory dump (core)"}
	add := func(l maldoc.Level, detail, text string, args ...any) {
		r.Findings = append(r.Findings, maldoc.Finding{Level: l, Text: text, Args: args, Detail: detail})
	}
	if len(files) == 0 {
		add(maldoc.Info, "", "the dump does not say which memory came from files (no NT_FILE note): every piece is judged as the program's own")
	}
	page := make([]byte, 0x200)
	var texts bytes.Buffer
	read := uint64(0)
	for _, s := range segs {
		if s.filesz == 0 || s.File != "" && !strings.HasSuffix(s.File, " (deleted)") && !strings.HasPrefix(s.File, "/memfd:") ||
			vdso != 0 && s.Start == vdso { // the kernel's own small library in every process
			continue
		}
		// headers of programs at page starts
		for o := uint64(0); o+uint64(len(page)) <= s.filesz && o < 256<<20; o += 4096 {
			if !s.Exec && o > 0 {
				break // in data only a mapping's start is looked at
			}
			if _, err := raw.ReadAt(page, int64(s.off+o)); err != nil {
				break
			}
			kind := image(page)
			if kind == "" {
				continue
			}
			where := fmt.Sprintf("%x", s.Start+o)
			switch {
			case s.Exec:
				add(maldoc.Bad, where+" "+segName(s), "a whole program (%s) in executable memory not loaded from a file, at %s: a program loaded by hand, as malware that lives only in memory does", kind, where)
			case o == 0:
				add(maldoc.Info, where+" "+segName(s), "a program file (%s) in the program's data at %s: read or downloaded by it, or about to be loaded by hand", kind, where)
			}
			break
		}
		// texts of the program's own writable data
		if s.Write && read < MaxRead {
			n := min(s.filesz, MaxRead-read)
			sr := io.NewSectionReader(raw, int64(s.off), int64(n))
			collect(sr, &texts)
			read += n
		}
	}
	if read >= MaxRead {
		add(maldoc.Info, "", "only the first %s of the program's own data were read for texts", size(MaxRead))
	}
	judgeTexts(r, texts.Bytes())
	sort.SliceStable(r.Findings, func(i, j int) bool { return r.Findings[i].Level > r.Findings[j].Level })
	return r, segs, nil
}

func segName(s Segment) string {
	p := "r"
	if s.Write {
		p += "w"
	} else {
		p += "-"
	}
	if s.Exec {
		p += "x"
	} else {
		p += "-"
	}
	return fmt.Sprintf("%s %s %s", p, size(s.Size), s.File)
}

// image tells a program's header: ELF, or PE (MZ with a PE header).
func image(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x7fELF")) && len(b) > 5 && (b[4] == 1 || b[4] == 2):
		return "ELF"
	case bytes.HasPrefix(b, []byte("MZ")) && len(b) >= 0x40:
		off := binary.LittleEndian.Uint32(b[0x3C:])
		if off+4 <= uint32(len(b)) && string(b[off:off+4]) == "PE\x00\x00" {
			return "PE"
		}
	}
	return ""
}

type fileMap struct {
	start, end uint64
	name       string
}

// notes reads the NT_FILE note (which memory came from which file) and
// the vDSO's address from NT_AUXV (AT_SYSINFO_EHDR).
func notes(f *elf.File) (out []fileMap, vdso uint64) {
	for _, p := range f.Progs {
		if p.Type != elf.PT_NOTE {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(p.Open(), 64<<20))
		if err != nil {
			continue
		}
		bo := f.ByteOrder
		for len(b) >= 12 {
			nsz, dsz, typ := bo.Uint32(b), bo.Uint32(b[4:]), bo.Uint32(b[8:])
			b = b[12:]
			na := (nsz + 3) &^ 3
			da := (dsz + 3) &^ 3
			if uint64(na)+uint64(da) > uint64(len(b)) {
				break
			}
			desc := b[na : na+dsz]
			b = b[na+da:]
			if typ == 6 && f.Class == elf.ELFCLASS64 { // NT_AUXV
				for i := 0; i+16 <= len(desc); i += 16 {
					if bo.Uint64(desc[i:]) == 33 { // AT_SYSINFO_EHDR
						vdso = bo.Uint64(desc[i+8:])
					}
				}
				continue
			}
			if typ != 0x46494c45 || f.Class != elf.ELFCLASS64 || len(desc) < 16 { // "FILE"
				continue
			}
			count := bo.Uint64(desc)
			if count > 1<<20 || 16+count*24 > uint64(len(desc)) {
				continue
			}
			names := strings.Split(string(desc[16+count*24:]), "\x00")
			for i := uint64(0); i < count && int(i) < len(names); i++ {
				e := desc[16+i*24:]
				out = append(out, fileMap{start: bo.Uint64(e), end: bo.Uint64(e[8:]), name: names[i]})
			}
		}
	}
	return out, vdso
}

var (
	urlRe = regexp.MustCompile(`(?i)\b(https?|ftp|wss?)://[a-z0-9.-]+(:\d+)?(/[^\s"'<>\x00]*)?`)
	runRe = regexp.MustCompile(`[\x20-\x7e]{8,}`)
)

// collect gathers runs of text (8 characters or more), one a line.
func collect(r io.Reader, out *bytes.Buffer) {
	buf := make([]byte, 4<<20)
	var carry []byte
	for {
		n, err := r.Read(buf)
		chunk := append(carry, buf[:n]...)
		// keep a tail that may be the start of a text
		cut := len(chunk)
		for cut > 0 && chunk[cut-1] >= 0x20 && chunk[cut-1] < 0x7f && len(chunk)-cut < 4096 {
			cut--
		}
		if err != nil {
			cut = len(chunk)
		}
		for _, m := range runRe.FindAll(chunk[:cut], -1) {
			if out.Len() > 256<<20 {
				return
			}
			out.Write(m)
			out.WriteByte('\n')
		}
		carry = append([]byte(nil), chunk[cut:]...)
		if err != nil {
			return
		}
	}
}

func judgeTexts(r *maldoc.Report, text []byte) {
	seen := map[string]bool{}
	byRule := map[string][]string{}
	var order []string
	for _, s := range secrets.ScanText("memory", text) {
		if !s.Sure {
			continue
		}
		k := s.Rule + s.Shown
		if seen[k] {
			continue
		}
		seen[k] = true
		if byRule[s.Rule] == nil {
			order = append(order, s.Rule)
		}
		byRule[s.Rule] = append(byRule[s.Rule], s.Shown)
	}
	for _, rule := range order {
		v := byRule[rule]
		r.Findings = append(r.Findings, maldoc.Finding{Level: maldoc.Warn, Text: "secrets in its memory: %s (%d)", Args: []any{rule, len(v)},
			Detail: strings.Join(first(v, 20), "\n")})
	}
	var urls []string
	us := map[string]bool{}
	for _, u := range urlRe.FindAll(text, 100000) {
		if s := string(u); !us[s] && len(urls) < 500 {
			us[s] = true
			urls = append(urls, s)
		}
	}
	if len(urls) > 0 {
		r.URLs = urls
		r.Findings = append(r.Findings, maldoc.Finding{Level: maldoc.Info, Text: "internet addresses in its data (%d)", Args: []any{len(urls)}, Detail: strings.Join(first(urls, 30), "\n")})
	}
}
