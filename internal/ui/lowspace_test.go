package ui

import "testing"

func TestLowSpace(t *testing.T) {
	const g = uint64(gib)
	for _, c := range []struct {
		free, total uint64
		low         bool
	}{
		{1 * g, 500 * g, true},    // under 2 GB
		{8 * g, 200 * g, true},    // 4 %, under 10 GB
		{40 * g, 2000 * g, false}, // 2 %, but 40 GB
		{30 * g, 100 * g, false},  // 30 %
		{3 * g, 32 * g, false},    // 9 %
		{1500 << 20, 4 * g, true}, // a small stick
		{0, 0, false},             // nothing known
	} {
		if lowSpace(c.free, c.total) != c.low {
			t.Errorf("%d of %d: want %v", c.free/g, c.total/g, c.low)
		}
	}
	var sc spaceCheck
	vols := map[string][2]uint64{"/home/a": {g, 500 * g}, "/home/a/x": {g, 500 * g}, "/mnt/big": {900 * g, 1000 * g}}
	free := func(p string) (uint64, uint64, bool) { v, ok := vols[p]; return v[0], v[1], ok }
	paths := []string{"/home/a", "/home/a/x", "/mnt/big", "/gone"}
	if got := sc.check(paths, free); len(got) != 1 || got[0].path != "/home/a" {
		t.Fatal("first:", got)
	}
	if got := sc.check(paths, free); len(got) != 0 {
		t.Fatal("said twice:", got)
	}
	vols["/home/a"], vols["/home/a/x"] = [2]uint64{g / 3, 500 * g}, [2]uint64{g / 3, 500 * g}
	if got := sc.check(paths, free); len(got) != 1 {
		t.Fatal("halved, not said again:", got)
	}
	vols["/home/a"], vols["/home/a/x"] = [2]uint64{50 * g, 500 * g}, [2]uint64{50 * g, 500 * g}
	sc.check(paths, free) // freed
	vols["/home/a"], vols["/home/a/x"] = [2]uint64{g, 500 * g}, [2]uint64{g, 500 * g}
	if got := sc.check(paths, free); len(got) != 1 {
		t.Fatal("low again after freeing, not said:", got)
	}
}
