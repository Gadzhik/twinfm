package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"twinfm/internal/musictags"
)

func musicFixture(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "musictags", "testdata", "a.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	os.WriteFile(p, b, 0o644)
	return p
}

// Tags read from the names, an album set for all, then the files
// renamed by the same tags; a pattern that gives two files one name is
// refused before anything is written.
func TestMusicTags(t *testing.T) {
	dir := t.TempDir()
	musicFixture(t, dir, "01 Queen - One.mp3")
	musicFixture(t, dir, "02 Queen - Two.mp3")
	musicFixture(t, dir, "notes.mp3")
	a := duApp(t, dir)
	p := a.panels[0]
	uiDoWait(func() { p.reload() })
	waitLoaded(t, p)
	uiDoWait(func() {
		p.tab().sel = map[string]bool{"01 Queen - One.mp3": true, "02 Queen - Two.mp3": true, "notes.mp3": true}
	})
	var files []musicFile
	uiDoWait(func() { _, files, _ = a.musicFiles() })
	if len(files) != 3 {
		t.Fatal(files)
	}
	plans, err := planMusic(files, musictags.Tags{musictags.Album: "Live"}, tagsFromNames, defaultMusicPattern)
	if err != nil {
		t.Fatal(err)
	}
	if plans[0].set[musictags.Title] != "One" || plans[1].set[musictags.Track] != "2" || plans[2].note == "" || plans[2].set[musictags.Album] != "Live" {
		t.Fatalf("%+v", plans)
	}
	uiDoWait(func() { a.runMusic(p, files, plans) })
	waitFor(t, func() bool {
		tg, _ := musictags.Read(filepath.Join(dir, "02 Queen - Two.mp3"))
		return tg[musictags.Album] == "Live" && tg[musictags.Artist] == "Queen"
	})
	// rename by "[album] - [title]": notes.mp3 has no title, its name stays
	waitLoaded(t, p)
	uiDoWait(func() { _, files, _ = a.musicFiles() })
	plans, err = planMusic(files, nil, namesFromTags, "[album] - [title]")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planMusic(files, nil, namesFromTags, "[album] [artist]"); err == nil {
		t.Error("two files named Live Queen.mp3")
	}
	uiDoWait(func() { a.runMusic(p, files, plans) })
	waitFor(t, func() bool {
		_, e1 := os.Stat(filepath.Join(dir, "Live - One.mp3"))
		_, e2 := os.Stat(filepath.Join(dir, "Live - Two.mp3"))
		return e1 == nil && e2 == nil
	})
	if plans[2].newName != "" || plans[2].note == "" {
		t.Errorf("notes.mp3 has no title: its name is kept, %+v", plans[2])
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.mp3")); err != nil {
		t.Error(err)
	}
	// one file: "1 file tagged", not "1 files"
	waitLoaded(t, p)
	uiDoWait(func() { p.tab().sel = map[string]bool{"notes.mp3": true} })
	uiDoWait(func() { _, files, _ = a.musicFiles() })
	plans, err = planMusic(files, musictags.Tags{musictags.Genre: "Rock"}, namesKeep, defaultMusicPattern)
	if err != nil || len(plans) != 1 {
		t.Fatal(plans, err)
	}
	uiDoWait(func() { a.runMusic(p, files, plans) })
	waitFor(t, func() bool {
		s := ""
		uiDoWait(func() { s = p.status.Text })
		return strings.Contains(s, "Music tags: 1 file tagged, 0 renamed")
	})
}
