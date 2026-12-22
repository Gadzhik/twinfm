// Package prochunt looks among the running processes for the signs that
// malware leaves: a program whose file was deleted or that runs from
// memory, a shell wired to a network connection (a reverse shell),
// libraries forced in with LD_PRELOAD, a program dressed as a kernel
// thread or as a Windows system program, programs in temporary folders,
// system programs no package installed, and processes hidden from the
// process list.
package prochunt

import (
	"sort"
	"strings"
)

// Status of a finding.
type Status int

const (
	Bad Status = iota
	Warn
	Info
)

// Finding is one sign on one process. Kind and Detail are English
// texts the UI translates; Detail is a format for Args.
type Finding struct {
	PID    int32
	Name   string
	Exe    string
	User   string
	Status Status
	Kind   string
	Detail string
	Args   []any
}

// Result is a scan.
type Result struct {
	Findings   []Finding
	Scanned    int // processes looked at
	Unreadable int // of other users: their details are closed without an administrator
	Hidden     []int32
	HiddenDone bool // the hidden-process check ran
}

// Texts are the kinds and details, for the translations.
var Texts = []string{
	"Program file deleted", "its file %s was deleted after it started: a usual way to hide",
	"Program updated on disk", "a newer %s is installed: restart it to run the update",
	"Runs from memory", "it has no file on disk (%s): some sandboxes do this, and so does malware",
	"Shell wired to the network", "%s reads and writes a network connection to %s: this is how a reverse shell looks",
	"Libraries forced in (LD_PRELOAD)", "loads %s before its own libraries",
	"Libraries forced in from installed packages",
	"An AppImage", "%s, mounted read-only from its file",
	"System-wide forced library", "/etc/ld.so.preload loads %s into every program",
	"Pretends to be a kernel thread", "it calls itself %s but is the program %s",
	"Runs from a temporary folder", "%s: anyone may write there",
	"A Go program being tested or run", "%s",
	"Deleted library loaded", "%s was deleted after it was loaded",
	"Library from a temporary folder", "%s",
	"Not from any package", "%s is in a system folder but no installed package owns it",
	"Traced by another program", "process %d (%s) watches it, as a debugger does",
	"Named like a Windows program", "%s normally runs from %s, this one from %s",
	"Named almost like a Windows program", "%s looks like %s",
	"Hidden process", "process %d answers but is missing from the process list: a rootkit hides processes this way",
	"%s: downloaded and unpacked files land there; installed programs do not run from it",
}

// temp says whether a path is in a folder anyone may write.
func temp(p string) (string, bool) {
	for _, d := range []string{"/tmp/", "/var/tmp/", "/dev/shm/", "/run/user/"} {
		if strings.HasPrefix(p, d) {
			return strings.TrimSuffix(d, "/"), true
		}
	}
	return "", false
}

var shells = []string{"sh", "bash", "dash", "zsh", "ksh", "mksh", "fish", "ash", "csh", "tcsh", "busybox", "nc", "ncat", "netcat", "socat", "perl", "ruby", "php", "lua", "telnet"}

func shellLike(name string) bool {
	for _, s := range shells {
		if name == s {
			return true
		}
	}
	return strings.HasPrefix(name, "python") || strings.HasPrefix(name, "nc.")
}

// windowsSystem are programs malware likes to borrow the names of, and
// where Windows keeps them (under %SystemRoot%).
var windowsSystem = map[string]string{
	"svchost.exe": `System32`, "lsass.exe": `System32`, "csrss.exe": `System32`, "winlogon.exe": `System32`,
	"services.exe": `System32`, "smss.exe": `System32`, "wininit.exe": `System32`, "spoolsv.exe": `System32`,
	"taskhostw.exe": `System32`, "dllhost.exe": `System32`, "conhost.exe": `System32`, "rundll32.exe": `System32`,
	"lsm.exe": `System32`, "taskmgr.exe": `System32`, "explorer.exe": ``, "dwm.exe": `System32`, "sihost.exe": `System32`,
	"ctfmon.exe": `System32`, "fontdrvhost.exe": `System32`, "audiodg.exe": `System32`, "wuauclt.exe": `System32`,
}

// lookalike says which system name s nearly is: one letter changed,
// added, removed or two swapped.
func lookalike(s string) (string, bool) {
	s = strings.ToLower(s)
	if _, ok := windowsSystem[s]; ok {
		return "", false
	}
	var hits []string
	for name := range windowsSystem {
		if near(s, name) {
			hits = append(hits, name)
		}
	}
	sort.Strings(hits)
	return strings.Join(hits, " / "), len(hits) > 0
}

func near(a, b string) bool {
	if a == b || len(a) < 6 {
		return false
	}
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	switch {
	case la == lb:
		var diff []int
		for i := range ra {
			if ra[i] != rb[i] {
				diff = append(diff, i)
			}
		}
		if len(diff) == 1 {
			return true
		}
		return len(diff) == 2 && diff[1] == diff[0]+1 && ra[diff[0]] == rb[diff[1]] && ra[diff[1]] == rb[diff[0]]
	case la == lb+1:
		return oneInsert(rb, ra)
	case lb == la+1:
		return oneInsert(ra, rb)
	}
	return false
}

// oneInsert: long is short with one rune added.
func oneInsert(short, long []rune) bool {
	i := 0
	for i < len(short) && short[i] == long[i] {
		i++
	}
	return string(short[i:]) == string(long[i+1:])
}

// winPlace says what is wrong with a Windows program's name and with
// where it runs from: both, as a look-alike name in a temporary folder
// is two signs.
func winPlace(name, exe, sysRoot string) []Finding {
	var out []Finding
	ln := strings.ToLower(name)
	le := strings.ToLower(exe)
	root := strings.ToLower(strings.TrimRight(sysRoot, `\`))
	if sub, ok := windowsSystem[ln]; ok && exe != "" {
		want := root
		if sub != "" {
			want += `\` + strings.ToLower(sub)
		}
		dir := le[:max(0, strings.LastIndex(le, `\`))]
		if dir != want && !(sub != "" && dir == root+`\syswow64`) {
			out = append(out, Finding{Status: Bad, Kind: "Named like a Windows program", Detail: "%s normally runs from %s, this one from %s", Args: []any{name, sysRoot + `\` + sub, exe}})
		}
	}
	if sys, ok := lookalike(ln); ok {
		out = append(out, Finding{Status: Bad, Kind: "Named almost like a Windows program", Detail: "%s looks like %s", Args: []any{name, sys}})
	}
	for _, d := range []string{`\appdata\local\temp\`, `\windows\temp\`, `\users\public\`, `\downloads\`} {
		if strings.Contains(le, d) {
			detail := "%s: downloaded and unpacked files land there; installed programs do not run from it"
			if d == `\windows\temp\` || d == `\users\public\` {
				detail = "%s: anyone may write there"
			}
			out = append(out, Finding{Status: Warn, Kind: "Runs from a temporary folder", Detail: detail, Args: []any{exe}})
			break
		}
	}
	return out
}
