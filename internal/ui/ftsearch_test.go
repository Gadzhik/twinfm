package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/ftindex"
)

// Ctrl+Alt+W indexes the folder, finds by words and phrases with the
// place in the text, shows a hit in the other panel; opened again from a
// folder below, it uses the same index for that folder only.
func TestWordSearch(t *testing.T) {
	cache := t.TempDir()
	old := ftCacheDir
	ftCacheDir = func() string { return cache }
	defer func() { ftCacheDir = old }()
	dir := t.TempDir()
	put(t, filepath.Join(dir, "work", "report.txt"), []byte("Квартальный отчёт: выручка выросла на 12 процентов."))
	put(t, filepath.Join(dir, "work", "plan.md"), []byte("План: выручка, затем найм."))
	put(t, filepath.Join(dir, "home", "list.txt"), []byte("Купить хлеб. Выручка не нужна."))
	a := duApp(t, dir)
	uiDoWait(func() { a.runAction("search_words") })
	var v *ftView
	waitFor(t, func() bool {
		uiDoWait(func() {
			for _, p := range a.panels {
				if f := p.doc; f != nil && v == nil {
					v, _ = f.owner.(*ftView)
				}
			}
		})
		ready := false
		if v != nil {
			uiDoWait(func() { ready = v.ready })
		}
		return ready
	})
	if v.ix.Len() != 3 || len(a.cfg.TextIndexes) != 1 {
		t.Fatal(v.ix.Len(), a.cfg.TextIndexes)
	}
	ask := func(q string) []ftHit {
		uiDoWait(func() { v.query.SetText(q); v.search() })
		var got []ftHit
		waitFor(t, func() bool {
			done := false
			uiDoWait(func() { done = v.asked == q; got = v.hits })
			return done
		})
		return got
	}
	if h := ask("выручка -хлеб"); len(h) != 2 {
		t.Fatal(h)
	}
	h := ask(`"выросла на 12"`)
	if len(h) != 1 || filepath.Base(h[0].Rel) != "report.txt" || !strings.Contains(h[0].snippet, "выросла на 12") {
		t.Fatal(h)
	}
	if h := ask(`"на выросла"`); len(h) != 0 {
		t.Fatal("not the phrase:", h)
	}
	uiDoWait(func() { v.open(0) })
	h = ask("выручка")
	uiDoWait(func() { v.open(0) })
	waitFor(t, func() bool {
		ok := false
		uiDoWait(func() {
			for _, p := range a.panels {
				if strings.HasSuffix(p.tab().path, "work") || strings.HasSuffix(p.tab().path, "home") {
					ok = true
				}
			}
		})
		return ok
	})
	root, sub := a.ftRoot(filepath.Join(dir, "home"))
	if root != dir || sub != "home" {
		t.Fatal(root, sub)
	}
	if got := v.ix.Search(ftindex.Parse("выручка"), sub, 0); len(got) != 1 {
		t.Fatal("below a folder:", got)
	}
}
