//go:build !windows

package platform

import (
	"testing"
	"time"
)

func TestIconLookup(t *testing.T) {
	done := make(chan struct{})
	start := time.Now()
	WarmIcons(func() { close(done) })
	<-done
	t.Logf("index built in %v, %d icons", time.Since(start), len(icons.files))
	for _, c := range []struct {
		n   string
		dir bool
	}{{"a.pdf", false}, {"b.go", false}, {"c.png", false}, {"d.zip", false}, {"Music", true}, {"x", true}, {"noext", false}} {
		_, key, ok := IconFor(c.n, c.dir)
		t.Logf("%-8s dir=%v -> %v %s", c.n, c.dir, ok, key)
	}
	if len(icons.files) > 0 {
		if _, _, ok := IconFor("x", true); !ok {
			t.Fatal("no folder icon although the theme has icons")
		}
	}
}
