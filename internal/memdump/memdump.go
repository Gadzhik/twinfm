// Package memdump looks at a process's memory: the map of its regions and
// the signs of code that was not loaded from a file, a dump of the memory
// into a file (gcore on Linux, MiniDumpWriteDump on Windows), and what a
// Linux dump holds: whole programs in memory not loaded from a file,
// secrets and internet addresses in the program's own data.
package memdump

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"twinfm/internal/maldoc"
)

// Region is one mapping of a process's memory.
type Region struct {
	Start, End uint64
	Perms      string // "r-xp"
	Offset     uint64
	Path       string // the file, "[heap]", "[stack]", "" for anonymous memory
}

// Size of the region in bytes.
func (r Region) Size() uint64 { return r.End - r.Start }

// Exec, Write: the region's rights.
func (r Region) Exec() bool  { return len(r.Perms) > 2 && r.Perms[2] == 'x' }
func (r Region) Write() bool { return len(r.Perms) > 1 && r.Perms[1] == 'w' }

// Anonymous: not backed by a file.
func (r Region) Anonymous() bool {
	return r.Path == "" || strings.HasPrefix(r.Path, "[") || strings.HasPrefix(r.Path, "/memfd:") ||
		strings.HasPrefix(r.Path, "/dev/zero") || strings.HasSuffix(r.Path, " (deleted)")
}

// Kernel: the kernel's own small regions, in every process.
func (r Region) Kernel() bool {
	return r.Path == "[vdso]" || r.Path == "[vsyscall]" || r.Path == "[uprobes]"
}

// ErrUnsupported: no memory map or dump on this system.
var ErrUnsupported = errors.New("not supported on this system")

// Regions reads /proc/PID/maps (Linux).
func Regions(pid int) ([]Region, error) {
	f, err := os.Open(filepath.Join(procRoot, strconv.Itoa(pid), "maps"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if _, e := os.Stat(procRoot + "/self/maps"); e != nil {
				return nil, ErrUnsupported
			}
		}
		return nil, err
	}
	defer f.Close()
	return parseMaps(f)
}

var procRoot = "/proc"

func parseMaps(f *os.File) ([]Region, error) {
	var out []Region
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if r, ok := parseLine(sc.Text()); ok {
			out = append(out, r)
		}
	}
	return out, sc.Err()
}

// parseLine reads "start-end perms offset dev inode path".
func parseLine(l string) (Region, bool) {
	fs := strings.Fields(l)
	if len(fs) < 5 {
		return Region{}, false
	}
	a, b, ok := strings.Cut(fs[0], "-")
	if !ok {
		return Region{}, false
	}
	s, err1 := strconv.ParseUint(a, 16, 64)
	e, err2 := strconv.ParseUint(b, 16, 64)
	off, err3 := strconv.ParseUint(fs[2], 16, 64)
	if err1 != nil || err2 != nil || err3 != nil || e < s {
		return Region{}, false
	}
	r := Region{Start: s, End: e, Perms: fs[1], Offset: off}
	// the path may hold spaces: everything after the fifth field
	rest := l
	for n := 0; n < 5 && rest != ""; n++ {
		rest = strings.TrimLeft(rest, " \t")
		if i := strings.IndexAny(rest, " \t"); i >= 0 {
			rest = rest[i:]
		} else {
			rest = ""
		}
	}
	r.Path = strings.TrimSpace(rest)
	return r, true
}

func hexRange(r Region) string { return fmt.Sprintf("%x-%x", r.Start, r.End) }

// Look judges the map: memory that runs code but holds no file's code.
func Look(regs []Region) []maldoc.Finding {
	var out []maldoc.Finding
	add := func(l maldoc.Level, detail, text string, args ...any) {
		out = append(out, maldoc.Finding{Level: l, Text: text, Args: args, Detail: detail})
	}
	var anonX, rwx []string
	var anonSize uint64
	for _, r := range regs {
		switch {
		case !r.Exec():
		case r.Path == "[stack]" || r.Path == "[heap]":
			if r.Path == "[stack]" {
				add(maldoc.Bad, hexRange(r)+" "+r.Perms, "the stack can run code: programs do not need this, exploits do")
			} else {
				add(maldoc.Bad, hexRange(r)+" "+r.Perms, "the heap can run code: programs do not need this, exploits do")
			}
			continue
		case r.Kernel():
			continue
		case strings.HasPrefix(r.Path, "/memfd:"):
			add(maldoc.Warn, hexRange(r), "runs code from a file that exists only in memory (%s)", strings.TrimSuffix(r.Path, " (deleted)"))
		case strings.HasSuffix(r.Path, " (deleted)") && !strings.HasPrefix(r.Path, "/dev/"):
			add(maldoc.Warn, hexRange(r), "runs code from a file deleted since (%s)", strings.TrimSuffix(r.Path, " (deleted)"))
		case r.Anonymous():
			anonX = append(anonX, hexRange(r)+" "+r.Perms)
			anonSize += r.Size()
		}
		if r.Exec() && r.Write() {
			rwx = append(rwx, hexRange(r)+" "+r.Perms+" "+r.Path)
		}
	}
	if len(anonX) > 0 {
		add(maldoc.Warn, strings.Join(first(anonX, 30), "\n"), "executable memory not loaded from a file: %d regions, %s. JIT compilers (browsers, Java, .NET, JavaScript) make it; so does code put in from outside", len(anonX), size(anonSize))
	}
	if len(rwx) > 0 {
		add(maldoc.Warn, strings.Join(first(rwx, 30), "\n"), "memory that can be both written and run: %d regions (some JIT compilers do this; most programs do not)", len(rwx))
	}
	return out
}

func first(s []string, n int) []string { return s[:min(len(s), n)] }

func size(n uint64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n>>10)
}
