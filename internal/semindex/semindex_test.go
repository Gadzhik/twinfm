package semindex

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
)

func fakeEmbed(calls *int) Embedder {
	return func(_ context.Context, texts []string) ([][]float32, error) {
		*calls += len(texts)
		out := make([][]float32, len(texts))
		for i, t := range texts {
			out[i] = aitest.Vector(t)
		}
		return out, nil
	}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIndex(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "notes", "zzz.txt"), "zzz zzz buzz fizz jazz")
	write(t, filepath.Join(root, "aaa.md"), "a banana and an apple")
	write(t, filepath.Join(root, "node_modules", "x.txt"), "zzzzzz")
	write(t, filepath.Join(root, "photo.jpg"), "\xff\xd8binary")
	// a docx: its text is read
	zf, _ := os.Create(filepath.Join(root, "letter.docx"))
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("word/document.xml")
	w.Write([]byte(`<w:document><w:p><w:r><w:t>quick quiz</w:t></w:r></w:p></w:document>`))
	zw.Close()
	zf.Close()

	calls := 0
	ix := Open(cache, root, "m")
	if err := ix.Update(context.Background(), fakeEmbed(&calls), nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if len(ix.Files) != 4 || ix.Files["node_modules/x.txt"] != nil {
		t.Fatalf("files %v", ix)
	}
	if len(ix.Files["photo.jpg"].Chunks) != 1 { // its name
		t.Error("photo")
	}
	hits := ix.Search(aitest.Vector("zzz"), 3)
	if hits[0].Rel != "notes/zzz.txt" || !strings.Contains(hits[0].Snippet, "buzz") {
		t.Fatalf("hits %+v", hits)
	}
	if hits := ix.Search(aitest.Vector("quiz quick"), 1); hits[0].Rel != "letter.docx" {
		t.Errorf("docx %+v", hits)
	}

	// kept on disk; only what changed is embedded again
	before := calls
	ix2 := Open(cache, root, "m")
	if len(ix2.Files) != 4 {
		t.Fatalf("reloaded %d", len(ix2.Files))
	}
	later := time.Now().Add(time.Minute)
	write(t, filepath.Join(root, "aaa.md"), "kiwi kiwi")
	os.Chtimes(filepath.Join(root, "aaa.md"), later, later)
	os.Remove(filepath.Join(root, "photo.jpg"))
	if err := ix2.Update(context.Background(), fakeEmbed(&calls), nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if calls-before != 1 || ix2.Files["photo.jpg"] != nil {
		t.Errorf("%d embedded again; photo %v", calls-before, ix2.Files["photo.jpg"])
	}
	// another model: another index
	if len(Open(cache, root, "other").Files) != 0 {
		t.Error("model mixed up")
	}
}

func TestChunks(t *testing.T) {
	c := Chunks("a/b.txt", strings.Repeat("я", ChunkSize*2+5))
	if len(c) != 3 || !strings.HasPrefix(c[2], "File: a/b.txt\n") {
		t.Fatalf("%d chunks", len(c))
	}
	if c := Chunks("x.bin", " "); len(c) != 1 || c[0] != "File: x.bin\n" {
		t.Errorf("%q", c)
	}
	if d, q := Prefixes("text-embedding-nomic-embed-text-v1.5"); d != "search_document: " || q != "search_query: " {
		t.Error("prefixes")
	}
}

// TestLive runs with a real embedding model: TWINFM_LIVE_LOCAL=<url>
// TWINFM_LIVE_EMBED=<model>.
func TestLive(t *testing.T) {
	base, model := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_EMBED")
	if base == "" || model == "" {
		t.Skip("TWINFM_LIVE_LOCAL / TWINFM_LIVE_EMBED not set")
	}
	root := t.TempDir()
	write(t, filepath.Join(root, "договор.txt"), "Договор аренды квартиры. Арендатор обязуется вносить плату до 5 числа каждого месяца.")
	write(t, filepath.Join(root, "trip.md"), "Our summer holiday in Italy: beaches, pasta and the Colosseum in Rome.")
	write(t, filepath.Join(root, "build.go"), "package main\n// compiles the project and runs the unit tests\nfunc main() {}")
	c := ai.NewLocal(ai.LocalConfig{URL: base, Model: model})
	doc, q := Prefixes(model)
	ix := Open(t.TempDir(), root, model)
	if err := ix.Update(context.Background(), c.Embed, nil, doc, nil); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{"оплата аренды жилья": "договор.txt", "vacation by the sea": "trip.md", "how to run tests": "build.go"} {
		v, err := c.Embed(context.Background(), []string{q + query})
		if err != nil {
			t.Fatal(err)
		}
		hits := ix.Search(v[0], 3)
		t.Logf("%q → %s %.2f, %s %.2f", query, hits[0].Rel, hits[0].Score, hits[1].Rel, hits[1].Score)
		if hits[0].Rel != want {
			t.Errorf("%q: %s, want %s", query, hits[0].Rel, want)
		}
	}
}

// TestLiveLanguages scores an embedding model on queries in another
// language than the file (Russian files, English queries, and back), as a
// Russian user's folders are: TWINFM_LIVE_LOCAL, TWINFM_LIVE_EMBED. The
// result line starts with "RESULT".
func TestLiveLanguages(t *testing.T) {
	base, model := os.Getenv("TWINFM_LIVE_LOCAL"), os.Getenv("TWINFM_LIVE_EMBED")
	if base == "" || model == "" {
		t.Skip("TWINFM_LIVE_LOCAL / TWINFM_LIVE_EMBED not set")
	}
	root := t.TempDir()
	files := map[string]string{
		"договор-аренды.txt": "Договор аренды квартиры № 17, г. Казань. Арендная плата 35 000 рублей в месяц вносится до 5 числа. Залог возвращается при выезде.",
		"поездка-сочи.md":    "Поездка в Сочи, июль: перелёт, отель у моря, канатная дорога на Розе Хутор, озеро Рица. Бюджет 85 000 руб.",
		"рецепт-борща.txt":   "Борщ: свёкла, капуста, картофель, морковь, лук. Варить бульон два часа, добавить томатную пасту и сметану.",
		"отчёт-продажи.csv":  "Месяц;Выручка;Клиенты\nЯнварь;1 200 000;340\nФевраль;1 350 000;362\nМарт;1 410 000;380",
		"invoice-acme.txt":   "Invoice 2026-114 from ACME Hosting: dedicated server, 12 months, total 1,440 EUR, due within 30 days.",
		"hiking-alps.md":     "Hiking in the Alps: mountain huts, glacier views, steep trails above Chamonix, packing list for three days.",
		"backup.sh":          "#!/bin/bash\n# copies the home folder to the external disk every night with rsync and keeps 7 days\nrsync -a --delete ~/ /mnt/backup/",
		"cv-anna.md":         "Anna Smith, software engineer: 6 years of Go and Kubernetes, led the payments team, English and German.",
	}
	for n, s := range files {
		write(t, filepath.Join(root, n), s)
	}
	c := ai.NewLocal(ai.LocalConfig{URL: base, Model: model})
	doc, q := Prefixes(model)
	ix := Open(t.TempDir(), root, model)
	if err := ix.Update(context.Background(), c.Embed, nil, doc, nil); err != nil {
		t.Fatal(err)
	}
	queries := map[string]string{
		"monthly apartment rent payment": "договор-аренды.txt",
		"seaside holiday trip":           "поездка-сочи.md",
		"how to cook beet soup":          "рецепт-борща.txt",
		"sales revenue by month":         "отчёт-продажи.csv",
		"счёт за аренду сервера":         "invoice-acme.txt",
		"поход в горы":                   "hiking-alps.md",
		"резервное копирование на диск":  "backup.sh",
		"резюме программиста":            "cv-anna.md",
	}
	good := 0
	for query, want := range queries {
		v, err := c.Embed(context.Background(), []string{q + query})
		if err != nil {
			t.Fatal(err)
		}
		hits := ix.Search(v[0], 2)
		ok := hits[0].Rel == want
		if ok {
			good++
		}
		t.Logf("%v %q → %s %.2f (next %s %.2f)", ok, query, hits[0].Rel, hits[0].Score, hits[1].Rel, hits[1].Score)
	}
	t.Logf("RESULT %s: %d of %d across languages", model, good, len(queries))
}

// Files with text come before those indexed by name only: 5000 photos
// left a contract after them out of the index, without a word.
func TestLimitCountsReadable(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "a-photos"), 0o755)
	for i := 0; i < MaxFiles+10; i++ {
		os.WriteFile(filepath.Join(root, "a-photos", fmt.Sprintf("IMG_%05d.jpg", i)), []byte{0xff, 0xd8}, 0o644)
	}
	os.WriteFile(filepath.Join(root, "z-contract.txt"), []byte("rent contract for the flat"), 0o644)
	calls := 0
	ix := Open(t.TempDir(), root, "m")
	if err := ix.Update(context.Background(), fakeEmbed(&calls), nil, "", nil); err != nil {
		t.Fatal(err)
	}
	// the contract first, the photos (by their names) fill the rest; ten
	// are left out, and that is said
	if _, ok := ix.Files["z-contract.txt"]; !ok || !ix.Capped() || len(ix.Files) != MaxFiles {
		t.Fatalf("contract indexed %v, capped %v, %d files", ok, ix.Capped(), len(ix.Files))
	}
	// more readable files than the limit: capped, and said so
	more := filepath.Join(root, "notes")
	os.MkdirAll(more, 0o755)
	for i := 0; i < MaxFiles; i++ {
		os.WriteFile(filepath.Join(more, fmt.Sprintf("n%05d.txt", i)), []byte("x"), 0o644)
	}
	if err := ix.Update(context.Background(), fakeEmbed(&calls), nil, "", nil); err != nil {
		t.Fatal(err)
	}
	photos := 0
	for rel := range ix.Files {
		if strings.HasSuffix(rel, ".jpg") {
			photos++
		}
	}
	if !ix.Capped() || len(ix.Files) != MaxFiles || photos != 0 {
		t.Errorf("capped %v, %d files, %d photos", ix.Capped(), len(ix.Files), photos)
	}
	// a small folder: nothing left out
	small := Open(t.TempDir(), more, "m")
	os.RemoveAll(filepath.Join(more, "n00000.txt"))
	if err := small.Update(context.Background(), fakeEmbed(&calls), nil, "", nil); err != nil || small.Capped() {
		t.Errorf("small folder capped %v %v", small.Capped(), err)
	}
}
