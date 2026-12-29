package photodesc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func put(t *testing.T, p string, n int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, make([]byte, n), 0o644)
}

func TestIndex(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(root, "a.jpg"), 20<<10)
	put(t, filepath.Join(root, "trip", "b.png"), 20<<10)
	put(t, filepath.Join(root, "icon.png"), 1<<10)
	put(t, filepath.Join(root, ".thumbs", "c.jpg"), 20<<10)
	put(t, filepath.Join(root, "notes.txt"), 20<<10)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(root, "a.jpg"), old, old)
	ix := Open(cache, root)
	todo, total, err := ix.Pending()
	if err != nil || total != 2 || len(todo) != 2 || todo[0] != "trip/b.png" {
		t.Fatal(todo, total, err)
	}
	st, _ := os.Stat(filepath.Join(root, "a.jpg"))
	ix.Set("a.jpg", Desc{Size: st.Size(), Mod: st.ModTime(), Model: "m", Text: "A grey cat sleeping on a red sofa. Серый кот спит на красном диване."})
	st, _ = os.Stat(filepath.Join(root, "trip", "b.png"))
	ix.Set("trip/b.png", Desc{Size: st.Size(), Mod: st.ModTime(), Model: "m", Text: "Sunset over the sea, a boat. Закат над морем, лодка."})
	if err := ix.Save(); err != nil {
		t.Fatal(err)
	}
	ix = Open(cache, root)
	if todo, _, _ := ix.Pending(); len(todo) != 0 || ix.Len() != 2 {
		t.Fatal("kept:", todo, ix.Len())
	}
	h, all := ix.Search("кот на диване", "")
	if !all || len(h) != 1 || h[0].Rel != "a.jpg" {
		t.Fatal(h, all)
	}
	if h, _ := ix.Search("закат море", ""); len(h) != 1 || h[0].Rel != "trip/b.png" {
		t.Fatal("words begun:", h)
	}
	if h, all := ix.Search("grey cat beach", ""); all || len(h) != 1 {
		t.Fatal("most words:", h, all)
	}
	if h, all := ix.Search("закаты моря", ""); !all || len(h) != 1 {
		t.Fatal("another form of the word:", h)
	}
	if !Matches("котом", "кот") || Matches("которым", "кот") || !Matches("космический", "косм") {
		t.Fatal("Matches")
	}
	if Stem("кот") != "кот" || Stem("космос") != "косм" || Stem("звёзды") != "звёз" {
		t.Fatal(Stem("космос"))
	}
	if h, _ := ix.Search("sunset", "trip"); len(h) != 1 {
		t.Fatal("below a folder")
	}
	if h, _ := ix.Search("sunset", "other"); len(h) != 0 {
		t.Fatal("other folder")
	}
	os.Remove(filepath.Join(root, "a.jpg"))
	ix.Pending()
	if ix.Len() != 1 {
		t.Fatal("a gone picture kept")
	}
}
