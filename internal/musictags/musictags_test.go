package musictags

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func copyFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), name)
	os.WriteFile(p, b, 0o640)
	return p
}

func TestWriteRead(t *testing.T) {
	want := Tags{Title: "Песня № 1", Artist: "Группа", Album: "Альбом", AlbumArtist: "Разные", Year: "1999", Track: "7", Genre: "Rock"}
	for _, ext := range []string{"mp3", "flac", "ogg", "opus", "m4a"} {
		t.Run(ext, func(t *testing.T) {
			if ext != "mp3" && ext != "flac" {
				if _, err := exec.LookPath("ffmpeg"); err != nil {
					t.Skip("no ffmpeg")
				}
			}
			p := copyFixture(t, "a."+ext)
			orig, _ := os.ReadFile(p)
			if err := Write(context.Background(), p, want); err != nil {
				t.Fatal(err)
			}
			got, err := Read(p)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %v", got)
			}
			// change one, remove one, keep the rest
			if err := Write(context.Background(), p, Tags{Title: "Другая", Genre: ""}); err != nil {
				t.Fatal(err)
			}
			got, _ = Read(p)
			if got[Title] != "Другая" || got[Genre] != "" || got[Artist] != "Группа" || got[Track] != "7" {
				t.Errorf("after the change: %v", got)
			}
			if st, _ := os.Stat(p); runtime.GOOS != "windows" && st.Mode().Perm() != 0o640 { // Windows keeps no such bits
				t.Errorf("mode %v", st.Mode())
			}
			if es, _ := os.ReadDir(filepath.Dir(p)); len(es) != 1 {
				t.Errorf("left %d files", len(es))
			}
			if ext == "flac" {
				// the sound itself is untouched: the frames after the metadata are the same
				now, _ := os.ReadFile(p)
				if !bytes.HasSuffix(now, orig[len(orig)-4000:]) {
					t.Error("frames changed")
				}
			}
		})
	}
}

func TestBadValues(t *testing.T) {
	p := copyFixture(t, "a.mp3")
	if err := Write(context.Background(), p, Tags{Track: "seven"}); err == nil {
		t.Error("track")
	}
	if err := Write(context.Background(), p, Tags{"mood": "x"}); err == nil {
		t.Error("unknown field")
	}
}

func TestNameParse(t *testing.T) {
	tg := Tags{Artist: "AC/DC", Title: "T.N.T.", Track: "3"}
	n, miss := Name("[track] [artist] - [title]", tg)
	if n != "03 AC_DC - T.N.T." || len(miss) != 0 {
		t.Error(n, miss)
	}
	if _, miss := Name("[album] - [title]", tg); len(miss) != 1 || miss[0] != Album {
		t.Error(miss)
	}
	got, ok := Parse("[track] [artist] - [title]", "03 Queen - Bohemian Rhapsody")
	if !ok || !reflect.DeepEqual(got, Tags{Track: "3", Artist: "Queen", Title: "Bohemian Rhapsody"}) {
		t.Error(got, ok)
	}
	got, ok = Parse("[artist] - [album] - [title]", "A - B - C - D")
	if !ok || got[Artist] != "A" || got[Title] != "C - D" {
		t.Error("lazy fields:", got, ok)
	}
	if _, ok := Parse("[track]. [title]", "Intro"); ok {
		t.Error("no track in it")
	}
	if CheckPattern("[artist] - [titel]") == nil || CheckPattern("plain") == nil || CheckPattern("[year] [title]") != nil {
		t.Error("CheckPattern")
	}
}
