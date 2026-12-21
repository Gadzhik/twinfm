// Package binfo describes a program file (ELF, PE or Mach-O): what it
// is, what it links to, and how it was hardened: position independence
// (ASLR), a non-executable stack (NX/DEP), RELRO, stack canaries,
// FORTIFY, control-flow guard, writable-and-executable sections, a
// signature, a Go build's version, a UPX packing.
package binfo

import (
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"errors"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

// Tri is yes, no, or cannot tell.
type Tri int

const (
	Unknown Tri = iota
	Yes
	No
)

func tri(b bool) Tri {
	if b {
		return Yes
	}
	return No
}

// Kind of a file.
const (
	KindExec   = "executable"
	KindPIE    = "position-independent executable"
	KindShared = "shared library"
	KindObject = "object file"
	KindCore   = "core dump"
	KindDLL    = "DLL"
	KindBundle = "bundle"
)

// Report is what was found.
type Report struct {
	Format string // ELF, PE, Mach-O
	Bits   int
	Arch   string
	Kind   string

	Interp    string // ELF: the loader
	Static    bool
	Libraries []string
	RPath     string // ELF: RPATH and RUNPATH: where libraries are looked for first
	Subsystem string // PE: GUI, console…

	PIE      Tri // or ASLR, for PE
	NX       Tri // non-executable stack / DEP
	RELRO    string
	Canary   Tri
	Fortify  Tri
	HighASLR Tri // PE: 64-bit ASLR
	CFG      Tri // PE: control-flow guard
	WX       []string

	Stripped  bool
	DebugInfo bool
	Signed    bool // PE: an Authenticode signature is attached; Mach-O: a code signature
	DotNet    bool

	Go       string // the Go version that built it
	GoModule string
	Packed   string // UPX…
	Entropy  []string
}

// ErrNotProgram is a file of none of these formats.
var ErrNotProgram = errors.New("not a program file (ELF, PE or Mach-O)")

// Inspect reads a file.
func Inspect(p string) (*Report, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return nil, ErrNotProgram
	}
	var r *Report
	switch {
	case string(magic[:]) == "\x7fELF":
		r, err = inspectELF(f)
	case string(magic[:2]) == "MZ":
		r, err = inspectPE(f)
	case isMachO(magic):
		r, err = inspectMachO(f)
	default:
		return nil, ErrNotProgram
	}
	if err != nil {
		return nil, err
	}
	if bi, err := buildinfo.ReadFile(p); err == nil {
		r.Go = bi.GoVersion
		r.GoModule = bi.Main.Path
	}
	return r, nil
}

func isMachO(m [4]byte) bool {
	switch string(m[:]) {
	case "\xfe\xed\xfa\xce", "\xce\xfa\xed\xfe", "\xfe\xed\xfa\xcf", "\xcf\xfa\xed\xfe":
		return true
	}
	return false
}

// entropy in bits per byte of a section's data (0..8).
func entropy(r io.Reader) float64 {
	var counts [256]float64
	buf := make([]byte, 64<<10)
	total := 0.0
	for {
		n, err := r.Read(buf)
		for _, b := range buf[:n] {
			counts[b]++
		}
		total += float64(n)
		if err != nil {
			break
		}
	}
	if total < 4096 {
		return 0
	}
	h := 0.0
	for _, c := range counts {
		if c > 0 {
			p := c / total
			h -= p * math.Log2(p)
		}
	}
	return h
}

// high entropy in code: compressed or encrypted, as packers leave it
const packedEntropy = 7.4

