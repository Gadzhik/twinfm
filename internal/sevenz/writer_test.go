package sevenz

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bodgit/sevenzip"
)

func build(t *testing.T, password string) (string, map[string]string) {
	path := filepath.Join(t.TempDir(), "a.7z")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w, err := NewWriter(f, password)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"readme.txt":     "hello 7z",
		"dir/big.log":    strings.Repeat("line of a log that repeats\n", 20000),
		"dir/empty.txt":  "",
		"Привет мир.txt": "юникод",
	}
	mt := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	w.Mkdir("dir", 0o755, mt)
	w.Mkdir("dir/nothing", 0o700, mt)
	for _, n := range []string{"readme.txt", "dir/big.log", "dir/empty.txt", "Привет мир.txt"} {
		fw, err := w.Create(n, 0o640, mt)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(fw, files[n])
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return path, files
}

func check(t *testing.T, r *sevenzip.ReadCloser, files map[string]string) {
	t.Helper()
	seen := map[string]bool{}
	for _, f := range r.File {
		f.Name = strings.TrimSuffix(f.Name, "/")
		seen[f.Name] = true
		if f.Name == "dir" || f.Name == "dir/nothing" {
			if !f.Mode().IsDir() {
				t.Errorf("%s is not a folder: %v", f.Name, f.Mode())
			}
			continue
		}
		want, ok := files[f.Name]
		if !ok {
			t.Errorf("unexpected %q", f.Name)
			continue
		}
		if f.Mode().Perm() != 0o640 || !f.Modified.Equal(time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)) {
			t.Errorf("%s: %v %v", f.Name, f.Mode(), f.Modified)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(f.Name, err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil || string(b) != want {
			t.Errorf("%s: %d bytes %v", f.Name, len(b), err)
		}
	}
	if len(seen) != len(files)+2 {
		t.Errorf("entries %v", seen)
	}
}

func TestWrite(t *testing.T) {
	path, files := build(t, "")
	r, err := sevenzip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	check(t, r, files)
	if st, _ := os.Stat(path); st.Size() > 4000 {
		t.Errorf("not compressed: %d bytes", st.Size())
	}
}

func TestWriteEncrypted(t *testing.T) {
	path, files := build(t, "пароль")
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("hello 7z")) {
		t.Fatal("plain text in the archive")
	}
	// sevenzip spoils the IV of the instance that first computes a key
	// (see vfs.Archive.index7z): that one is thrown away
	warm, err := sevenzip.OpenReaderWithPassword(path, "пароль")
	if err != nil {
		t.Fatal(err)
	}
	rc, _ := warm.File[len(warm.File)-1].Open()
	rc.Read(make([]byte, 1))
	rc.Close()
	warm.Close()
	r, err := sevenzip.OpenReaderWithPassword(path, "пароль")
	if err != nil {
		t.Fatal(err)
	}
	check(t, r, files)
	r.Close()
	r, err = sevenzip.OpenReaderWithPassword(path, "wrong")
	if err != nil {
		return
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name == "readme.txt" {
			rc, err := f.Open()
			if err == nil {
				b, err := io.ReadAll(rc)
				if err == nil && string(b) == "hello 7z" {
					t.Error("a wrong password read the file")
				}
			}
		}
	}
}

func TestWriteEmpty(t *testing.T) {
	var b bytes.Buffer
	w, _ := NewWriter(&b, "")
	w.Mkdir("only", 0o755, time.Now())
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := sevenzip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.File) != 1 || !r.File[0].Mode().IsDir() {
		t.Fatalf("%+v", r.File)
	}
}

func TestNumber(t *testing.T) {
	for _, v := range []uint64{0, 1, 0x7f, 0x80, 0x3fff, 0x4000, 1 << 20, 1 << 40, 1<<63 + 5} {
		var b buf
		b.num(v)
		got, n := readNum(b.Bytes())
		if got != v || n != b.Len() {
			t.Errorf("%d: %d (%d of %d bytes)", v, got, n, b.Len())
		}
	}
}

// readNum is 7-Zip's reading of a number, for the test.
func readNum(p []byte) (uint64, int) {
	first := p[0]
	mask := byte(0x80)
	var v uint64
	for i := 0; i < 8; i++ {
		if first&mask == 0 {
			high := uint64(first) & (uint64(mask) - 1)
			v |= high << (8 * i)
			return v, i + 1
		}
		v |= uint64(p[1+i]) << (8 * i)
		mask >>= 1
	}
	return v, 9
}
