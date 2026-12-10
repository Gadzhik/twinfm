package gitstat

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"time"
)

// BlameLine is one line of a file with the commit that last changed it.
type BlameLine struct {
	Num     int // from 1
	Text    string
	Hash    string
	Author  string
	Date    time.Time
	Summary string
	OrigNum int    // the line's number in that commit
	OrigRel string // the file's path in that commit (renames)
}

// Uncommitted tells whether the line is not committed yet.
func (b BlameLine) Uncommitted() bool { return strings.Trim(b.Hash, "0") == "" }

// Short is the abbreviated hash.
func (b BlameLine) Short() string {
	if len(b.Hash) > 8 {
		return b.Hash[:8]
	}
	return b.Hash
}

// Blame returns every line of the file at path (as in the working tree)
// with the commit that last changed it.
func Blame(ctx context.Context, root, path string) ([]BlameLine, error) {
	r, err := rel(root, path)
	if err != nil {
		return nil, err
	}
	out, err := run(ctx, root, "blame", "--porcelain", "--", r)
	if err != nil {
		return nil, err
	}
	return parseBlame(out), nil
}

type blameCommit struct {
	author, summary, file string
	date                  time.Time
}

// parseBlame reads `git blame --porcelain`: a header per line ("hash orig
// final [count]"), the commit's details the first time it appears, then
// the line after a tab.
func parseBlame(out []byte) []BlameLine {
	commits := map[string]*blameCommit{}
	var lines []BlameLine
	var cur BlameLine
	var c *blameCommit
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "\t") {
			cur.Text = l[1:]
			cur.Author, cur.Summary, cur.Date, cur.OrigRel = c.author, c.summary, c.date, c.file
			if cur.Uncommitted() {
				cur.Author, cur.Summary = "", "" // git's "Not Committed Yet", "Version of … from …"
			}
			lines = append(lines, cur)
			continue
		}
		f := strings.Fields(l)
		if len(f) >= 3 && len(f[0]) == 40 && isHex(f[0]) {
			cur = BlameLine{Hash: f[0]}
			cur.OrigNum, _ = strconv.Atoi(f[1])
			cur.Num, _ = strconv.Atoi(f[2])
			if commits[f[0]] == nil {
				commits[f[0]] = &blameCommit{}
			}
			c = commits[f[0]]
			continue
		}
		if c == nil {
			continue
		}
		key, val, _ := strings.Cut(l, " ")
		switch key {
		case "author":
			c.author = val
		case "author-time":
			ts, _ := strconv.ParseInt(val, 10, 64)
			c.date = time.Unix(ts, 0)
		case "summary":
			c.summary = val
		case "filename":
			c.file = val
		}
	}
	return lines
}

func isHex(s string) bool {
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// FilePatch is what commit hash changed in the file at slash path relp.
func FilePatch(ctx context.Context, root, hash, relp string) (string, error) {
	out, err := run(ctx, root, "show", "--format=commit %H%nAuthor: %an%nDate:   %ad%n%n%B", "--patch", hash, "--", relp)
	return string(out), err
}

// WriteIndex stages data as the content of the file at path, leaving the
// working tree alone: what staging some of a file's changes comes down to.
// With remove the file is taken out of the index instead (it was new and
// nothing of it is staged any more).
func WriteIndex(ctx context.Context, root, path string, data []byte, remove bool) error {
	r, err := rel(root, path)
	if err != nil {
		return err
	}
	if remove {
		_, err := run(ctx, root, "rm", "--cached", "-q", "--", r)
		return err
	}
	mode := "100644"
	if out, err := run(ctx, root, "ls-files", "-s", "--", r); err == nil && len(out) > 6 {
		mode = string(out[:6])
	} else if fi, err := os.Stat(path); err == nil && fi.Mode()&0o111 != 0 {
		mode = "100755"
	}
	out, err := runIn(ctx, root, bytes.NewReader(data), "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	_, err = run(ctx, root, "update-index", "--add", "--cacheinfo", mode+","+strings.TrimSpace(string(out))+","+r)
	return err
}
