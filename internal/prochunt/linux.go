//go:build linux

package prochunt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// ProcRoot is /proc; tests point it elsewhere.
var ProcRoot = "/proc"

type mount struct {
	dir string
	ro  bool
	fs  string
}

// mounts reads /proc/self/mountinfo.
func mounts() []mount {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	var out []mount
	for _, l := range strings.Split(string(b), "\n") {
		fs := strings.Fields(l)
		i := slices.Index(fs, "-")
		if len(fs) < 6 || i < 0 || i+1 >= len(fs) {
			continue
		}
		dir := strings.ReplaceAll(fs[4], `\040`, " ")
		out = append(out, mount{dir, slices.Contains(strings.Split(fs[5], ","), "ro"), fs[i+1]})
	}
	return out
}

// mountOf is the mount holding p.
func mountOf(ms []mount, p string) mount {
	var best mount
	for _, m := range ms {
		if (p == m.dir || strings.HasPrefix(p, strings.TrimSuffix(m.dir, "/")+"/")) && len(m.dir) > len(best.dir) {
			best = m
		}
	}
	return best
}

// writableTemp says whether p is in a temporary folder anyone may write:
// an AppImage's read-only mount under /tmp is not.
func writableTemp(ms []mount, p string) (bool, mount) {
	if _, ok := temp(p); !ok {
		return false, mount{}
	}
	m := mountOf(ms, p)
	return !m.ro, m
}

type pinfo struct {
	pid    int32
	name   string
	uid    string
	tracer int32
	exe    string
	exeErr error
	argv0  string
}

func readStatus(dir string) (name, uid string, tgid, tracer int32) {
	b, _ := os.ReadFile(filepath.Join(dir, "status"))
	for _, l := range strings.Split(string(b), "\n") {
		k, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		switch k {
		case "Name":
			name = v
		case "Uid":
			uid = strings.Fields(v + " ")[0]
		case "Tgid":
			n, _ := strconv.Atoi(v)
			tgid = int32(n)
		case "TracerPid":
			n, _ := strconv.Atoi(v)
			tracer = int32(n)
		}
	}
	return
}

var userNames = map[string]string{}

func userName(uid string) string {
	if n, ok := userNames[uid]; ok {
		return n
	}
	n := uid
	if u, err := user.LookupId(uid); err == nil {
		n = u.Username
	}
	userNames[uid] = n
	return n
}

// Scan looks at every process.
func Scan(ctx context.Context) (*Result, error) {
	ents, err := os.ReadDir(ProcRoot)
	if err != nil {
		return nil, err
	}
	r := &Result{}
	listed := map[int32]bool{}
	var ps []pinfo
	for _, e := range ents {
		n, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		listed[int32(n)] = true
		dir := filepath.Join(ProcRoot, e.Name())
		name, uid, _, tracer := readStatus(dir)
		if name == "" {
			continue
		}
		p := pinfo{pid: int32(n), name: name, uid: uid, tracer: tracer}
		p.exe, p.exeErr = os.Readlink(filepath.Join(dir, "exe"))
		if cl, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil {
			p.argv0 = string(bytes.SplitN(cl, []byte{0}, 2)[0])
		}
		if p.exeErr != nil {
			if os.IsPermission(p.exeErr) {
				r.Unreadable++
			}
			// a kernel thread has no program file
			continue
		}
		r.Scanned++
		ps = append(ps, p)
	}
	names := map[int32]string{}
	for _, p := range ps {
		names[p.pid] = p.name
	}
	var sysExes []string
	ms := mounts()
	for _, p := range ps {
		r.Findings = append(r.Findings, inspect(p, names, ms)...)
		exe := strings.TrimSuffix(p.exe, " (deleted)")
		if p.exe == exe && systemDir(exe) {
			sysExes = append(sysExes, exe)
		}
	}
	for _, fd := range r.Findings {
		if fd.Kind == "Libraries forced in (LD_PRELOAD)" {
			sysExes = append(sysExes, preloads(fd.Args[0].(string))...)
		}
	}
	if s, err := os.ReadFile("/etc/ld.so.preload"); err == nil && ProcRoot == "/proc" {
		if libs := strings.Fields(stripComments(string(s))); len(libs) > 0 {
			r.Findings = append(r.Findings, Finding{Status: Bad, Kind: "System-wide forced library", Detail: "/etc/ld.so.preload loads %s into every program", Args: []any{strings.Join(libs, ", ")}})
		}
	}
	if ProcRoot == "/proc" {
		un := unowned(ctx, sysExes)
		// a preload of libraries from installed packages is a program's own way (stdbuf, layer shells)
		for i, fd := range r.Findings {
			if fd.Kind != "Libraries forced in (LD_PRELOAD)" {
				continue
			}
			owned := true
			for _, l := range preloads(fd.Args[0].(string)) {
				owned = owned && systemDir(l) && !slices.Contains(un, l)
			}
			if owned {
				r.Findings[i].Status = Info
				r.Findings[i].Kind, r.Findings[i].Detail = "Libraries forced in from installed packages", "loads %s before its own libraries"
			}
		}
		for _, exe := range un {
			for _, p := range ps {
				if p.exe == exe {
					r.Findings = append(r.Findings, f(p, Warn, "Not from any package", "%s is in a system folder but no installed package owns it", exe))
					break
				}
			}
		}
		r.Hidden, r.HiddenDone = hidden(listed), true
		for _, pid := range r.Hidden {
			r.Findings = append(r.Findings, Finding{PID: pid, Status: Bad, Kind: "Hidden process", Detail: "process %d answers but is missing from the process list: a rootkit hides processes this way", Args: []any{pid}})
		}
	}
	sort.SliceStable(r.Findings, func(i, j int) bool { return r.Findings[i].Status < r.Findings[j].Status })
	return r, nil
}

