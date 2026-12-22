package versions

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Windows' names are the same in any case: a folder chosen as c:\users\…
// still leaves out the store kept inside it (else each look keeps the
// blobs of the last one, without end).
func TestStoreInsideAnyCase(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "a.txt"), "made-up", time.Now().Add(-time.Hour))
	s, err := Open(filepath.Join(root, "store"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Set([]string{strings.ToUpper(root)}, nil, Policy{})
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if n, err := s.Look(ctx); err != nil || n != map[bool]int{true: 1}[i == 0] {
			t.Fatal(i, n, err)
		}
	}
}
