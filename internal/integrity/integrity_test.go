package integrity

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func kinds(cs []Change) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Path+":"+strings.Join(c.What, "+"))
	}
	return strings.Join(out, " ")
}

func TestScanCompare(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.conf"), "a=1")
	write(t, filepath.Join(dir, "b.conf"), "b=1")
	write(t, filepath.Join(dir, "sub", "c"), "c")
	write(t, filepath.Join(dir, "touched"), "same")
	write(t, filepath.Join(dir, "skipme", "x"), "x")
	// Windows lets only administrators and Developer Mode make links
	linked := os.Symlink("a.conf", filepath.Join(dir, "link")) == nil
	skip := func(rel string) bool { return rel == "skipme" }
	ctx := context.Background()
	old, err := Scan(ctx, dir, skip, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f, d, _ := old.Counts(); f != 4 || d != 1 {
		t.Errorf("counts %d %d", f, d)
	}
	if _, ok := old.Items["skipme/x"]; ok {
		t.Error("skipped folder scanned")
	}
	write(t, filepath.Join(dir, "a.conf"), "a=2") // content
	os.Remove(filepath.Join(dir, "b.conf"))       // removed
	write(t, filepath.Join(dir, "sub", "new"), "n")
	os.Remove(filepath.Join(dir, "link"))
	os.Symlink("sub/c", filepath.Join(dir, "link")) // link retargeted
	later := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(dir, "touched"), later, later) // time only: no change
	if runtime.GOOS != "windows" {
		os.Chmod(filepath.Join(dir, "sub", "c"), 0o4755) // setuid: perms
	}
	now, err := Scan(ctx, dir, skip, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "a.conf:content b.conf:removed link:link sub/c:perms sub/new:added"
	if runtime.GOOS == "windows" {
		want = "a.conf:content b.conf:removed link:link sub/new:added"
	}
	if !linked {
		want = strings.Replace(want, " link:link", "", 1)
	}
	if got := kinds(Compare(old, now)); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	// a file becoming a folder
	os.Remove(filepath.Join(dir, "touched"))
	os.Mkdir(filepath.Join(dir, "touched"), 0o755)
	again, _ := Scan(ctx, dir, skip, nil)
	if got := kinds(Compare(now, again)); got != "touched:type+perms" && got != "touched:type" {
		t.Errorf("type: %s", got)
	}
}

func TestUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("modes do not stop reading here")
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "secret"), "s")
	os.Chmod(filepath.Join(dir, "secret"), 0)
	defer os.Chmod(filepath.Join(dir, "secret"), 0o600)
	b, err := Scan(context.Background(), dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if it := b.Items["secret"]; !it.NoRead || it.Hash != "" || it.Size != 1 {
		t.Errorf("%+v", it)
	}
	if _, _, u := b.Counts(); u != 1 {
		t.Error("counts")
	}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "w", "a"), "a")
	s := Store{Dir: filepath.Join(t.TempDir(), "baselines")}
	if _, err := s.Load(filepath.Join(dir, "w")); err != ErrNone {
		t.Errorf("%v", err)
	}
	b, _ := Scan(context.Background(), filepath.Join(dir, "w"), nil, nil)
	b.Daily = true
	if err := s.Save(b); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(filepath.Join(dir, "w"))
	if err != nil || len(got.Items) != 1 || !got.Daily || got.Items["a"].Hash != b.Items["a"].Hash {
		t.Fatalf("%+v %v", got, err)
	}
	if len(Compare(b, got)) != 0 {
		t.Error("a loaded baseline differs from the saved one")
	}
	sum, _ := s.Sum(b.Root)
	if len(sum) != 64 || len(s.All()) != 1 {
		t.Errorf("%q %d", sum, len(s.All()))
	}
	// a check (its time saved) or daily turned off: the same snapshot
	got.Checked, got.Daily = time.Now(), false
	s.Save(got)
	if again, _ := s.Sum(b.Root); again != sum {
		t.Error("the hash changed with the time of a check")
	}
	// rewritten: another hash
	got.Items["a"] = Item{Kind: "f", Hash: strings.Repeat("0", 64)}
	s.Save(got)
	if again, _ := s.Sum(b.Root); again == sum {
		t.Error("a rewritten snapshot has the same hash")
	}
	s.Remove(b.Root)
	if len(s.All()) != 0 {
		t.Error("not removed")
	}
}

func TestCancel(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 20; i++ {
		write(t, filepath.Join(dir, string(rune('a'+i))), "x")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, dir, nil, nil); err == nil {
		t.Error("not cancelled")
	}
}
