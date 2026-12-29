// Package malscan looks for malware with the scanners installed on the
// computer: ClamAV's clamscan (its virus database) and YARA (rules the
// user keeps). Nothing is sent anywhere.
package malscan

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"twinfm/internal/platform"
)

// Finding is one thing found.
type Finding struct {
	Engine string // ClamAV, YARA
	Name   string // the signature or rule
	Path   string
	Note   string // a YARA rule's description, its rules file
}

// Report is a scan's result.
type Report struct {
	Findings []Finding
	Problems []string // rules files that did not compile, scanner errors
	Engines  []string // the engines that ran
}

// ErrNoDatabase: ClamAV has no virus database yet.
var ErrNoDatabase = errors.New("ClamAV has no virus database yet: run sudo freshclam (or start the clamav-freshclam service) once")

var lookPath = exec.LookPath

// ClamAV is clamscan's path, "" when it is not installed.
func ClamAV() string {
	for _, n := range []string{"clamscan"} {
		if p, err := lookPath(n); err == nil {
			return p
		}
	}
	if runtime.GOOS == "windows" {
		for _, p := range []string{`C:\Program Files\ClamAV\clamscan.exe`, `C:\Program Files (x86)\ClamAV\clamscan.exe`} {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

// YARA is yara's path, "" when it is not installed.
func YARA() string {
	for _, n := range []string{"yara", "yara64"} {
		if p, err := lookPath(n); err == nil {
			return p
		}
	}
	return ""
}

// MaxFile is the biggest file scanned, in MB.
const MaxFile = 256

// Clam scans target (a file or folder, with its folders) with clamscan.
// db, if given, is a database file or folder to use instead of the
// installed one. It gives what was found, the files that could not be
// read, and how many files were scanned.
func Clam(ctx context.Context, bin, target, db string) ([]Finding, []string, int, error) {
	args := []string{"-r", "--no-summary", "--stdout",
		fmt.Sprintf("--max-filesize=%dM", MaxFile), fmt.Sprintf("--max-scansize=%dM", MaxFile)}
	if db != "" {
		args = append(args, "-d", db)
	}
	args = append(args, "--", target)
	c := exec.CommandContext(ctx, bin, args...)
	platform.HideWindow(c)
	var errb bytes.Buffer
	c.Stderr = &errb
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, nil, 0, err
	}
	if err := c.Start(); err != nil {
		return nil, nil, 0, err
	}
	// one line a file: "path: OK", "path: Name FOUND", "path: Access denied"…
	var found []Finding
	var problems []string
	scanned, more := 0, 0
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		i := strings.LastIndex(l, ": ")
		if i <= 0 {
			continue
		}
		path, what := l[:i], l[i+2:]
		switch {
		case what == "OK":
			scanned++
		case strings.HasSuffix(what, " FOUND"):
			scanned++
			found = append(found, Finding{Engine: "ClamAV", Path: path, Name: strings.TrimSuffix(what, " FOUND")})
		case what == "Empty file", what == "Symbolic link", what == "Excluded":
		default:
			if len(problems) < 200 {
				problems = append(problems, "ClamAV: "+l)
			} else {
				more++
			}
		}
	}
	err = c.Wait()
	// an empty database folder, or none at all (ClamAV for Windows
	// unzipped: its database folder comes with the first freshclam)
	if e := errb.String(); strings.Contains(e, "No supported database files found") || strings.Contains(e, "cl_load: No such file or directory") {
		return nil, nil, 0, ErrNoDatabase
	}
	if more > 0 {
		problems = append(problems, fmt.Sprintf("ClamAV: … %d more", more))
	}
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		return nil, nil, 0, err
	}
	if ctx.Err() != nil {
		return nil, nil, 0, ctx.Err()
	}
	// 2: an error; with files scanned or named as unreadable, only some failed
	if ee != nil && ee.ExitCode() == 2 && scanned == 0 && len(problems) == 0 && len(found) == 0 {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = "clamscan failed"
		}
		return nil, nil, 0, errors.New(firstLines(msg, 4))
	}
	return found, problems, scanned, nil
}

func firstLines(s string, n int) string {
	ls := strings.Split(s, "\n")
	if len(ls) > n {
		ls = ls[:n]
	}
	return strings.Join(ls, "\n")
}

// RuleFiles gives the YARA rules files at p: p itself, or the .yar and
// .yara files in it and its folders.
func RuleFiles(p string) []string {
	fi, err := os.Stat(p)
	if err != nil {
		return nil
	}
	if !fi.IsDir() {
		return []string{p}
	}
	var out []string
	filepath.WalkDir(p, func(f string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(f)) {
		case ".yar", ".yara":
			out = append(out, f)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

var descRe = regexp.MustCompile(`description="((?:[^"\\]|\\.)*)"`)

// Yara scans target with the rules files. A file that does not compile
// is left out and named in the problems.
func Yara(ctx context.Context, bin, target string, rules []string) ([]Finding, []string, error) {
	var good, problems []string
	for _, r := range rules {
		c := exec.CommandContext(ctx, bin, "-w", r, os.DevNull)
		if runtime.GOOS == "windows" {
			c = exec.CommandContext(ctx, bin, "-w", r, rules[0]) // any small file
		}
		platform.HideWindow(c)
		if out, err := c.CombinedOutput(); err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			problems = append(problems, fmt.Sprintf("YARA %s: %s", filepath.Base(r), firstLines(strings.TrimSpace(string(out)), 2)))
			continue
		}
		good = append(good, r)
	}
	if len(good) == 0 {
		return nil, problems, nil
	}
	args := []string{"-r", "-w", "-m", "-e", fmt.Sprintf("--skip-larger=%d", MaxFile<<20)}
	// a namespace for each file, so the same rule name in two files does
	// not fail them both; yara takes "r0:C:\…" as namespace and path (a
	// colon followed by a slash or backslash is no namespace's)
	for i, r := range good {
		args = append(args, "r"+strconv.Itoa(i)+":"+r)
	}
	args = append(args, target)
	c := exec.CommandContext(ctx, bin, args...)
	platform.HideWindow(c)
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		var ee *exec.ExitError
		if !errors.As(err, &ee) || out.Len() == 0 {
			return nil, problems, errors.New(firstLines(strings.TrimSpace(errb.String()+" "+err.Error()), 4))
		}
	}
	var found []Finding
	sc := bufio.NewScanner(&out)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		// rule [meta] path: the path is the target or below it
		i := strings.Index(l, " "+target)
		if i <= 0 {
			continue
		}
		head, path := l[:i], l[i+1:]
		name, meta, _ := strings.Cut(head, " ")
		f := Finding{Engine: "YARA", Name: name, Path: path}
		if ns, rule, ok := strings.Cut(name, ":"); ok && strings.HasPrefix(ns, "r") {
			if n, err := strconv.Atoi(ns[1:]); err == nil && n < len(good) {
				f.Name, f.Note = rule, filepath.Base(good[n])
			}
		}
		if m := descRe.FindStringSubmatch(meta); m != nil {
			d := strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(m[1])
			if f.Note != "" {
				d += " (" + f.Note + ")"
			}
			f.Note = d
		}
		found = append(found, f)
	}
	for _, l := range strings.Split(strings.TrimSpace(errb.String()), "\n") {
		if l != "" && len(problems) < 50 {
			problems = append(problems, "YARA: "+l)
		}
	}
	return found, problems, nil
}