func stripComments(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if i := strings.IndexByte(l, '#'); i >= 0 {
			l = l[:i]
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func f(p pinfo, st Status, kind, detail string, args ...any) Finding {
	return Finding{PID: p.pid, Name: p.name, Exe: p.exe, User: userName(p.uid), Status: st, Kind: kind, Detail: detail, Args: args}
}

// preloads splits LD_PRELOAD (spaces or colons).
func preloads(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ':' })
}

func inspect(p pinfo, names map[int32]string, ms []mount) []Finding {
	var out []Finding
	dir := filepath.Join(ProcRoot, strconv.Itoa(int(p.pid)))
	exe := p.exe
	switch {
	case strings.HasPrefix(exe, "/memfd:"):
		out = append(out, f(p, Warn, "Runs from memory", "it has no file on disk (%s): some sandboxes do this, and so does malware", strings.TrimSuffix(exe, " (deleted)")))
	case strings.HasSuffix(exe, " (deleted)"):
		path := strings.TrimSuffix(exe, " (deleted)")
		if _, err := os.Stat(path); err == nil {
			out = append(out, f(p, Info, "Program updated on disk", "a newer %s is installed: restart it to run the update", path))
		} else {
			out = append(out, f(p, Bad, "Program file deleted", "its file %s was deleted after it started: a usual way to hide", path))
		}
	}
	plain := strings.TrimSuffix(exe, " (deleted)")
	if strings.HasPrefix(plain, "/tmp/go-build") {
		out = append(out, f(p, Info, "A Go program being tested or run", "%s", plain))
	} else if w, m := writableTemp(ms, plain); w {
		out = append(out, f(p, Warn, "Runs from a temporary folder", "%s: anyone may write there", plain))
	} else if strings.HasSuffix(m.fs, ".AppImage") || strings.HasPrefix(m.dir, "/tmp/.mount_") {
		if !hasAppImageInfo(out) {
			out = append(out, f(p, Info, "An AppImage", "%s, mounted read-only from its file", plain))
		}
	}
	if a := p.argv0; strings.HasPrefix(a, "[") && strings.HasSuffix(a, "]") {
		out = append(out, f(p, Bad, "Pretends to be a kernel thread", "it calls itself %s but is the program %s", a, plain))
	}
	if env, err := os.ReadFile(filepath.Join(dir, "environ")); err == nil {
		for _, kv := range bytes.Split(env, []byte{0}) {
			if v, ok := bytes.CutPrefix(kv, []byte("LD_PRELOAD=")); ok && len(bytes.TrimSpace(v)) > 0 {
				out = append(out, f(p, Warn, "Libraries forced in (LD_PRELOAD)", "loads %s before its own libraries", string(v)))
			}
		}
	}
	if shellLike(p.name) {
		if remote, ok := netShell(dir); ok {
			out = append(out, f(p, Bad, "Shell wired to the network", "%s reads and writes a network connection to %s: this is how a reverse shell looks", p.name, remote))
		}
	}
	if p.tracer > 0 {
		tn := names[p.tracer]
		st := Warn
		switch tn {
		case "gdb", "strace", "ltrace", "lldb", "lldb-server", "dlv", "perf", "valgrind", "rr", "gdbserver":
			st = Info
		}
		out = append(out, f(p, st, "Traced by another program", "process %d (%s) watches it, as a debugger does", p.tracer, tn))
	}
	out = append(out, maps(p, dir, ms)...)
	return out
}

func hasAppImageInfo(fs []Finding) bool {
	for _, f := range fs {
		if f.Kind == "An AppImage" {
			return true
		}
	}
	return false
}

// maps reports libraries loaded from deleted files or temporary folders.
func maps(p pinfo, dir string, ms []mount) []Finding {
	fh, err := os.Open(filepath.Join(dir, "maps"))
	if err != nil {
		return nil
	}
	defer fh.Close()
	seen := map[string]bool{}
	var out []Finding
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 6 {
			continue
		}
		perms := fs[1]
		path := strings.Join(fs[5:], " ")
		if !strings.Contains(perms, "x") || !strings.HasPrefix(path, "/") || seen[path] {
			continue
		}
		seen[path] = true
		plain := strings.TrimSuffix(path, " (deleted)")
		if plain == strings.TrimSuffix(p.exe, " (deleted)") || !strings.Contains(filepath.Base(plain), ".so") {
			continue
		}
		if plain != path {
			if _, err := os.Stat(plain); err == nil {
				continue // updated on disk: the program's restart is noted elsewhere
			}
			out = append(out, f(p, Warn, "Deleted library loaded", "%s was deleted after it was loaded", plain))
		} else if w, _ := writableTemp(ms, plain); w && !strings.HasPrefix(plain, "/tmp/go-build") {
			out = append(out, f(p, Warn, "Library from a temporary folder", "%s", plain))
		}
	}
	return out
}

