// Package diff compares texts line by line (Myers' O(ND) algorithm) and
// marks the changed parts inside changed lines.
package diff

import "strings"

// Kind of an edit.
type Kind int

const (
	Equal  Kind = iota
	Delete      // only in A
	Insert      // only in B
)

// Op is a run of lines: A[A0:A1] and B[B0:B1] (one side empty unless Equal).
type Op struct {
	Kind           Kind
	A0, A1, B0, B1 int
}

// maxD bounds the work: texts that differ in more lines (after the common
// start and end are cut off) are treated as "everything replaced" instead
// of searching for an exact script. The search keeps about maxD² numbers.
const maxD = 3000

// Lines returns the edit script turning a into b.
func Lines(a, b []string) []Op {
	// common prefix and suffix are cheap and make the search small
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var ops []Op
	if pre > 0 {
		ops = append(ops, Op{Equal, 0, pre, 0, pre})
	}
	mid := myers(a[pre:len(a)-suf], b[pre:len(b)-suf])
	for _, o := range mid {
		o.A0, o.A1, o.B0, o.B1 = o.A0+pre, o.A1+pre, o.B0+pre, o.B1+pre
		ops = append(ops, o)
	}
	if suf > 0 {
		ops = append(ops, Op{Equal, len(a) - suf, len(a), len(b) - suf, len(b)})
	}
	return merge(ops)
}

// myers finds a shortest edit script, recording the frontier of every step
// to walk it back.
func myers(a, b []string) []Op {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	if n == 0 {
		return []Op{{Insert, 0, 0, 0, m}}
	}
	if m == 0 {
		return []Op{{Delete, 0, n, 0, 0}}
	}
	max := n + m
	if max > maxD {
		max = maxD
	}
	off := max + 1
	v := make([]int, 2*max+3)
	// trace[d] keeps the frontier before step d, diagonals -d-1..d+1
	var trace [][]int32
	found := false
	for d := 0; d <= max && !found; d++ {
		snap := make([]int32, 2*d+3)
		for k := -d - 1; k <= d+1; k++ {
			snap[k+d+1] = int32(v[off+k])
		}
		trace = append(trace, snap)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1] // down: insert
			} else {
				x = v[off+k-1] + 1 // right: delete
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				found = true
				break
			}
		}
	}
	if !found {
		return []Op{{Delete, 0, n, 0, 0}, {Insert, n, n, 0, m}}
	}
	// walk back from (n, m): trace[d] is the frontier before step d
	var rev []Op
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		vv := trace[d]
		at := func(k int) int { return int(vv[k+d+1]) }
		k := x - y
		var pk int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			pk = k + 1 // came down: an insert
		} else {
			pk = k - 1 // came right: a delete
		}
		px := at(pk)
		py := px - pk
		for x > px && y > py { // the snake after the move
			rev = append(rev, Op{Equal, x - 1, x, y - 1, y})
			x--
			y--
		}
		if pk == k+1 {
			rev = append(rev, Op{Insert, x, x, y - 1, y})
		} else {
			rev = append(rev, Op{Delete, x - 1, x, y, y})
		}
		x, y = px, py
	}
	for x > 0 && y > 0 { // the first snake, from (0, 0)
		rev = append(rev, Op{Equal, x - 1, x, y - 1, y})
		x--
		y--
	}
	ops := make([]Op, 0, len(rev))
	for i := len(rev) - 1; i >= 0; i-- {
		ops = append(ops, rev[i])
	}
	return merge(ops)
}

// merge joins neighbouring ops of the same kind.
func merge(ops []Op) []Op {
	var out []Op
	for _, o := range ops {
		if o.A0 == o.A1 && o.B0 == o.B1 {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Kind == o.Kind && out[n-1].A1 == o.A0 && out[n-1].B1 == o.B0 {
			out[n-1].A1, out[n-1].B1 = o.A1, o.B1
			continue
		}
		out = append(out, o)
	}
	return out
}

// SplitLines splits text into lines without their line ends ("\n" or
// "\r\n"); a final line end does not start an empty line.
func SplitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

// Span is a changed part of a line, in runes [From, To).
type Span struct{ From, To int }

// Inline marks what changed between two versions of a line, word by word
// (letters/digits form words, other characters stand alone). Very long
// lines are marked as wholly changed.
func Inline(a, b string) (sa, sb []Span) {
	ta, tb := tokens(a), tokens(b)
	if len(ta)+len(tb) > 2000 {
		return []Span{{0, len([]rune(a))}}, []Span{{0, len([]rune(b))}}
	}
	ops := Lines(texts(ta), texts(tb))
	for _, o := range ops {
		switch o.Kind {
		case Delete:
			sa = append(sa, Span{ta[o.A0].pos, ta[o.A1-1].pos + ta[o.A1-1].n})
		case Insert:
			sb = append(sb, Span{tb[o.B0].pos, tb[o.B1-1].pos + tb[o.B1-1].n})
		}
	}
	return sa, sb
}

type token struct {
	s      string
	pos, n int // in runes
}

func tokens(s string) []token {
	var out []token
	rs := []rune(s)
	for i := 0; i < len(rs); {
		j := i + 1
		if isWord(rs[i]) {
			for j < len(rs) && isWord(rs[j]) {
				j++
			}
		}
		out = append(out, token{string(rs[i:j]), i, j - i})
		i = j
	}
	return out
}

func texts(ts []token) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.s
	}
	return out
}

func isWord(r rune) bool {
	return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127
}