func inspectELF(rd io.ReaderAt) (*Report, error) {
	f, err := elf.NewFile(rd)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := &Report{Format: "ELF", Arch: strings.TrimPrefix(f.Machine.String(), "EM_"), Bits: 32}
	if f.Class == elf.ELFCLASS64 {
		r.Bits = 64
	}
	var gnuStack, relro, dynamic bool
	for _, ph := range f.Progs {
		switch ph.Type {
		case elf.PT_INTERP:
			b, _ := io.ReadAll(ph.Open())
			r.Interp = strings.TrimRight(string(b), "\x00")
		case elf.PT_GNU_STACK:
			gnuStack = true
			r.NX = tri(ph.Flags&elf.PF_X == 0)
		case elf.PT_GNU_RELRO:
			relro = true
		case elf.PT_DYNAMIC:
			dynamic = true
		case elf.PT_LOAD:
			if ph.Flags&elf.PF_W != 0 && ph.Flags&elf.PF_X != 0 {
				r.WX = append(r.WX, "LOAD segment")
			}
		}
	}
	if !gnuStack && f.Type != elf.ET_REL {
		r.NX = No // without the note the stack is executable
	}
	flags1, _ := f.DynValue(elf.DT_FLAGS_1)
	flags, _ := f.DynValue(elf.DT_FLAGS)
	bindNow, _ := f.DynValue(elf.DT_BIND_NOW)
	now := len(bindNow) > 0
	pieFlag := false
	for _, v := range flags1 {
		now = now || v&uint64(elf.DF_1_NOW) != 0
		pieFlag = pieFlag || v&uint64(elf.DF_1_PIE) != 0
	}
	for _, v := range flags {
		now = now || v&uint64(elf.DF_BIND_NOW) != 0
	}
	switch f.Type {
	case elf.ET_EXEC:
		r.Kind, r.PIE = KindExec, No
	case elf.ET_DYN:
		if r.Interp != "" || pieFlag {
			r.Kind = KindPIE
		} else {
			r.Kind = KindShared
		}
		r.PIE = Yes
	case elf.ET_REL:
		r.Kind = KindObject
	case elf.ET_CORE:
		r.Kind = KindCore
		return r, nil
	}
	switch {
	case relro && now:
		r.RELRO = "full"
	case relro:
		r.RELRO = "partial"
	case f.Type != elf.ET_REL:
		r.RELRO = "none"
	}
	r.Static = !dynamic && r.Interp == ""
	r.Libraries, _ = f.ImportedLibraries()
	rp, _ := f.DynString(elf.DT_RPATH)
	rp2, _ := f.DynString(elf.DT_RUNPATH)
	r.RPath = strings.Join(append(rp, rp2...), ":")

	syms, _ := f.DynamicSymbols()
	all, symErr := f.Symbols()
	r.Stripped = symErr != nil
	syms = append(syms, all...)
	canary, fortify := false, false
	for _, s := range syms {
		name := s.Name
		if i := strings.IndexByte(name, '@'); i > 0 {
			name = name[:i]
		}
		switch {
		case name == "__stack_chk_fail" || name == "__stack_chk_guard" || name == "__stack_chk_fail_local":
			canary = true
		case strings.HasPrefix(name, "__") && strings.HasSuffix(name, "_chk"):
			fortify = true
		}
	}
	if len(syms) > 0 {
		r.Canary, r.Fortify = tri(canary), tri(fortify)
	}
	if r.Go != "" || f.Section(".go.buildinfo") != nil || f.Section(".note.go.buildid") != nil {
		// Go has no C canaries or FORTIFY: its own checks do that work
		r.Canary, r.Fortify = Unknown, Unknown
	}
	for _, s := range f.Sections {
		if strings.HasPrefix(s.Name, ".debug_") || strings.HasPrefix(s.Name, ".zdebug_") {
			r.DebugInfo = true
		}
		if strings.HasPrefix(s.Name, "UPX") {
			r.Packed = "UPX"
		}
		if s.Flags&elf.SHF_EXECINSTR != 0 && s.Type != elf.SHT_NOBITS {
			if s.Flags&elf.SHF_WRITE != 0 {
				r.WX = append(r.WX, s.Name)
			}
			if e := entropy(s.Open()); e > packedEntropy {
				r.Entropy = append(r.Entropy, s.Name)
			}
		}
	}
	if r.Packed == "" && hasUPX(rd) {
		r.Packed = "UPX"
	}
	return r, nil
}

// hasUPX looks for UPX's marks in the first 4 KiB (UPX! after the headers).
func hasUPX(rd io.ReaderAt) bool {
	b := make([]byte, 4096)
	n, _ := rd.ReadAt(b, 0)
	return strings.Contains(string(b[:n]), "UPX!")
}

// PE header bits.
const (
	peRelocsStripped = 0x0001
	peDLL            = 0x2000
	peHighEntropyVA  = 0x0020
	peDynamicBase    = 0x0040
	peNXCompat       = 0x0100
	peGuardCF        = 0x4000
	scnExecute       = 0x20000000
	scnWrite         = 0x80000000
)

var subsystems = map[uint16]string{1: "native (driver)", 2: "GUI", 3: "console", 9: "Windows CE", 10: "EFI application", 11: "EFI boot driver", 12: "EFI runtime driver", 14: "Xbox", 16: "boot application"}

