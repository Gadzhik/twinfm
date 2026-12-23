package malscan

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// a harmless file and signatures made for it here (no real malware, no
// test virus string)
func target(t *testing.T) (dir, bad string, data []byte) {
	dir = t.TempDir()
	data = []byte("harmless test payload TWINFM-TEST-" + "MARKER-1234\n")
	bad = filepath.Join(dir, "sub dir", "bad file.bin")
	os.MkdirAll(filepath.Dir(bad), 0o755)
	os.WriteFile(bad, data, 0o644)
	os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("clean\n"), 0o644)
	return
}

func TestClam(t *testing.T) {
	bin := ClamAV()
	if bin == "" {
		t.Skip("no clamscan")
	}
	dir, bad, data := target(t)
	db := filepath.Join(t.TempDir(), "test.hdb")
	sum := md5.Sum(data)
	os.WriteFile(db, []byte(fmt.Sprintf("%s:%d:TwinFM.Test.Hash\n", hex.EncodeToString(sum[:]), len(data))), 0o644)
	found, problems, n, err := Clam(context.Background(), bin, dir, db)
	if err != nil || len(found) != 1 || found[0].Path != bad || found[0].Name != "TwinFM.Test.Hash.UNOFFICIAL" || len(problems) != 0 || n != 2 {
		t.Fatalf("%v %+v %v %d", err, found, problems, n)
	}
	if _, _, _, err := Clam(context.Background(), bin, dir, t.TempDir()); !errors.Is(err, ErrNoDatabase) {
		t.Errorf("an empty database: %v", err)
	}
	if _, _, _, err := Clam(context.Background(), bin, dir, filepath.Join(t.TempDir(), "none")); !errors.Is(err, ErrNoDatabase) {
		t.Errorf("no database folder: %v", err)
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		os.Chmod(bad, 0)
		defer os.Chmod(bad, 0o644)
		found, problems, n, err = Clam(context.Background(), bin, dir, db)
		if err != nil || len(found) != 0 || len(problems) != 1 || !strings.Contains(problems[0], "bad file.bin: Access denied") || n != 1 {
			t.Errorf("unreadable: %v %+v %v %d", err, found, problems, n)
		}
	}
}

func TestYara(t *testing.T) {
	bin := YARA()
	if bin == "" {
		t.Skip("no yara")
	}
	dir, bad, _ := target(t)
	rules := t.TempDir()
	os.WriteFile(filepath.Join(rules, "a.yar"), []byte(`rule TestMarker { meta: description = "a \"test\" marker" author = "x" strings: $a = "TWINFM-TEST-MARKER" condition: $a }`), 0o644)
	os.MkdirAll(filepath.Join(rules, "more"), 0o755)
	os.WriteFile(filepath.Join(rules, "more", "b.yara"), []byte(`rule TestMarker { strings: $a = "payload" condition: $a }`), 0o644)
	os.WriteFile(filepath.Join(rules, "broken.yar"), []byte(`rule Broken { condition: nonsense_identifier }`), 0o644)
	os.WriteFile(filepath.Join(rules, "readme.txt"), []byte("not rules"), 0o644)
	files := RuleFiles(rules)
	if len(files) != 3 {
		t.Fatal(files)
	}
	found, problems, err := Yara(context.Background(), bin, dir, files)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "broken.yar") || !strings.Contains(problems[0], "nonsense_identifier") {
		t.Errorf("%q", problems)
	}
	want := []Finding{{"YARA", "TestMarker", bad, `a "test" marker (a.yar)`}, {"YARA", "TestMarker", bad, "b.yara"}}
	if fmt.Sprint(found) != fmt.Sprint(want) {
		t.Errorf("%+v\nwant %+v", found, want)
	}
	if found, _, _ := Yara(context.Background(), bin, filepath.Join(dir, "ok.txt"), files); len(found) != 0 {
		t.Errorf("%+v", found)
	}
}
