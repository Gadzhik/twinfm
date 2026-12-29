package ftindex

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func put(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rels(hs []Hit) []string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Rel)
	}
	return out
}

func TestIndex(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(root, "notes", "trip.md"), "Поездка в Сочи: билеты куплены, отель «Морской». Ещё взять зонт.")
	put(t, filepath.Join(root, "notes", "work.txt"), "Отчёт за квартал: выручка выросла. Отчет отправлен Ивану.")
	put(t, filepath.Join(root, "code", "main.go"), "func parseConfig() error { return nil } // config_loader")
	put(t, filepath.Join(root, ".git", "x.txt"), "отчёт")
	put(t, filepath.Join(root, "node_modules", "y.txt"), "отчёт")
	put(t, filepath.Join(root, "photo.jpg"), "отчёт")
	ix := Open(cache, root)
	var total int
	if err := ix.Update(context.Background(), nil, func(d, n int) { total = n }); err != nil {
		t.Fatal(err)
	}
	if ix.Len() != 3 || total != 3 {
		t.Fatal(ix.Len(), total)
	}
	s := func(q, sub string) []string { return rels(ix.Search(Parse(q), sub, 0)) }
	if got := s("отчет", ""); len(got) != 1 || got[0] != "notes/work.txt" {
		t.Fatal("ё folded, skipped folders:", got)
	}
	if got := s("Отч выруч", ""); len(got) != 1 {
		t.Fatal("starts of words:", got)
	}
	if got := s("отчёт -ивану", ""); len(got) != 0 {
		t.Fatal("excluded:", got)
	}
	if got := s("config_loader", ""); len(got) != 1 || got[0] != "code/main.go" {
		t.Fatal("a name in code:", got)
	}
	if got := s("trip", ""); len(got) != 1 {
		t.Fatal("the file's name is searched too:", got)
	}
	if got := s("отчет", "code"); len(got) != 0 {
		t.Fatal("below a folder:", got)
	}
	if got := s("отчет", "NOTES"); (runtime.GOOS == "windows") != (len(got) == 1) {
		t.Fatal("a folder opened in other letters' case (Windows: the same one):", got)
	}
	q := Parse(`"билеты куплены" сочи`)
	if len(q.Phrases) != 1 || len(q.Words) != 1 {
		t.Fatalf("%+v", q)
	}
	if got := ix.Search(q, "", 0); len(got) != 1 {
		t.Fatal("phrase candidates:", got)
	}
	text, _ := os.ReadFile(filepath.Join(root, "notes", "trip.md"))
	if sn, ok := Snippet(string(text), q, 40); !ok || sn[:len("Поездка")] != "Поездка" && sn[:3] != "…" {
		t.Fatal(sn, ok)
	}
	if _, ok := Snippet(string(text), Parse(`"куплены билеты"`), 40); ok {
		t.Fatal("words in another order taken for the phrase")
	}
	// kept and read back; only the changed file read again; a deleted one forgotten
	if err := ix.Save(); err != nil {
		t.Fatal(err)
	}
	ix = Open(cache, root)
	if ix.Len() != 3 || len(rels(ix.Search(Parse("зонт"), "", 0))) != 1 {
		t.Fatal("not read back")
	}
	later := time.Now().Add(time.Minute)
	put(t, filepath.Join(root, "notes", "trip.md"), "Поездка отменена.")
	os.Chtimes(filepath.Join(root, "notes", "trip.md"), later, later)
	os.Remove(filepath.Join(root, "code", "main.go"))
	ix.Update(context.Background(), nil, func(d, n int) { total = n })
	if total != 1 || ix.Len() != 2 {
		t.Fatal("update:", total, ix.Len())
	}
	if len(s("зонт", "")) != 0 || len(s("отменена", "")) != 1 || len(s("config_loader", "")) != 0 {
		t.Fatal("changed / deleted")
	}
	for _, w := range ix.Words {
		if w == "zонт" || w == "config_loader" {
			t.Fatal("a word of no file kept:", w)
		}
	}
}
