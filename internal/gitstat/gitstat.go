// Package gitstat reads the state of a git working tree through the git
// command: the branch, and which files are changed, new or ignored.
package gitstat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// State of a file (or, for a folder, the most important state inside it).
type State int

const (
	Clean State = iota
	Ignored
	Untracked
	Modified // changed in the work tree, not staged
	Staged   // changed and staged (nothing more on top)
	Conflict // unmerged
)

// Status is the result of one `git status`.
type Status struct {
	Root          string // work tree root, with OS separators
	Branch        string // "" when detached
	Head          string // short commit id
	Ahead, Behind int
	Files         map[string]State // relative slash paths; folders end with "/" when ignored whole
	Changed       int              // files with changes (staged or not, untracked included)
}

var ErrNoGit = errors.New("git is not installed")

// Available reports whether the git command can be run.
func Available() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

func run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return runIn(ctx, dir, nil, args...)
}

// runIn is run with stdin fed from in.
func runIn(ctx context.Context, dir string, in io.Reader, args ...string) ([]byte, error) {
	if !Available() {
		return nil, ErrNoGit
	}
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=off", "--no-optional-locks"}, args...)...)
	cmd.Dir = dir
	// never wait for a password on a terminal nobody sees
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	hideWindow(cmd)
	cmd.Stdin = in
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("git %s: %s", args[0], msg)
	}
	return out, nil
}

// Root returns the work tree root holding dir, or "" outside a repository.
// git runs only where a .git is found, in the folder holding it: a panel
// asks on each reading, and a process working in a folder keeps Windows
// from deleting that folder while it runs.
func Root(ctx context.Context, dir string) string {
	at := dir
	if os.Getenv("GIT_DIR") == "" && os.Getenv("GIT_WORK_TREE") == "" {
		if at = dotGitAbove(dir); at == "" {
			return ""
		}
	}
	out, err := run(ctx, at, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	return filepath.FromSlash(strings.TrimSpace(string(out)))
}

// dotGitAbove is the nearest folder from dir up that holds a .git (a
// folder, or the file of a worktree or submodule), or "".
func dotGitAbove(dir string) string {
	d, err := filepath.Abs(dir)
	if err != nil {
		return dir // let git decide
	}
	for {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			return ""
		}
		d = up
	}
}

// Read runs `git status` for the work tree holding dir.
func Read(ctx context.Context, dir string) (*Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	root := Root(ctx, dir)
	if root == "" {
		return nil, nil
	}
	out, err := run(ctx, root, "status", "--porcelain=v2", "--branch", "-z", "--ignored=matching", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	return parse(root, out), nil
}

func parse(root string, out []byte) *Status {
	st := &Status{Root: root, Files: map[string]State{}}
	recs := strings.Split(string(out), "\x00")
	for i := 0; i < len(recs); i++ {
		r := recs[i]
		if r == "" {
			continue
		}
		switch r[0] {
		case '#':
			f := strings.Fields(r)
			if len(f) < 3 {
				continue
			}
			switch f[1] {
			case "branch.oid":
				if len(f[2]) >= 7 {
					st.Head = f[2][:7]
				}
			case "branch.head":
				if f[2] != "(detached)" {
					st.Branch = f[2]
				}
			case "branch.ab":
				if len(f) >= 4 {
					st.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[2], "+"))
					st.Behind, _ = strconv.Atoi(strings.TrimPrefix(f[3], "-"))
				}
			}
		case '1', '2':
			// 1 XY sub mH mI mW hH hI path / 2 XY sub mH mI mW hH hI Xscore path \0 orig
			n := 9
			if r[0] == '2' {
				n = 10
			}
			f := strings.SplitN(r, " ", n)
			if len(f) < n {
				continue
			}
			xy := f[1]
			s := Modified
			if xy[1] == '.' {
				s = Staged
			}
			st.Files[f[n-1]] = s
			st.Changed++
			if r[0] == '2' {
				i++ // the original path of a rename
			}
		case 'u':
			f := strings.SplitN(r, " ", 11)
			if len(f) == 11 {
				st.Files[f[10]] = Conflict
				st.Changed++
			}
		case '?':
			st.Files[r[2:]] = Untracked
			st.Changed++
		case '!':
			st.Files[r[2:]] = Ignored
		}
	}
	return st
}

