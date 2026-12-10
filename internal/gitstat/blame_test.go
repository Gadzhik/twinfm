package gitstat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gitEnv(t *testing.T) {
	if !Available() {
		t.Skip("no git")
	}
	for k, v := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1"} {
		t.Setenv(k, v)
	}
}

func commitAs(t *testing.T, dir, who, when, msg string) {
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", msg, "--author", who+" <"+who+"@example.com>", "--date", when)
}

func TestBlame(t *testing.T) {
	gitEnv(t)
	ctx := context.Background()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	f := filepath.Join(dir, "main.go")
	write(t, f, "package main\n\nfunc main() {}\n")
	commitAs(t, dir, "ann", "2026-01-02T10:00:00Z", "Start")
	write(t, f, "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n")
	commitAs(t, dir, "bob", "2026-03-04T10:00:00Z", "Say hi")
	git(t, dir, "mv", "main.go", "app.go")
	commitAs(t, dir, "bob", "2026-03-05T10:00:00Z", "Rename")
	f = filepath.Join(dir, "app.go")
	write(t, f, "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n// todo\n")

	ls, err := Blame(ctx, dir, f)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range ls {
		who := l.Author
		if l.Uncommitted() {
			who = "-"
		}
		got = append(got, who+"|"+l.Summary+"|"+l.Text)
	}
	want := strings.Join([]string{
		"ann|Start|package main", "ann|Start|", "bob|Say hi|func main() {", "bob|Say hi|\tprintln(\"hi\")", "bob|Say hi|}", "-||// todo",
	}, "\n")
	if strings.Join(got, "\n") != want {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), want)
	}
	if ls[0].OrigRel != "main.go" || ls[0].Date.Year() != 2026 || ls[0].Num != 1 || ls[3].Num != 4 {
		t.Errorf("line 1: %+v / %+v", ls[0], ls[3])
	}
	p, err := FilePatch(ctx, dir, ls[3].Hash, ls[3].OrigRel)
	if err != nil || !strings.Contains(p, "+\tprintln(\"hi\")") || !strings.Contains(p, "Say hi") {
		t.Fatalf("patch %q %v", p, err)
	}
}

func TestWriteIndex(t *testing.T) {
	gitEnv(t)
	ctx := context.Background()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	f := filepath.Join(dir, "a.txt")
	write(t, f, "1\n2\n3\n")
	commitAs(t, dir, "ann", "2026-01-02T10:00:00Z", "Start")
	write(t, f, "1 changed\n2\n3 changed\n")
	// stage only the first line's change
	if err := WriteIndex(ctx, dir, f, []byte("1 changed\n2\n3\n"), false); err != nil {
		t.Fatal(err)
	}
	staged, _, _ := Show(ctx, dir, ":", f)
	if string(staged) != "1 changed\n2\n3\n" {
		t.Fatalf("index %q", staged)
	}
	if b, _ := os.ReadFile(f); string(b) != "1 changed\n2\n3 changed\n" {
		t.Fatalf("work tree changed: %q", b)
	}
	// a new file staged then taken out again
	n := filepath.Join(dir, "n.txt")
	write(t, n, "x\n")
	if err := WriteIndex(ctx, dir, n, []byte("x\n"), false); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := Show(ctx, dir, ":", n); !ok {
		t.Fatal("new file not staged")
	}
	if err := WriteIndex(ctx, dir, n, nil, true); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := Show(ctx, dir, ":", n); ok {
		t.Fatal("new file still staged")
	}
}
