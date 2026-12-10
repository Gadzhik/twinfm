package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDirHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dirs.json")
	h := LoadDirHistory(path)
	now := time.Now()
	old := now.Add(-30 * 24 * time.Hour)
	for i := 0; i < 8; i++ {
		h.visitAt("/old/often", old) // many visits long ago: 8/4 = 2
	}
	h.visitAt("/new/once", now) // one visit now: 1*4 = 4
	h.visitAt("/new/twice", now.Add(-2*time.Hour))
	h.visitAt("/new/twice", now.Add(-2*time.Hour)) // 2*2 = 4
	r := h.Ranked(now)
	if r[0] != "/new/once" && r[0] != "/new/twice" || r[2] != "/old/often" {
		t.Fatalf("ranked %v", r)
	}
	if err := h.Save(); err != nil {
		t.Fatal(err)
	}
	h2 := LoadDirHistory(path)
	if len(h2.Dirs) != 3 || h2.Dirs["/old/often"].Count != 8 {
		t.Fatalf("reloaded %+v", h2.Dirs)
	}
	h2.Forget("/old/often")
	if h2.Frecency("/old/often", now) != 0 {
		t.Fatal("forgotten folder still ranked")
	}

	// counts decay once they add up to too much; rarely used folders go
	big := LoadDirHistory("")
	big.Dirs["/rare"] = &DirStat{Count: 1, Last: now.Unix()}
	big.Dirs["/busy"] = &DirStat{Count: dirsMaxTotal, Last: now.Unix()}
	big.visitAt("/busy", now)
	if _, ok := big.Dirs["/rare"]; ok || big.Dirs["/busy"].Count > dirsMaxTotal {
		t.Fatalf("no decay: %+v", big.Dirs)
	}
}