// For returns the state of each entry of the folder dir (an absolute OS
// path inside the work tree). A folder gets the strongest state of what it
// holds; a folder ignored as a whole is Ignored. When dir itself is inside
// an ignored folder, the map holds only "*": use Lookup.
func (s *Status) For(dir string) map[string]State {
	rel, err := filepath.Rel(s.Root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	prefix := ""
	if rel != "." {
		prefix = filepath.ToSlash(rel) + "/"
	}
	out := map[string]State{}
	for p, st := range s.Files {
		// an ignored folder at or above dir covers everything in it
		if st == Ignored && strings.HasSuffix(p, "/") && strings.HasPrefix(prefix, p) {
			return map[string]State{"*": Ignored}
		}
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		rest := p[len(prefix):]
		name, deeper, _ := strings.Cut(rest, "/")
		if name == "" {
			continue
		}
		if deeper != "" && st == Ignored {
			continue // something ignored inside a folder does not mark the folder
		}
		if old, ok := out[name]; !ok || st > old {
			out[name] = st
		}
	}
	return out
}

// Lookup returns the state of name in a map from For.
func Lookup(m map[string]State, name string) State {
	if s, ok := m[name]; ok {
		return s
	}
	return m["*"]
}

// rel returns path relative to root with slashes.
func rel(root, path string) (string, error) {
	r, err := filepath.Rel(root, path)
	if err != nil || strings.HasPrefix(r, "..") {
		return "", fmt.Errorf("%s is outside the repository", path)
	}
	return filepath.ToSlash(r), nil
}

// Stage adds the files (absolute paths) to the index.
func Stage(ctx context.Context, root string, paths ...string) error {
	return pathsCmd(ctx, root, []string{"add", "--"}, paths)
}

// StageAll stages every change, new and deleted files included.
func StageAll(ctx context.Context, root string) error {
	_, err := run(ctx, root, "add", "-A")
	return err
}

// Unstage takes the files out of the index (keeps the work tree).
func Unstage(ctx context.Context, root string, paths ...string) error {
	// restore --staged fails before the first commit; rm --cached works there
	if _, err := run(ctx, root, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		return pathsCmd(ctx, root, []string{"rm", "--cached", "-r", "-q", "--"}, paths)
	}
	return pathsCmd(ctx, root, []string{"restore", "--staged", "--"}, paths)
}

// Discard throws away the work tree changes of tracked files.
func Discard(ctx context.Context, root string, paths ...string) error {
	return pathsCmd(ctx, root, []string{"restore", "--worktree", "--"}, paths)
}

func pathsCmd(ctx context.Context, root string, args, paths []string) error {
	for _, p := range paths {
		r, err := rel(root, p)
		if err != nil {
			return err
		}
		args = append(args, r)
	}
	_, err := run(ctx, root, args...)
	return err
}

// Commit commits the index with the message; it returns git's summary line.
func Commit(ctx context.Context, root, msg string) (string, error) {
	if _, err := run(ctx, root, "commit", "-q", "-m", msg); err != nil {
		return "", err
	}
	sum, _ := run(ctx, root, "log", "-1", "--format=%h %s")
	return strings.TrimSpace(string(sum)), nil
}

// CommitDiff is the patch the next commit would record: the staged
// changes, or with all every change, as `git add -A` would stage it (new
// files are listed by name and shown in full as long as they are text).
func CommitDiff(ctx context.Context, root string, all bool) (string, error) {
	if !all {
		out, err := run(ctx, root, "diff", "--cached", "--no-color", "--no-ext-diff")
		return string(out), err
	}
	var sb strings.Builder
	base := "HEAD"
	if _, err := run(ctx, root, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		base = "" // no commit yet: everything is new
	}
	if base != "" {
		out, err := run(ctx, root, "diff", base, "--no-color", "--no-ext-diff")
		if err != nil {
			return "", err
		}
		sb.Write(out)
	}
	args := []string{"ls-files", "--others", "--exclude-standard", "-z"}
	if base == "" {
		args = []string{"ls-files", "--cached", "--others", "--exclude-standard", "-z"}
	}
	out, err := run(ctx, root, args...)
	if err != nil {
		return "", err
	}
	for _, f := range strings.Split(string(out), "\x00") {
		if f == "" {
			continue
		}
		// --no-index exits with 1 when the files differ, which they do
		d, _ := run(ctx, root, "diff", "--no-index", "--no-color", "--", os.DevNull, f)
		if len(d) == 0 {
			fmt.Fprintf(&sb, "new file: %s\n", f)
		}
		sb.Write(d)
	}
	return sb.String(), nil
}

// RecentSubjects returns the subject lines of the last n commits.
func RecentSubjects(ctx context.Context, root string, n int) []string {
	out, err := run(ctx, root, "log", "-n", strconv.Itoa(n), "--format=%s")
	if err != nil {
		return nil
	}
	var subj []string
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			subj = append(subj, l)
		}
	}
	return subj
}

// HasIdentity tells whether git knows who the author of a commit in root
// is (user.name and user.email, from any config or the environment).
func HasIdentity(ctx context.Context, root string) bool {
	_, err := run(ctx, root, "var", "GIT_AUTHOR_IDENT")
	return err == nil
}

// SetIdentity stores the author's name and e-mail in the repository's
// config or, with global, in the user's.
func SetIdentity(ctx context.Context, root, name, email string, global bool) error {
	scope := "--local"
	if global {
		scope = "--global"
	}
	if _, err := run(ctx, root, "config", scope, "user.name", name); err != nil {
		return err
	}
	_, err := run(ctx, root, "config", scope, "user.email", email)
	return err
}

