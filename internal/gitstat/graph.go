package gitstat

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GraphEntry is a commit of the branch tree, with how to draw its row.
type GraphEntry struct {
	LogEntry
	Parents []string
	Refs    []string // branches and tags at it: "HEAD -> main", "origin/main", "tag: v1"
	Col     int      // the commit's column
	Lines   []Line   // what crosses the row
	Width   int      // columns the row uses
}

// Line goes, in the upper half of a row, from column From at its top to
// column To at its middle; in the lower half, from From at the middle to
// To at its bottom.
type Line struct {
	From, To int
	Upper    bool
}

// Graph returns up to n commits of all branches, newest first (a parent
// after all its children), laid out as a tree.
func Graph(ctx context.Context, root string, n int) ([]GraphEntry, error) {
	out, err := run(ctx, root, "log", "--all", "--topo-order", fmt.Sprintf("-n%d", n),
		"--format=%H%x1f%P%x1f%h%x1f%an%x1f%at%x1f%D%x1f%s%x1e")
	if err != nil {
		if strings.Contains(err.Error(), "does not have any commits") {
			return nil, nil
		}
		return nil, err
	}
	var es []GraphEntry
	for _, rec := range strings.Split(string(out), "\x1e") {
		f := strings.Split(strings.TrimLeft(rec, "\n"), "\x1f")
		if len(f) != 7 {
			continue
		}
		ts, _ := strconv.ParseInt(f[4], 10, 64)
		e := GraphEntry{LogEntry: LogEntry{Hash: f[0], Short: f[2], Author: f[3], Date: time.Unix(ts, 0), Subject: strings.TrimRight(f[6], "\n")}}
		e.Parents = strings.Fields(f[1])
		for _, r := range strings.Split(f[5], ", ") {
			if r = strings.TrimSpace(r); r != "" {
				e.Refs = append(e.Refs, r)
			}
		}
		es = append(es, e)
	}
	Layout(es)
	return es, nil
}

// Layout gives each commit its column and the lines of its row. A column
// (lane) waits for the commit it leads to; a commit takes the lane that
// waits for it (the leftmost, others join it), its first parent goes on in
// that lane (a lane further right that waits for it too comes over), other
// parents (a merge) in lanes of their own.
func Layout(es []GraphEntry) {
	var lanes []string
	free := func() int {
		if j := slices.Index(lanes, ""); j >= 0 {
			return j
		}
		lanes = append(lanes, "")
		return len(lanes) - 1
	}
	for i := range es {
		e := &es[i]
		e.Lines = nil
		col := slices.Index(lanes, e.Hash)
		if col < 0 {
			col = free() // a branch's newest commit: nothing above leads to it
		}
		e.Col = col
		before := slices.Clone(lanes)
		for j, h := range before {
			switch {
			case h == "":
			case h == e.Hash:
				e.Lines = append(e.Lines, Line{j, col, true})
				lanes[j] = ""
			default:
				e.Lines = append(e.Lines, Line{j, j, true})
			}
		}
		for k, p := range e.Parents {
			if j := slices.Index(lanes, p); j >= 0 {
				if k == 0 && j > col {
					// the first parent waits further right: that lane
					// comes over to this one, as git log --graph draws it
					lanes[col], lanes[j] = p, ""
					e.Lines = append(e.Lines, Line{col, col, false}, Line{j, col, false})
					continue
				}
				e.Lines = append(e.Lines, Line{col, j, false})
				continue
			}
			t := col
			if lanes[col] != "" {
				t = free()
			}
			lanes[t] = p
			e.Lines = append(e.Lines, Line{col, t, false})
		}
		for j, h := range lanes {
			if h != "" && j < len(before) && before[j] == h {
				e.Lines = append(e.Lines, Line{j, j, false})
			}
		}
		for len(lanes) > 0 && lanes[len(lanes)-1] == "" {
			lanes = lanes[:len(lanes)-1]
		}
		e.Width = col + 1
		for _, l := range e.Lines {
			e.Width = max(e.Width, l.From+1, l.To+1)
		}
	}
}
