package zipcrypt

import (
	"archive/zip"
	"bytes"
	"errors"
	"hash/crc32"
	"io"
	"strings"
	"testing"
	"time"
)

func TestAESRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	big := strings.Repeat("TwinFM keeps secrets. ", 5000)
	for _, c := range []struct {
		name, data string
		method     uint16
	}{{"big.txt", big, zip.Deflate}, {"small.bin", "\x00\x01\x02", zip.Store}, {"empty", "", zip.Deflate}} {
		w, err := Create(zw, &zip.FileHeader{Name: c.name, Method: c.method, Modified: time.Now()}, "пароль")
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, c.data)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	plain, _ := zw.Create("plain.txt")
	io.WriteString(plain, "open")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(buf.Bytes(), []byte("TwinFM keeps")) {
		t.Fatal("plain text in the archive")
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"big.txt": big, "small.bin": "\x00\x01\x02", "empty": "", "plain.txt": "open"}
	for _, f := range zr.File {
		if Encrypted(f) != (f.Name != "plain.txt") {
			t.Errorf("%s encrypted %v", f.Name, Encrypted(f))
		}
		if f.Name != "plain.txt" {
			if ok, _ := Check(f, "wrong"); ok {
				t.Errorf("%s: a wrong password passed", f.Name)
			}
			if _, err := Open(f, "wrong"); !errors.Is(err, ErrPassword) {
				t.Errorf("%s: %v", f.Name, err)
			}
		}
		r, err := Open(f, "пароль")
		if err != nil {
			t.Fatal(f.Name, err)
		}
		b, err := io.ReadAll(r)
		if err != nil || string(b) != want[f.Name] {
			t.Errorf("%s: %d bytes, %v", f.Name, len(b), err)
		}
		if int(f.UncompressedSize64) != len(want[f.Name]) {
			t.Errorf("%s: size %d", f.Name, f.UncompressedSize64)
		}
	}

	// a changed byte in the data is noticed
	data := append([]byte(nil), buf.Bytes()...)
	f := zr.File[0]
	off, _ := f.DataOffset()
	data[off+40] ^= 1
	zr2, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	r, err := Open(zr2.File[0], "пароль")
	if err == nil {
		_, err = io.ReadAll(r)
	}
	if err == nil {
		t.Error("damaged data read without an error")
	}
}

// zipCryptoArchive makes a zip as `zip -e` does (traditional encryption).
func zipCryptoArchive(t *testing.T, name, data, password string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	crc := crc32.ChecksumIEEE([]byte(data))
	h := &zip.FileHeader{Name: name, Method: zip.Store, CRC32: crc, Flags: 1}
	h.CompressedSize64 = uint64(len(data) + 12)
	h.UncompressedSize64 = uint64(len(data))
	w, err := zw.CreateRaw(h)
	if err != nil {
		t.Fatal(err)
	}
	k := newZipKeys(password)
	head := []byte("0123456789a")
	head = append(head, byte(crc>>24))
	k.encrypt(head)
	body := []byte(data)
	k.encrypt(body)
	w.Write(head)
	w.Write(body)
	zw.Close()
	return buf.Bytes()
}

func TestZipCrypto(t *testing.T) {
	b := zipCryptoArchive(t, "secret.txt", "classic zip -e", "pw")
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	f := zr.File[0]
	if _, err := Open(f, "nope"); !errors.Is(err, ErrPassword) {
		// one wrong password in 256 passes the check; this one does not
		t.Errorf("wrong password: %v", err)
	}
	r, err := Open(f, "pw")
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil || string(got) != "classic zip -e" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestAESTime(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mt := time.Date(2024, 5, 1, 14, 30, 20, 0, time.UTC)
	w, _ := Create(zw, &zip.FileHeader{Name: "a", Method: zip.Deflate, Modified: mt}, "p")
	w.Close()
	zw.Close()
	zr, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if got := zr.File[0].Modified; !got.Equal(mt) {
		t.Errorf("modified %v", got)
	}
}
