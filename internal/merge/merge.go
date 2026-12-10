// Package merge reads and resolves git's conflict markers in a file.
package merge

import "strings"

// Conflict is one conflicted region: our side, the merge base (when git
// wrote it: merge.conflictStyle diff3 or zdiff3) and their side.
type Conflict struct {
	Ours, Base, Theirs                []string
	OursLabel, BaseLabel, TheirsLabel string
	HasBase                           bool
	Resolved                          bool
	Result                            []string // the lines that replace the region once resolved
	Start                             int      // line index of "<<<<<<<" in the file
}

// Part is a run of plain lines or one conflict.
type Part struct {
	Lines    []string
	Conflict *Conflict
}

// File is a parsed file.
type File struct {
	Parts []Part
	nl    string
	final bool
}

// Parse splits text into plain parts and conflicts. A marker block that
// is not closed is left as plain text.
func Parse(text string) *File {
	f := &File{nl: "\n", final: strings.HasSuffix(text, "\n")}
	if strings.Contains(text, "\r\n") {
		f.nl = "\r\n"
	}
	body := strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var lines []string
	if body != "" || text != "" {
		lines = strings.Split(body, "\n")
	}
	var plain []string
	flush := func() {
		if len(plain) > 0 {
			f.Parts = append(f.Parts, Part{Lines: plain})
			plain = nil
		}
	}
	for i := 0; i < len(lines); i++ {
		if !isMarker(lines[i], '<') {
			plain = append(plain, lines[i])
			continue
		}
		c, end := parseConflict(lines, i)
		if c == nil {
			plain = append(plain, lines[i])
			continue
		}
		flush()
		f.Parts = append(f.Parts, Part{Conflict: c})
		i = end
	}
	flush()
	return f
}

func isMarker(l string, ch byte) bool {
	if len(l) < 7 || strings.Count(l[:7], string(ch)) != 7 {
		return false
	}
	return len(l) == 7 || l[7] == ' '
}

func label(l string) string { return strings.TrimSpace(l[7:]) }

// parseConflict reads a block starting at lines[i]; end is its ">>>>>>>".
func parseConflict(lines []string, i int) (*Conflict, int) {
	c := &Conflict{OursLabel: label(lines[i]), Start: i}
	cur := &c.Ours
	for j := i + 1; j < len(lines); j++ {
		l := lines[j]
		switch {
		case isMarker(l, '<'):
			return nil, 0 // nested: not ours to read
		case isMarker(l, '|') && cur == &c.Ours:
			c.HasBase, c.BaseLabel = true, label(l)
			cur = &c.Base
		case isMarker(l, '=') && cur != &c.Theirs:
			cur = &c.Theirs
		case isMarker(l, '>') && cur == &c.Theirs:
			c.TheirsLabel = label(l)
			return c, j
		default:
			*cur = append(*cur, l)
		}
	}
	return nil, 0
}

// Conflicts returns the conflicts in order.
func (f *File) Conflicts() []*Conflict {
	var cs []*Conflict
	for _, p := range f.Parts {
		if p.Conflict != nil {
			cs = append(cs, p.Conflict)
		}
	}
	return cs
}

// Unresolved counts the conflicts still open.
func (f *File) Unresolved() int {
	n := 0
	for _, c := range f.Conflicts() {
		if !c.Resolved {
			n++
		}
	}
	return n
}

// Choice resolves a conflict with a side or both.
type Choice int

const (
	Ours Choice = iota
	Theirs
	Both // ours, then theirs
	BothTheirsFirst
	BaseOnly
)

// Choose resolves c.
func (c *Conflict) Choose(ch Choice) {
	var r []string
	switch ch {
	case Ours:
		r = c.Ours
	case Theirs:
		r = c.Theirs
	case Both:
		r = append(append([]string{}, c.Ours...), c.Theirs...)
	case BothTheirsFirst:
		r = append(append([]string{}, c.Theirs...), c.Ours...)
	case BaseOnly:
		r = c.Base
	}
	c.Set(r)
}

// Set resolves c with the given lines.
func (c *Conflict) Set(lines []string) {
	c.Result = append([]string{}, lines...)
	c.Resolved = true
}

// Reopen puts the markers back.
func (c *Conflict) Reopen() { c.Resolved, c.Result = false, nil }

// Markers is the conflict as git wrote it.
func (c *Conflict) Markers() []string {
	out := []string{strings.TrimSpace("<<<<<<< " + c.OursLabel)}
	out = append(out, c.Ours...)
	if c.HasBase {
		out = append(out, strings.TrimSpace("||||||| "+c.BaseLabel))
		out = append(out, c.Base...)
	}
	out = append(out, "=======")
	out = append(out, c.Theirs...)
	return append(out, strings.TrimSpace(">>>>>>> "+c.TheirsLabel))
}

// Lines is the file with resolved conflicts replaced and open ones kept
// with their markers.
func (f *File) Lines() []string {
	var out []string
	for _, p := range f.Parts {
		switch {
		case p.Conflict == nil:
			out = append(out, p.Lines...)
		case p.Conflict.Resolved:
			out = append(out, p.Conflict.Result...)
		default:
			out = append(out, p.Conflict.Markers()...)
		}
	}
	return out
}

// Text is the file to write, with its original line ends.
func (f *File) Text() string {
	ls := f.Lines()
	t := strings.Join(ls, f.nl)
	if f.final && len(ls) > 0 {
		t += f.nl
	}
	return t
}

// Context returns up to n plain lines before and after the conflict c.
func (f *File) Context(c *Conflict, n int) (before, after []string) {
	for i, p := range f.Parts {
		if p.Conflict != c {
			continue
		}
		if i > 0 && f.Parts[i-1].Conflict == nil {
			l := f.Parts[i-1].Lines
			before = l[max(0, len(l)-n):]
		}
		if i+1 < len(f.Parts) && f.Parts[i+1].Conflict == nil {
			l := f.Parts[i+1].Lines
			after = l[:min(n, len(l))]
		}
	}
	return
}
