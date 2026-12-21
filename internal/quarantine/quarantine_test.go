package quarantine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestAddRestore(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "q")}
	dir := t.TempDir()
	p := filepath.Join(dir, "payload.sh")
	data := []byte("#!/bin/sh\necho pretend-malware\n")
	os.WriteFile(p, data, 0o755)
	mod := time.Date(2025, 5, 6, 7, 8, 9, 0, time.UTC)
	os.Chtimes(p, mod, mod)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	e, err := s.Add(p, "found by the indicator search", now)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if e.SHA256 != hex.EncodeToString(sum[:]) || e.Original != p || e.Name != "payload.sh" {
		t.Errorf("%+v", e)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Error("the original is still there")
	}
	// the zip holds no readable copy of the bytes
	z, _ := os.ReadFile(s.ZipPath(e.ID))
	if containsBytes(z, []byte("pretend-malware")) {
		t.Error("the zip is not encrypted")
	}
	// libarchive opens it with the usual password: an independent reader
	if bsdtar, err := exec.LookPath("bsdtar"); err == nil {
		out, err := exec.Command(bsdtar, "-x", "-O", "--passphrase", Password, "-f", s.ZipPath(e.ID)).Output()
		if err != nil || string(out) != string(data) {
			t.Errorf("bsdtar: %v %q", err, out)
		}
	}
	list, _ := s.List()
	if len(list) != 1 || list[0].ID != e.ID || list[0].Reason != "found by the indicator search" {
		t.Errorf("%+v", list)
	}
	// not over another file
	os.WriteFile(p, []byte("new"), 0o644)
	if _, err := s.Restore(e.ID, ""); !errors.Is(err, ErrExists) {
		t.Errorf("over a file: %v", err)
	}
	os.Remove(p)
	got, err := s.Restore(e.ID, "")
	if err != nil || got != p {
		t.Fatal(got, err)
	}
	b, _ := os.ReadFile(p)
	info, _ := os.Stat(p)
	if string(b) != string(data) || !info.ModTime().Equal(mod) || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o755) {
		t.Errorf("restored %q %v %v", b, info.ModTime(), info.Mode())
	}
	if list, _ := s.List(); len(list) != 0 {
		t.Errorf("still listed: %+v", list)
	}
}

func TestDeleteAndRefuse(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	dir := t.TempDir()
	if _, err := s.Add(dir, "", time.Now()); err == nil {
		t.Error("a folder quarantined")
	}
	p := filepath.Join(dir, "x.bin")
	os.WriteFile(p, []byte{1, 2, 3}, 0o644)
	e, err := s.Add(p, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.ZipPath(e.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Error("zip left")
	}
	if _, err := s.Restore(e.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("%v", err)
	}
}

func TestOriginalKeptOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("read-only folder")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "x.bin")
	os.WriteFile(p, []byte("keep me"), 0o644)
	os.Chmod(dir, 0o555) // the original cannot be removed
	defer os.Chmod(dir, 0o755)
	s := Store{Dir: t.TempDir()}
	if _, err := s.Add(p, "", time.Now()); err == nil {
		t.Fatal("quarantined a file that could not be removed")
	}
	if b, _ := os.ReadFile(p); string(b) != "keep me" {
		t.Error("original lost")
	}
	if list, _ := s.List(); len(list) != 0 {
		t.Errorf("half an entry: %+v", list)
	}
	if es, _ := os.ReadDir(s.Dir); len(es) != 0 {
		t.Errorf("files left: %v", es)
	}
}

func containsBytes(b, sub []byte) bool {
	for i := 0; i+len(sub) <= len(b); i++ {
		if string(b[i:i+len(sub)]) == string(sub) {
			return true
		}
	}
	return false
}
