package carve

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pic() image.Image {
	m := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := range m.Pix {
		m.Pix[i] = byte(i * 7)
	}
	m.Set(1, 1, color.White)
	return m
}

func zipOf(t *testing.T, name, body string) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create(name)
	w.Write([]byte(body))
	zw.Close()
	return b.Bytes()
}

// A document of several parts (a .docx is a ZIP) is one archive, not one
// per file header in it; a ZIP stored inside it is still told.
func TestZipOfParts(t *testing.T) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, n := range []string{"[Content_Types].xml", "word/document.xml", "word/styles.xml"} {
		w, _ := zw.Create(n)
		w.Write([]byte("<x>made-up</x>"))
	}
	inner := zipOf(t, "in.txt", "inside")
	w, _ := zw.CreateHeader(&zip.FileHeader{Name: "word/embeddings/x.zip", Method: zip.Store})
	w.Write(inner)
	zw.Close()
	fs := ScanBytes(b.Bytes())
	var kinds []string
	for _, f := range fs {
		kinds = append(kinds, f.Kind)
	}
	if len(fs) != 2 || fs[0].Offset != 0 || fs[1].Offset == 0 {
		t.Fatalf("%q %+v", kinds, fs)
	}
}

// A zip hidden after a PNG: found, its end known, and copied out whole.
func TestPNGWithZip(t *testing.T) {
	var p bytes.Buffer
	png.Encode(&p, pic())
	z := zipOf(t, "secret.txt", "flag{appended}")
	data := append(append([]byte{}, p.Bytes()...), z...)
	dir := t.TempDir()
	src := filepath.Join(dir, "cat.png")
	os.WriteFile(src, data, 0o644)
	fs, err := Scan(src, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, f := range fs {
		kinds = append(kinds, f.Kind)
	}
	if len(fs) != 3 || fs[0].Kind != "PNG picture" || fs[0].End != int64(p.Len()) ||
		fs[1].Kind != "data after the end" || fs[1].Offset != int64(p.Len()) ||
		fs[2].Kind != "ZIP archive (also docx, xlsx, jar, apk)" || fs[2].Offset != int64(p.Len()) || fs[2].End != int64(len(data)) {
		t.Fatalf("%q %+v", kinds, fs)
	}
	out := filepath.Join(dir, "carved.zip")
	n, err := Extract(src, fs[2].Offset, fs[2].End, out)
	if err != nil || n != int64(len(z)) {
		t.Fatal(n, err)
	}
	if _, err := Extract(src, 0, 0, out); err == nil {
		t.Error("written over a file")
	}
	// an independent reader opens the carved archive
	if bsdtar, err := exec.LookPath("bsdtar"); err == nil {
		got, err := exec.Command(bsdtar, "-x", "-O", "-f", out).Output()
		if err != nil || string(got) != "flag{appended}" {
			t.Errorf("bsdtar: %v %q", err, got)
		}
	}
}

func TestJPEGAndGzip(t *testing.T) {
	var j bytes.Buffer
	jpeg.Encode(&j, pic(), nil)
	var g bytes.Buffer
	zw := gzip.NewWriter(&g)
	zw.Write([]byte(strings.Repeat("hidden ", 100)))
	zw.Close()
	data := append(append([]byte("junk before "), j.Bytes()...), g.Bytes()...)
	fs := ScanBytes(data)
	var got []string
	for _, f := range fs {
		got = append(got, f.Kind)
	}
	if len(fs) != 2 || fs[0].Kind != "JPEG picture" || fs[0].Offset != 12 || fs[0].End != int64(12+j.Len()) || fs[1].Kind != "gzip data" || fs[1].Offset != int64(12+j.Len()) {
		t.Errorf("%q %+v", got, fs)
	}
	// a real xz stream is found (made by the system's xz), its magic alone
	// in code is not
	if xz, err := exec.Command("sh", "-c", "printf hidden | xz -c").Output(); err == nil {
		if fs := ScanBytes(append([]byte("head "), xz...)); len(fs) != 1 || fs[0].Kind != "xz data" || fs[0].Offset != 5 {
			t.Errorf("xz: %+v", fs)
		}
	}
	if fs := ScanBytes([]byte("x\xFD7zXZ\x00 and more text here")); len(fs) != 0 {
		t.Errorf("%+v", fs)
	}
	// "MZ" and "PK" in plain text are not programs or archives
	if fs := ScanBytes([]byte("MZ is a word, PK\x03\x04 too short, BZh9 no")); len(fs) != 0 {
		t.Errorf("%+v", fs)
	}
}

func TestEntropy(t *testing.T) {
	rnd := make([]byte, 64<<10)
	rand.Read(rnd)
	d := append(make([]byte, 64<<10), rnd...)
	e := EntropyBytes(d, 2)
	if len(e) != 2 || e[0] != 0 || e[1] < 7.9 {
		t.Errorf("%v", e)
	}
	if e := EntropyBytes([]byte(strings.Repeat("ab", 1000)), 1); e[0] != 1 {
		t.Errorf("%v", e)
	}
}

// This test program: an ELF (or PE) at 0.
func TestSelf(t *testing.T) {
	self, _ := os.Executable()
	fs, err := Scan(self, 1<<20)
	if err != nil || len(fs) == 0 || fs[0].Offset != 0 || (fs[0].Kind != "ELF program" && fs[0].Kind != "Windows program (PE)") {
		t.Errorf("%+v %v", fs[:min(3, len(fs))], err)
	}
}
