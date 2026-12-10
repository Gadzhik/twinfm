// Package gitstat reads the state of a git working tree through the git
// command: the branch, and which files are changed, new or ignored.
package gitstat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	if !Available() {
		return nil, ErrNoGit
	}
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=off", "--no-optional-locks"}, args...)...)
	cmd.Dir = dir
	hideWindow(cmd)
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
func Root(ctx context.Context, dir string) string {
	out, err := run(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	return filepath.FromSlash(strings.TrimSpace(string(out)))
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