// netShell says whether a process's input and output are a TCP or UDP
// socket, and to where.
func netShell(dir string) (string, bool) {
	var inodes []string
	for _, fd := range []string{"0", "1"} {
		t, err := os.Readlink(filepath.Join(dir, "fd", fd))
		if err != nil || !strings.HasPrefix(t, "socket:[") {
			return "", false
		}
		inodes = append(inodes, strings.TrimSuffix(strings.TrimPrefix(t, "socket:["), "]"))
	}
	for _, tbl := range []string{"tcp", "tcp6", "udp", "udp6"} {
		if remote, ok := socketRemote(filepath.Join(dir, "net", tbl), inodes[0]); ok {
			return remote, true
		}
	}
	return "", false // a unix socket: systemd, an IDE
}

// socketRemote finds a socket's far end in /proc/<pid>/net/tcp and the like.
func socketRemote(table, inode string) (string, bool) {
	b, err := os.ReadFile(table)
	if err != nil {
		return "", false
	}
	for _, l := range strings.Split(string(b), "\n")[1:] {
		fs := strings.Fields(l)
		if len(fs) < 10 || fs[9] != inode {
			continue
		}
		return hexAddr(fs[2]), true
	}
	return "", false
}

// hexAddr reads "0100007F:1F90" (IPv4) or the 32-digit IPv6 form, both
// in the kernel's byte order (32-bit words in host order: little endian here).
func hexAddr(s string) string {
	a, p, ok := strings.Cut(s, ":")
	if !ok {
		return s
	}
	b, err := hex.DecodeString(a)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return s
	}
	for i := 0; i+4 <= len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	port, _ := strconv.ParseUint(p, 16, 16)
	addr, _ := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(addr.Unmap(), uint16(port)).String()
}

func systemDir(p string) bool {
	for _, d := range []string{"/usr/", "/bin/", "/sbin/", "/lib/", "/lib64/"} {
		if strings.HasPrefix(p, d) && !strings.HasPrefix(p, "/usr/local/") {
			return true
		}
	}
	return false
}

// unowned lists the files no installed package owns (pacman or dpkg).
func unowned(ctx context.Context, files []string) []string {
	if len(files) == 0 {
		return nil
	}
	sort.Strings(files)
	files = uniq(files)
	var out []string
	if bin, err := exec.LookPath("pacman"); err == nil {
		cmd := exec.CommandContext(ctx, bin, append([]string{"-Qqo", "--"}, files...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		cmd.Run()
		for _, l := range strings.Split(stderr.String(), "\n") {
			if _, p, ok := strings.Cut(l, "No package owns "); ok {
				out = append(out, strings.TrimSpace(p))
			}
		}
		return out
	}
	if bin, err := exec.LookPath("dpkg-query"); err == nil {
		cmd := exec.CommandContext(ctx, bin, append([]string{"-S", "--"}, files...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		cmd.Run()
		for _, l := range strings.Split(stderr.String(), "\n") {
			if _, p, ok := strings.Cut(l, "no path found matching pattern "); ok {
				out = append(out, strings.TrimSpace(p))
			}
		}
	}
	return out
}

func uniq(s []string) []string {
	var out []string
	for i, x := range s {
		if i == 0 || x != s[i-1] {
			out = append(out, x)
		}
	}
	return out
}

// hidden finds processes that answer a signal but are missing from
// /proc's listing (threads are reachable but not listed: they are told
// apart by their thread group).
func hidden(listed map[int32]bool) []int32 {
	max := 1 << 22
	if b, err := os.ReadFile("/proc/sys/kernel/pid_max"); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			max = n
		}
	}
	var cand []int32
	for pid := 1; pid < max; pid++ {
		if listed[int32(pid)] {
			continue
		}
		if err := syscall.Kill(pid, 0); err == nil || err == syscall.EPERM {
			cand = append(cand, int32(pid))
		}
	}
	if len(cand) == 0 {
		return nil
	}
	// look again: processes start and end all the time
	ents, _ := os.ReadDir("/proc")
	now := map[int32]bool{}
	for _, e := range ents {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			now[int32(n)] = true
		}
	}
	var out []int32
	for _, pid := range cand {
		if now[pid] {
			continue
		}
		_, _, tgid, _ := readStatus(fmt.Sprintf("/proc/%d", pid))
		if tgid != 0 && tgid != pid {
			continue // a thread of process tgid
		}
		if err := syscall.Kill(int(pid), 0); err != nil && err != syscall.EPERM {
			continue // it ended
		}
		out = append(out, pid) // tgid 0: no status at all, though it answers
	}
	return out
}
