package ui

import "testing"

func TestFuzzyScore(t *testing.T) {
	if fuzzyScore("cpo", "Files › Copy to other panel") < 0 {
		t.Error("cpo should match")
	}
	if fuzzyScore("xyz", "Copy") >= 0 {
		t.Error("xyz matched Copy")
	}
	// word starts beat scattered letters
	if fuzzyScore("nt", "New tab") <= fuzzyScore("nt", "Find in content") {
		t.Error("word starts not preferred")
	}
	if fuzzyScore("new tab", "Tabs › New tab") < 0 {
		t.Error("spaces in the query")
	}
	// the best place of the first letter counts, not the first one
	if fuzzyScore("dup", "Commands: Find duplicates…") <= fuzzyScore("dup", "Files: Open with default app") {
		t.Error("dup: duplicates should rank above default app")
	}
	if fuzzyScore(" ", "Copy") != 0 || fuzzyScore("ДУБ", "Найти дубликаты") < 0 {
		t.Error("blank or Cyrillic query")
	}
}

func TestDirScore(t *testing.T) {
	aur := dirScore("proj aur", "/home/a/Projects/aurora", 1)
	if aur < 1000 {
		t.Fatalf("zoxide-style match: %d", aur)
	}
	if dirScore("proj aur", "/home/a/aurora/Projects", 1) >= 0 {
		t.Error("words out of order matched")
	}
	if in := dirScore("proj", "/home/a/Projects/aurora", 1); in < 0 || in >= dirScore("proj", "/home/a/Projects", 1) {
		t.Error("folders inside a match rank below it")
	}
	// exact name > prefix > elsewhere; frecency breaks ties
	if dirScore("src", "/x/src", 0) <= dirScore("src", "/x/srcfoo", 0) || dirScore("src", "/x/srcfoo", 0) <= dirScore("src", "/x/mysrc", 0) {
		t.Error("name ranking")
	}
	if dirScore("src", "/a/src", 50) <= dirScore("src", "/b/src", 1) {
		t.Error("frecency ignored")
	}
	if dirScore("arr", "/home/a/Projects/aurora", 1) < 0 {
		t.Error("fuzzy fallback on the name")
	}
	if dirScore("qqq", "/home/a/Projects/aurora", 1) >= 0 {
		t.Error("unrelated query matched")
	}
}
