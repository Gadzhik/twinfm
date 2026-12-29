package ops

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/tags"
)

// A copy keeps the tags of the files and folders copied.
func TestCopyKeepsTags(t *testing.T) {
	root, l := mkTree(t)
	src := filepath.FromSlash(root + "/src")
	if err := tags.Set(src, []string{"blue"}); errors.Is(err, tags.ErrUnsupported) {
		t.Skip("no tags on this drive")
	}
	tags.Set(filepath.Join(src, "a.txt"), []string{"red", "work"})
	c := &Copier{Src: l, Dst: l}
	if err := c.Run(context.Background(), []Item{item(t, l, root+"/src")}, root+"/dst", ""); err != nil {
		t.Fatal(err)
	}
	if g, _ := tags.Get(filepath.FromSlash(root + "/dst/src/a.txt")); strings.Join(g, ",") != "red,work" {
		t.Error("file:", g)
	}
	if g, _ := tags.Get(filepath.FromSlash(root + "/dst/src")); strings.Join(g, ",") != "blue" {
		t.Error("folder:", g)
	}
}
