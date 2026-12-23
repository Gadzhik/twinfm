package vault

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A file renamed in case only in the working folder (Report.txt to
// report.txt) is kept: where names ignore case its new .age is the old
// one, which must not then be removed as deleted.
func TestCaseRename(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	dir := filepath.Join(t.TempDir(), "safe")
	const pw = "correct horse 42"
	if err := Create(dir, pw); err != nil {
		t.Fatal(err)
	}
	v, err := Open(dir, pw)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	work, err := v.Unlock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(work, "Sub", "Report.txt"), "the only copy")
	if _, err := v.Lock(ctx, work); err != nil {
		t.Fatal(err)
	}
	if work, err = v.Unlock(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(work, "Sub", "Report.txt"), filepath.Join(work, "Sub", "report.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Lock(ctx, work); err != nil {
		t.Fatal(err)
	}
	if work, err = v.Unlock(ctx); err != nil {
		t.Fatal(err)
	}
	defer v.Lock(ctx, work)
	es, _ := os.ReadDir(filepath.Join(work, "Sub"))
	if len(es) != 1 || es[0].Name() != "report.txt" {
		var names []string
		for _, e := range es {
			names = append(names, e.Name())
		}
		t.Fatalf("Sub holds %v, want [report.txt]", names)
	}
	if got := read(t, filepath.Join(work, "Sub", "report.txt")); got != "the only copy" {
		t.Errorf("report.txt holds %q", got)
	}
}
