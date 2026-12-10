package merge

import (
	"strings"
	"testing"
)

const sample = `package main
<<<<<<< HEAD
func a() int { return 1 }
=======
func a() int { return 2 }
>>>>>>> feature
middle
<<<<<<< HEAD
x := 1
||||||| base
x := 0
=======
x := 2
y := 3
>>>>>>> feature
end
`

func TestParseAndResolve(t *testing.T) {
	f := Parse(sample)
	cs := f.Conflicts()
	if len(cs) != 2 || f.Unresolved() != 2 {
		t.Fatalf("%d conflicts", len(cs))
	}
	if cs[0].OursLabel != "HEAD" || cs[0].TheirsLabel != "feature" || cs[0].HasBase || cs[0].Start != 1 {
		t.Errorf("first %+v", cs[0])
	}
	if !cs[1].HasBase || strings.Join(cs[1].Base, "|") != "x := 0" || strings.Join(cs[1].Theirs, "|") != "x := 2|y := 3" {
		t.Errorf("second %+v", cs[1])
	}
	// nothing resolved: the text is unchanged
	if f.Text() != sample {
		t.Fatalf("round trip\n%s", f.Text())
	}
	b, a := f.Context(cs[1], 5)
	if strings.Join(b, "|") != "middle" || strings.Join(a, "|") != "end" {
		t.Errorf("context %q %q", b, a)
	}
	cs[0].Choose(Theirs)
	cs[1].Choose(Both)
	want := "package main\nfunc a() int { return 2 }\nmiddle\nx := 1\nx := 2\ny := 3\nend\n"
	if f.Text() != want || f.Unresolved() != 0 {
		t.Fatalf("got\n%s", f.Text())
	}
	cs[1].Reopen()
	if !strings.Contains(f.Text(), "||||||| base") {
		t.Fatal("reopen lost the markers")
	}
}

func TestParseOdd(t *testing.T) {
	// CRLF kept; an unclosed block stays text; "<<<<<<<<" is not a marker
	f := Parse("a\r\n<<<<<<< ours\r\nb\r\n=======\r\nc\r\n>>>>>>> theirs\r\n")
	f.Conflicts()[0].Choose(Ours)
	if f.Text() != "a\r\nb\r\n" {
		t.Fatalf("%q", f.Text())
	}
	odd := "<<<<<<<< not\n<<<<<<< open\nno end\n"
	if f := Parse(odd); len(f.Conflicts()) != 0 || f.Text() != odd {
		t.Fatalf("odd %q", f.Text())
	}
}