// StagedFiles lists the staged paths (slash, relative).
func StagedFiles(ctx context.Context, root string) ([]string, error) {
	out, err := run(ctx, root, "diff", "--cached", "--name-only", "-z")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// Show returns a file as stored at rev ("HEAD", or ":" for the index).
// A file missing at rev gives empty contents.
func Show(ctx context.Context, root, rev, path string) ([]byte, bool, error) {
	r, err := rel(root, path)
	if err != nil {
		return nil, false, err
	}
	spec := rev + ":" + r
	if rev == ":" {
		spec = ":" + r
	}
	if _, err := run(ctx, root, "cat-file", "-e", spec); err != nil {
		return nil, false, nil
	}
	out, err := run(ctx, root, "show", spec)
	return out, true, err
}

// LogEntry is one commit of the history.
type LogEntry struct {
	Hash, Short, Author, Subject string
	Date                         time.Time
}

// Log returns up to n commits touching path (a file or folder; the whole
// repository when path is root), newest first; renames of a file are
// followed.
func Log(ctx context.Context, root, path string, n int) ([]LogEntry, error) {
	args := []string{"log", fmt.Sprintf("-n%d", n), "--format=%H%x1f%h%x1f%an%x1f%at%x1f%s%x1e"}
	r, err := rel(root, path)
	if err != nil {
		return nil, err
	}
	if r != "." {
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			args = append(args, "--follow")
		}
		args = append(args, "--", r)
	}
	out, err := run(ctx, root, args...)
	if err != nil {
		if strings.Contains(err.Error(), "does not have any commits") {
			return nil, nil
		}
		return nil, err
	}
	var cs []LogEntry
	for _, rec := range strings.Split(string(out), "\x1e") {
		f := strings.Split(strings.TrimSpace(rec), "\x1f")
		if len(f) != 5 {
			continue
		}
		ts, _ := strconv.ParseInt(f[3], 10, 64)
		cs = append(cs, LogEntry{Hash: f[0], Short: f[1], Author: f[2], Date: time.Unix(ts, 0), Subject: f[4]})
	}
	return cs, nil
}

// PathAt returns where the file now at path was in commit hash (it may have
// been renamed since), as a slash path relative to root; "" when the commit
// does not hold it.
func PathAt(ctx context.Context, root, hash, path string) string {
	r, err := rel(root, path)
	if err != nil {
		return ""
	}
	out, err := run(ctx, root, "log", "--follow", "--name-only", "--format=%H", "--", r)
	if err != nil {
		return ""
	}
	// lines: hash, empty, name, empty, hash…
	lines := strings.Split(string(out), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) == hash {
			for _, m := range lines[i+1:] {
				if m = strings.TrimSpace(m); m != "" {
					return m
				}
			}
		}
	}
	return ""
}

// ShowRel returns the file at slash path relp in commit rev; ok is false
// when it is not there.
func ShowRel(ctx context.Context, root, rev, relp string) ([]byte, bool) {
	spec := rev + ":" + relp
	if _, err := run(ctx, root, "cat-file", "-e", spec); err != nil {
		return nil, false
	}
	out, err := run(ctx, root, "show", spec)
	return out, err == nil
}

// CommitText describes a commit: message and changed files.
func CommitText(ctx context.Context, root, hash string) (string, error) {
	out, err := run(ctx, root, "show", "--stat", "--format=commit %H%nAuthor: %an <%ae>%nDate:   %ad%n%n%B", hash)
	return string(out), err
}

// Branches lists the local branches and returns the current one.
func Branches(ctx context.Context, root string) ([]string, string, error) {
	out, err := run(ctx, root, "branch", "--format=%(HEAD)%(refname:short)")
	if err != nil {
		return nil, "", err
	}
	var bs []string
	cur := ""
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l == "" {
			continue
		}
		name := strings.TrimSpace(l[1:])
		if l[0] == '*' {
			cur = name
		}
		if !strings.HasPrefix(name, "(") { // "(HEAD detached at …)"
			bs = append(bs, name)
		}
	}
	return bs, cur, nil
}

// Switch checks out branch; git refuses when local changes would be lost.
func Switch(ctx context.Context, root, branch string) error {
	_, err := run(ctx, root, "switch", "--", branch)
	if err != nil && strings.Contains(err.Error(), "is not a git command") {
		_, err = run(ctx, root, "checkout", branch, "--")
	}
	return err
}

// NewBranch creates branch at HEAD and switches to it.
func NewBranch(ctx context.Context, root, branch string) error {
	_, err := run(ctx, root, "switch", "-c", branch)
	return err
}

// Pull fetches and fast-forwards the current branch (never merges).
func Pull(ctx context.Context, root string) (string, error) {
	out, err := runAll(ctx, root, "pull", "--ff-only")
	return lastLine(out), err
}

// Push pushes the current branch to its upstream, setting it on the first
// push of a new branch.
func Push(ctx context.Context, root string) (string, error) {
	out, err := runAll(ctx, root, "push")
	if err != nil && strings.Contains(err.Error(), "has no upstream branch") {
		_, cur, _ := Branches(ctx, root)
		out, err = runAll(ctx, root, "push", "--set-upstream", "origin", cur)
	}
	return lastLine(out), err
}

// runAll is run, returning stderr too (git reports progress there).
func runAll(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out, err := run(ctx, dir, args...)
	return string(out), err
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}
