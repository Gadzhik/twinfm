package du

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"twinfm/internal/vfs"
)

func write(t *testing.T, p string, b []byte) {
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScan(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "big", "a.bin"), make([]byte, 5000))
	write(t, filepath.Join(d, "big", "deep", "b.bin"), make([]byte, 3000))
	write(t, filepath.Join(d, "small.txt"), make([]byte, 100))
	l := vfs.NewLocal()
	var pr Progress
	root, err := Scan(context.Background(), l, vfs.FromOS(d), &pr)
	if err != nil {
		t.Fatal(err)
	}
	if root.Size != 8100 || root.Files != 3 || pr.Files.Load() != 3 || pr.Bytes.Load() != 8100 {
		t.Fatalf("root %d/%d progress %d", root.Size, root.Files, pr.Files.Load())
	}
	big := root.Children[0]
	if big.Name != "big" || big.Size != 8000 || big.Children[0].Name != "a.bin" {
		t.Fatalf("order: %+v", big)
	}
	deep := big.Children[1].Children[0]
	if got := deep.Path(vfs.FromOS(d), l.Join); got != vfs.FromOS(filepath.Join(d, "big", "deep", "b.bin")) {
		t.Fatalf("path %s", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, l, vfs.FromOS(d), nil); err == nil {
		t.Fatal("cancel ignored")
	}
}

func TestSquarify(t *testing.T) {
	sizes := []int64{6, 6, 4, 3, 2, 2, 1, 0}
	rs := Squarify(sizes, 0, 0, 600, 400)
	if len(rs) != 7 {
		t.Fatalf("%d tiles", len(rs))
	}
	total := 0.0
	for _, r := range rs {
		total += r.W * r.H
		want := float64(sizes[r.Index]) / 24 * 600 * 400
		if math.Abs(r.W*r.H-want) > 1e-6 {
			t.Errorf("tile %d area %f, want %f", r.Index, r.W*r.H, want)
		}
		if r.X < -1e-9 || r.Y < -1e-9 || r.X+r.W > 600+1e-6 || r.Y+r.H > 400+1e-6 {
			t.Errorf("tile %d outside: %+v", r.Index, r)
		}
		if ar := max(r.W/r.H, r.H/r.W); ar > 4 {
			t.Errorf("tile %d too thin: %f", r.Index, ar)
		}
	}
	if math.Abs(total-600*400) > 1e-6 {
		t.Fatalf("area %f", total)
	}
	// no overlaps
	for i := range rs {
		for j := i + 1; j < len(rs); j++ {
			a, b := rs[i], rs[j]
			if a.X+1e-6 < b.X+b.W && b.X+1e-6 < a.X+a.W && a.Y+1e-6 < b.Y+b.H && b.Y+1e-6 < a.Y+a.H {
				t.Errorf("tiles %d and %d overlap", a.Index, b.Index)
			}
		}
	}
}

func TestDuplicates(t *testing.T) {
	d := t.TempDir()
	same := bytes.Repeat([]byte("x"), 200<<10)
	diffTail := append(bytes.Repeat([]byte("x"), 200<<10-1), 'y') // same size and head, other end
	write(t, filepath.Join(d, "a", "1.bin"), same)
	write(t, filepath.Join(d, "b", "2.bin"), same)
	write(t, filepath.Join(d, "c", "3.bin"), same)
	write(t, filepath.Join(d, "c", "4.bin"), diffTail)
	write(t, filepath.Join(d, "s1.txt"), []byte("hello"))
	write(t, filepath.Join(d, "s2.txt"), []byte("hello"))
	write(t, filepath.Join(d, "e1"), nil)
	write(t, filepath.Join(d, "e2"), nil)
	l := vfs.NewLocal()
	gs, err := FindDuplicates(context.Background(), l, vfs.FromOS(d), 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 2 || len(gs[0].Files) != 3 || gs[0].Wasted() != 2*(200<<10) || len(gs[1].Files) != 2 || gs[1].Size != 5 {
		t.Fatalf("groups %+v", gs)
	}
	// minimum size leaves the small ones out
	gs, _ = FindDuplicates(context.Background(), l, vfs.FromOS(d), 1024, nil, nil)
	if len(gs) != 1 {
		t.Fatalf("min size: %d groups", len(gs))
	}
}
