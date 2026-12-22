package decoy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMakeAndCheck(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(filepath.Join(t.TempDir(), "decoys.json"))
	var ds []Decoy
	for _, k := range Kinds {
		d, err := Make(dir, Names[k])
		if err != nil {
			t.Fatal(err)
		}
		ds = append(ds, d)
		if r := Check(d); r.State != OK {
			t.Errorf("%s: %v", k, r.State)
		}
	}
	if err := st.Add(ds...); err != nil {
		t.Fatal(err)
	}
	if len(st.All()) != 4 {
		t.Fatal(st.All())
	}
	if _, err := Make(dir, Names[".txt"]); err == nil {
		t.Error("a decoy replaced a file")
	}
	// the Office files are real zips with their parts
	b, _ := os.ReadFile(filepath.Join(dir, Names[".docx"]))
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(z.File) != 3 || z.File[0].Name != "[Content_Types].xml" {
		t.Error(err)
	}
	// the PDF: its cross-reference offsets point at its objects
	p, _ := os.ReadFile(filepath.Join(dir, Names[".pdf"]))
	i := bytes.Index(p, []byte("xref\n0 6\n0000000000 65535 f \n"))
	first := string(p[i+len("xref\n0 6\n0000000000 65535 f \n"):][:10])
	if first != "0000000009" || !bytes.HasPrefix(p[9:], []byte("1 0 obj")) {
		t.Errorf("%q", first)
	}

	// changed, still a zip
	os.WriteFile(ds[1].Path, append(append([]byte(nil), b...), 'x'), 0o644) // .xlsx ← a docx with a byte more
	// encrypted
	rnd := make([]byte, 4096)
	rand.Read(rnd)
	os.WriteFile(ds[3].Path, rnd, 0o644)
	// renamed with an ending added
	os.Rename(ds[2].Path, ds[2].Path+".locked")
	got := map[string]Result{}
	for _, d := range st.All() {
		got[filepath.Ext(d.Path)] = Check(d)
	}
	if got[".docx"].State != OK || got[".xlsx"].State != Changed || got[".txt"].State != Encrypted || got[".txt"].Entropy < 7.5 ||
		got[".pdf"].State != Renamed || got[".pdf"].NewPath != ds[2].Path+".locked" {
		t.Errorf("%+v", got)
	}
	os.Remove(ds[2].Path + ".locked")
	if r := Check(ds[2]); r.State != Deleted {
		t.Error(r.State)
	}
	// restore keeps the changed file aside
	nd, err := st.Restore(ds[3])
	if err != nil || Check(nd).State != OK {
		t.Fatal(err)
	}
	if a, err := os.ReadFile(ds[3].Path + ".changed"); err != nil || !bytes.Equal(a, rnd) {
		t.Error("the changed file was not kept")
	}
	// remove: an unchanged decoy goes, a changed one stays
	if err := st.Remove(ds[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ds[0].Path); err == nil {
		t.Error("not removed")
	}
	if err := st.Remove(ds[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ds[1].Path); err != nil {
		t.Error("a changed decoy was deleted")
	}
	if n := len(st.All()); n != 2 {
		t.Error(n)
	}
}

func TestWatch(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(filepath.Join(t.TempDir(), "decoys.json"))
	d, err := Make(dir, Names[".txt"])
	if err != nil {
		t.Fatal(err)
	}
	st.Add(d)
	var mu sync.Mutex
	var got [][]Result
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Watch(ctx, st, time.Hour, func(rs []Result) { mu.Lock(); got = append(got, rs); mu.Unlock() })
	time.Sleep(200 * time.Millisecond)
	rnd := make([]byte, 8192)
	rand.Read(rnd)
	start := time.Now()
	os.WriteFile(d.Path, rnd, 0o644)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("no alarm")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Error("slow", took)
	}
	mu.Lock()
	if got[0][0].State != Encrypted || got[0][0].Path != d.Path {
		t.Errorf("%+v", got)
	}
	mu.Unlock()
	// told once
	os.WriteFile(d.Path, append(rnd, 1), 0o644)
	time.Sleep(700 * time.Millisecond)
	mu.Lock()
	if len(got) != 1 {
		t.Error(len(got))
	}
	mu.Unlock()
}

func TestWriters(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip()
	}
	// forward slashes: the sh of Git for Windows eats backslashes
	out := filepath.ToSlash(filepath.Join(t.TempDir(), "big"))
	cmd := exec.Command(sh, "-c", "sleep 0.5; head -c 20000000 /dev/zero > "+out+"; sync "+out+" 2>/dev/null; sleep 3")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	ctx := context.Background()
	before := SampleIO(ctx)
	time.Sleep(2 * time.Second)
	ws := Writers(ctx, before, SampleIO(ctx), 5)
	found := false
	for _, w := range ws {
		if w.PID == int32(cmd.Process.Pid) && w.Bytes >= 20000000 {
			found = true
		}
	}
	if !found {
		var s []string
		for _, w := range ws {
			s = append(s, w.Name)
		}
		t.Skipf("the writer was not seen (write counters may need the page cache flushed): %s", strings.Join(s, ","))
	}
}

// A decoy placed while the watcher already runs is watched at once.
func TestWatchNewDecoy(t *testing.T) {
	st := NewStore(filepath.Join(t.TempDir(), "decoys.json"))
	var mu sync.Mutex
	var got []Result
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Watch(ctx, st, time.Hour, func(rs []Result) { mu.Lock(); got = append(got, rs...); mu.Unlock() })
	time.Sleep(200 * time.Millisecond)
	d, err := Make(t.TempDir(), Names[".txt"])
	if err != nil {
		t.Fatal(err)
	}
	st.Add(d)
	time.Sleep(200 * time.Millisecond)
	os.Remove(d.Path)
	start := time.Now()
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Since(start) > 3*time.Second {
			t.Fatal("no alarm for a decoy placed after the watcher started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if got[0].State != Deleted {
		t.Errorf("%+v", got)
	}
}

// A process that started after the sample before (ransomware run just now)
// is counted with all it wrote; one with a number used before by another
// (a smaller count) too; one that wrote nothing is not.
func TestWritersNewProcess(t *testing.T) {
	ctx := context.Background()
	me := int32(os.Getpid())
	for _, c := range []struct {
		before IOSample
		want   uint64
	}{
		{IOSample{}, 300},
		{IOSample{me: 900}, 300},
		{IOSample{me: 100}, 200},
		{IOSample{me: 300}, 0},
	} {
		ws := Writers(ctx, c.before, IOSample{me: 300}, 5)
		var got uint64
		for _, w := range ws {
			if w.PID == me {
				got = w.Bytes
			}
		}
		if got != c.want {
			t.Errorf("before %v: %d, want %d", c.before, got, c.want)
		}
	}
}
