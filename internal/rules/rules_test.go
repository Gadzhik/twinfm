package rules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func put(t *testing.T, p, body string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestPlanAndRunMove(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)
	old := time.Date(2025, 3, 9, 10, 0, 0, 0, time.Local)
	put(t, filepath.Join(dir, "a.pdf"), "a", old)
	put(t, filepath.Join(dir, "B.PDF"), "b", old)
	put(t, filepath.Join(dir, "new.pdf"), "n", now.Add(-time.Hour)) // too new
	put(t, filepath.Join(dir, "c.txt"), "c", old)                   // not matched
	put(t, filepath.Join(dir, "d.pdf.part"), "d", old)              // still downloading
	put(t, filepath.Join(dir, ".hidden.pdf"), "h", old)
	put(t, filepath.Join(dir, "sub", "e.pdf"), "e", old) // in a subfolder: not looked at
	// the target already has an a.pdf: the moved one gets a free name
	put(t, filepath.Join(dir, "Docs", "2025", "03", "a.pdf"), "older a", old)
	r := Rule{Folder: dir, Match: "*.pdf", OlderDays: 7, Action: Move, Target: "Docs/{year}/{month}"}
	steps, err := Plan(r, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []Step{
		{filepath.Join(dir, "B.PDF"), filepath.Join(dir, "Docs", "2025", "03", "B.PDF")},
		{filepath.Join(dir, "a.pdf"), filepath.Join(dir, "Docs", "2025", "03", "a (2).pdf")},
	}
	if len(steps) != len(want) {
		t.Fatalf("%v", steps)
	}
	for i := range want {
		if steps[i] != want[i] {
			t.Errorf("step %d: %v, want %v", i, steps[i], want[i])
		}
	}
	res := Run(r, steps, nil)
	if res.Done != 2 || len(res.Errors) != 0 {
		t.Fatalf("%+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "Docs", "2025", "03", "a (2).pdf")); string(b) != "a" {
		t.Errorf("moved a: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "Docs", "2025", "03", "a.pdf")); string(b) != "older a" {
		t.Error("the file at the target was overwritten")
	}
	if _, err := os.Stat(filepath.Join(dir, "a.pdf")); err == nil {
		t.Error("a.pdf still there")
	}
	// once done, nothing more to do
	if steps, _ := Plan(r, now); len(steps) != 0 {
		t.Errorf("again: %v", steps)
	}
}

func TestCopyKeepsTimeAndTrash(t *testing.T) {
	dir, to := t.TempDir(), t.TempDir()
	old := time.Date(2024, 1, 2, 3, 4, 5, 0, time.Local)
	put(t, filepath.Join(dir, "x.jpg"), "x", old)
	put(t, filepath.Join(dir, "y.zip"), "y", old)
	r := Rule{Folder: dir, Match: "*.jpg", Action: Copy, Target: filepath.Join(to, "{ext}")}
	steps, _ := Plan(r, time.Now())
	if res := Run(r, steps, nil); res.Done != 1 {
		t.Fatalf("%+v", res)
	}
	info, err := os.Stat(filepath.Join(to, "jpg", "x.jpg"))
	if err != nil || !info.ModTime().Equal(old) {
		t.Errorf("copy: %v %v", err, info)
	}
	if _, err := os.Stat(filepath.Join(dir, "x.jpg")); err != nil {
		t.Error("copy removed the original")
	}
	var trashed []string
	tr := Rule{Folder: dir, Match: "*.zip", Action: Trash}
	steps, _ = Plan(tr, time.Now())
	res := Run(tr, steps, func(p string) error { trashed = append(trashed, p); return nil })
	if res.Done != 1 || len(trashed) != 1 || trashed[0] != filepath.Join(dir, "y.zip") {
		t.Errorf("%+v %v", res, trashed)
	}
}

// A target taken between the plan and the run is not overwritten.
func TestRunNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a.txt"), "mine", time.Now())
	r := Rule{Folder: dir, Match: "*", Action: Move, Target: "out"}
	steps, _ := Plan(r, time.Now())
	put(t, filepath.Join(dir, "out", "a.txt"), "theirs", time.Now())
	res := Run(r, steps, nil)
	if res.Done != 0 || len(res.Errors) != 1 {
		t.Fatalf("%+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "out", "a.txt")); string(b) != "theirs" {
		t.Error("overwritten")
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err != nil {
		t.Error("the source is gone")
	}
}

func TestCheck(t *testing.T) {
	for _, r := range []Rule{
		{Match: "*", Action: Trash},
		{Folder: "/x", Action: Trash},
		{Folder: "/x", Match: "*", Action: Move},
		{Folder: "/x", Match: "*", Action: "burn"},
		{Folder: "/x", Match: "*", Action: Trash, OlderDays: -1},
	} {
		if r.Check() == nil {
			t.Errorf("%+v passed", r)
		}
	}
	// a target that is the folder itself moves nothing
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a"), "a", time.Now())
	if steps, _ := Plan(Rule{Folder: dir, Match: "*", Action: Move, Target: "."}, time.Now()); len(steps) != 0 {
		t.Errorf("%v", steps)
	}
}
