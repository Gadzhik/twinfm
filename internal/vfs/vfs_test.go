package vfs

import "testing"

func TestLocalPaths(t *testing.T) {
	l := NewLocal()
	cases := map[string]string{"/a/b": "/a", "/a": "/", "/": "/", "C:/x": "C:/", "C:/": "C:/"}
	for in, want := range cases {
		if got := l.Parent(in); got != want {
			t.Errorf("Parent(%q)=%q want %q", in, got, want)
		}
	}
	if l.Join("C:/", "x") != "C:/x" || l.Join("/", "x") != "/x" {
		t.Error("join")
	}
	if l.Root("c:/foo") != "C:/" || l.Root("/foo") != "/" {
		t.Error("root")
	}
}

func TestSort(t *testing.T) {
	es := []Entry{{Name: "b.txt", Size: 1}, {Name: "dir", IsDir: true}, {Name: "a.go", Size: 5}}
	SortEntries(es, SortName, false)
	if es[0].Name != "dir" || es[1].Name != "a.go" {
		t.Fatal(es)
	}
	SortEntries(es, SortSize, true)
	if es[1].Name != "a.go" {
		t.Fatal(es)
	}
}

func TestEntryHidden(t *testing.T) {
	for _, c := range []struct {
		e    Entry
		want bool
	}{
		{Entry{Name: ".git"}, true},
		{Entry{Name: "a.txt"}, false},
		{Entry{Name: "a.txt", Attrs: "-H-A"}, true},
		{Entry{Name: "a.txt", Attrs: "R--A"}, false},
	} {
		if got := c.e.Hidden(); got != c.want {
			t.Errorf("%+v Hidden() = %v", c.e, got)
		}
	}
}
