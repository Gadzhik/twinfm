package diff

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// apply rebuilds b from a and the script, checking the script is consistent.
func apply(t *testing.T, a, b []string, ops []Op) {
	t.Helper()
	var out []string
	ai, bi := 0, 0
	for _, o := range ops {
		if o.A0 != ai || o.B0 != bi {
			t.Fatalf("gap at %+v (a %d b %d)", o, ai, bi)
		}
		switch o.Kind {
		case Equal:
			for i := o.A0; i < o.A1; i++ {
				if a[i] != b[o.B0+i-o.A0] {
					t.Fatalf("equal op on different lines %+v", o)
				}
				out = append(out, a[i])
			}
		case Insert:
			if o.A0 != o.A1 {
				t.Fatalf("insert with A lines %+v", o)
			}
			out = append(out, b[o.B0:o.B1]...)
		case Delete:
			if o.B0 != o.B1 {
				t.Fatalf("delete with B lines %+v", o)
			}
		}
		ai, bi = o.A1, o.B1
	}
	if ai != len(a) || bi != len(b) || strings.Join(out, "\n") != strings.Join(b, "\n") {
		t.Fatalf("script does not rebuild b: %q", out)
	}
}

func changed(ops []Op) int {
	n := 0
	for _, o := range ops {
		if o.Kind != Equal {
			n += (o.A1 - o.A0) + (o.B1 - o.B0)
		}
	}
	return n
}

func TestLines(t *testing.T) {
	a := SplitLines("a\nb\nc\nd\ne\n")
	b := SplitLines("a\nx\nc\nd\ny\nz\n")
	ops := Lines(a, b)
	apply(t, a, b, ops)
	if changed(ops) != 5 { // b→x (2), e→y,z (3)
		t.Fatalf("not minimal: %+v", ops)
	}
	for _, c := range [][2]string{{"", ""}, {"", "a\nb"}, {"a\nb", ""}, {"same\n", "same\n"}, {"a\r\nb\r\n", "a\nb\n"}} {
		x, y := SplitLines(c[0]), SplitLines(c[1])
		apply(t, x, y, Lines(x, y))
	}
	if ops := Lines(SplitLines("a\r\nb\r\n"), SplitLines("a\nb")); len(ops) != 1 || ops[0].Kind != Equal {
		t.Fatalf("line ends: %+v", ops)
	}
}

func TestLinesRandom(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	words := []string{"a", "b", "c", "d", "e"}
	for i := 0; i < 500; i++ {
		var a, b []string
		for j := r.Intn(30); j > 0; j-- {
			a = append(a, words[r.Intn(len(words))])
		}
		for j := r.Intn(30); j > 0; j-- {
			b = append(b, words[r.Intn(len(words))])
		}
		ops := Lines(a, b)
		apply(t, a, b, ops)
		// shortest: changed lines = n + m - 2*LCS
		if got, want := changed(ops), len(a)+len(b)-2*lcs(a, b); got != want {
			t.Fatalf("%v → %v: %d changes, want %d", a, b, got, want)
		}
	}
}

func lcs(a, b []string) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp[0][0]
}

func TestInline(t *testing.T) {
	sa, sb := Inline(`x := compute(a, b)`, `x := compute(a, c)`)
	if len(sa) != 1 || len(sb) != 1 || sa[0] != (Span{16, 17}) || sb[0] != (Span{16, 17}) {
		t.Fatalf("%v %v", sa, sb)
	}
	sa, sb = Inline("привет мир", "привет всем")
	if len(sa) != 1 || sa[0] != (Span{7, 10}) || sb[0] != (Span{7, 11}) {
		t.Fatalf("runes: %v %v", sa, sb)
	}
}

func TestLarge(t *testing.T) {
	var a, b []string
	for i := 0; i < 50000; i++ {
		a = append(a, strings.Repeat("x", i%7))
		b = append(b, strings.Repeat("x", i%7))
	}
	b[100] = "changed"
	b = append(b[:30000], append([]string{"new"}, b[30000:]...)...)
	ops := Lines(a, b)
	apply(t, a, b, ops)
	if changed(ops) != 3 {
		t.Fatalf("changes %d", changed(ops))
	}
}

func TestVeryDifferent(t *testing.T) {
	var a, b []string
	for i := 0; i < 20000; i++ {
		a = append(a, fmt.Sprint("a", i))
		b = append(b, fmt.Sprint("b", i))
	}
	ops := Lines(a, b)
	apply(t, a, b, ops)
}
