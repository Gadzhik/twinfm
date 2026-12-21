package secrets

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"

	"twinfm/internal/vfs"
)

// MaxFile is the largest file read: bigger ones are data, not configs.
const MaxFile = 4 << 20

// skipDirs hold other people's code or what is built from it: their test
// keys would bury the user's own.
var skipDirs = map[string]bool{".git": true, "node_modules": true, ".venv": true, "venv": true, "__pycache__": true, ".tox": true,
	".mypy_cache": true, ".gradle": true, ".idea": true, "vendor": true, "target": true, "dist": true, ".cache": true}

// skipFiles are lists of checksums and packages: long random strings
// that are no secrets.
var skipFiles = map[string]bool{"go.sum": true, "package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "Cargo.lock": true,
	"poetry.lock": true, "composer.lock": true, "Gemfile.lock": true, "Pipfile.lock": true}

// Progress counts what was read.
type Progress struct{ Files, Bytes atomic.Int64 }

// ScanDir reads the text files under root (on any file system the
// panels show) and calls found for each secret.
func ScanDir(ctx context.Context, f vfs.FS, root string, pr *Progress, found func(Finding)) error {
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		es, err := f.List(dir)
		if err != nil {
			return nil
		}
		for _, e := range es {
			if e.Name == "." || e.Name == ".." || e.IsLink {
				continue
			}
			p := f.Join(dir, e.Name)
			r := e.Name
			if rel != "" {
				r = rel + "/" + e.Name
			}
			if e.IsDir {
				if skipDirs[e.Name] {
					continue
				}
				if err := walk(p, r); err != nil {
					return err
				}
				continue
			}
			byName := ByName(e.Name)
			named := func() {
				if byName != "" {
					found(Finding{Path: r, Rule: byName, Sure: true, Test: testPath(r)})
				}
			}
			if skipFiles[e.Name] || e.Size == 0 || e.Size > MaxFile {
				named()
				continue
			}
			rd, err := f.Open(p)
			if err != nil {
				named()
				continue
			}
			data, _ := io.ReadAll(io.LimitReader(rd, MaxFile))
			rd.Close()
			if pr != nil {
				pr.Files.Add(1)
				pr.Bytes.Add(int64(len(data)))
			}
			if Binary(data) {
				named() // a .p12 or .kdbx: what its name says
				continue
			}
			sure := false
			for _, x := range ScanText(r, data) {
				sure = sure || x.Sure
				found(x)
			}
			if !sure {
				named() // said once: by its content when that shows the key
			}
		}
		return nil
	}
	return walk(root, "")
}

// ScanHistory reads every commit's added lines in the git repository at
// root (all branches) and calls found for each secret, with the commit
// that added it: a key deleted later is still in the history, for
// everyone who has a copy.
func ScanHistory(ctx context.Context, root string, found func(Finding)) error {
	cmd := exec.CommandContext(ctx, "git", "-c", "core.quotepath=off", "--no-optional-locks", "log", "--reverse", "-p", "--all", "--no-color", "--no-ext-diff", "--no-textconv", "-U0", "--format=commit %H %as")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	hideWindow(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var commit, date, file string
	line := 0
	type place struct {
		path, rule string
		sum        [8]byte
	}
	seen := map[place]bool{} // a secret once in a file, at the commit that added it first
	type added struct {
		n int
		s string
	}
	var hunk []added // the added lines of a hunk, read together for a key's body
	flush := func() {
		if file == "" || file == "/dev/null" || skipFiles[baseName(file)] {
			hunk = hunk[:0]
			return
		}
		for i, a := range hunk {
			var next strings.Builder
			for _, b := range hunk[i+1 : min(len(hunk), i+6)] {
				next.WriteString(b.s + "\n")
			}
			for _, x := range scanLine(file, a.n, a.s, next.String(), testPath(file)) {
				x.Commit, x.Date = commit, date
				// oldest commits first (--reverse): the one that added it wins
				key := place{x.Path, x.Rule, x.sum}
				if seen[key] {
					continue
				}
				seen[key] = true
				found(x)
			}
		}
		hunk = hunk[:0]
	}
	for sc.Scan() {
		l := sc.Text()
		if !strings.HasPrefix(l, "+") || strings.HasPrefix(l, "+++ ") {
			flush()
		}
		switch {
		case strings.HasPrefix(l, "commit "):
			f := strings.Fields(l)
			if len(f) >= 3 {
				commit, date = f[1], f[2]
			}
		case strings.HasPrefix(l, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
		case strings.HasPrefix(l, "@@ "):
			// "@@ -a,b +c,d @@": c is the first added line
			if i := strings.Index(l, " +"); i >= 0 {
				n := 0
				for _, r := range l[i+2:] {
					if r < '0' || r > '9' {
						break
					}
					n = n*10 + int(r-'0')
				}
				line = n
			}
		case strings.HasPrefix(l, "+"):
			hunk = append(hunk, added{line, l[1:]})
			line++
		}
	}
	flush()
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func baseName(p string) string { return p[strings.LastIndex(p, "/")+1:] }