func inspectPE(rd io.ReaderAt) (*Report, error) {
	f, err := pe.NewFile(rd)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := &Report{Format: "PE", Kind: KindExec}
	switch f.Machine {
	case pe.IMAGE_FILE_MACHINE_AMD64:
		r.Arch = "x86-64"
	case pe.IMAGE_FILE_MACHINE_I386:
		r.Arch = "x86"
	case pe.IMAGE_FILE_MACHINE_ARM64:
		r.Arch = "ARM64"
	case pe.IMAGE_FILE_MACHINE_ARMNT:
		r.Arch = "ARM"
	default:
		r.Arch = "0x" + strings.ToUpper(hex16(f.Machine))
	}
	if f.Characteristics&peDLL != 0 {
		r.Kind = KindDLL
	}
	var dll uint16
	var dirs []pe.DataDirectory
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		r.Bits, dll, dirs = 64, oh.DllCharacteristics, oh.DataDirectory[:oh.NumberOfRvaAndSizes]
		r.Subsystem = subsystems[oh.Subsystem]
		r.HighASLR = tri(dll&peHighEntropyVA != 0 && dll&peDynamicBase != 0)
	case *pe.OptionalHeader32:
		r.Bits, dll, dirs = 32, oh.DllCharacteristics, oh.DataDirectory[:oh.NumberOfRvaAndSizes]
		r.Subsystem = subsystems[oh.Subsystem]
	default:
		r.Kind = KindObject
	}
	if f.OptionalHeader != nil {
		r.PIE = tri(dll&peDynamicBase != 0 && f.Characteristics&peRelocsStripped == 0)
		r.NX = tri(dll&peNXCompat != 0)
		r.CFG = tri(dll&peGuardCF != 0)
	}
	if len(dirs) > 4 && dirs[4].Size > 0 {
		r.Signed = true
	}
	if len(dirs) > 14 && dirs[14].Size > 0 {
		r.DotNet = true
	}
	seen := map[string]bool{}
	syms, _ := f.ImportedSymbols()
	for _, s := range syms {
		if i := strings.LastIndexByte(s, ':'); i >= 0 {
			d := strings.ToLower(s[i+1:])
			if !seen[d] {
				seen[d] = true
				r.Libraries = append(r.Libraries, s[i+1:])
			}
		}
	}
	sort.Strings(r.Libraries)
	r.Stripped = f.FileHeader.NumberOfSymbols == 0
	for _, s := range f.Sections {
		name := s.Name
		if strings.HasPrefix(name, "UPX") {
			r.Packed = "UPX"
		}
		if strings.HasPrefix(name, ".debug") || strings.HasPrefix(name, "/") {
			r.DebugInfo = true
		}
		if s.Characteristics&scnExecute != 0 {
			if s.Characteristics&scnWrite != 0 {
				r.WX = append(r.WX, name)
			}
			if e := entropy(s.Open()); e > packedEntropy {
				r.Entropy = append(r.Entropy, name)
			}
		}
	}
	return r, nil
}

func hex16(v uint16) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[v>>12&15], digits[v>>8&15], digits[v>>4&15], digits[v&15]})
}

func inspectMachO(rd io.ReaderAt) (*Report, error) {
	f, err := macho.NewFile(rd)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := &Report{Format: "Mach-O", Arch: f.Cpu.String(), Bits: 32}
	if f.Magic == macho.Magic64 {
		r.Bits = 64
	}
	switch f.Type {
	case macho.TypeExec:
		r.Kind = KindExec
		r.PIE = tri(f.Flags&macho.FlagPIE != 0)
	case macho.TypeDylib:
		r.Kind, r.PIE = KindShared, Yes
	case macho.TypeBundle:
		r.Kind = KindBundle
	case macho.TypeObj:
		r.Kind = KindObject
	}
	r.NX = tri(f.Flags&macho.FlagAllowStackExecution == 0)
	r.Libraries, _ = f.ImportedLibraries()
	syms, _ := f.ImportedSymbols()
	canary := false
	for _, s := range syms {
		if s == "___stack_chk_fail" || s == "___stack_chk_guard" {
			canary = true
		}
	}
	r.Canary = tri(canary)
	r.Stripped = f.Symtab == nil
	for _, l := range f.Loads {
		if b := l.Raw(); len(b) >= 4 && f.ByteOrder.Uint32(b) == 0x1d { // LC_CODE_SIGNATURE
			r.Signed = true
		}
	}
	return r, nil
}
