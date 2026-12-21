package binfo

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const csrc = `#include <stdio.h>
#include <string.h>
int main(int argc, char **argv) {
	char buf[64];
	strcpy(buf, argc > 1 ? argv[1] : "x");
	printf("%s\n", buf);
	return 0;
}
`

func build(t *testing.T, cc string, out string, args ...string) string {
	t.Helper()
	bin, err := exec.LookPath(cc)
	if err != nil {
		t.Skip(cc + " missing")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "m.c")
	os.WriteFile(src, []byte(csrc), 0o644)
	o := filepath.Join(dir, out)
	if b, err := exec.Command(bin, append(args, "-o", o, src)...).CombinedOutput(); err != nil {
		t.Skipf("%s: %v %s", cc, err, b)
	}
	return o
}

func TestELFHardened(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("gcc for ELF")
	}
	p := build(t, "gcc", "hard", "-O2", "-fstack-protector-strong", "-D_FORTIFY_SOURCE=2", "-fPIE", "-pie", "-Wl,-z,relro,-z,now", "-Wl,-z,noexecstack")
	r, err := Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	if r.Format != "ELF" || r.Kind != KindPIE || r.PIE != Yes || r.NX != Yes || r.RELRO != "full" || r.Canary != Yes || r.Fortify != Yes || len(r.WX) != 0 || r.Stripped || !slices.Contains(r.Libraries, "libc.so.6") {
		t.Errorf("%+v", *r)
	}
	// readelf agrees on BIND_NOW
	if out, err := exec.Command("readelf", "-dW", p).Output(); err == nil && !strings.Contains(string(out), "NOW") {
		t.Errorf("readelf: no BIND_NOW\n%s", out)
	}
}

func TestELFWeak(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("gcc for ELF")
	}
	p := build(t, "gcc", "weak", "-O0", "-fno-stack-protector", "-U_FORTIFY_SOURCE", "-no-pie", "-z", "execstack", "-Wl,-z,norelro", "-s")
	r, err := Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != KindExec || r.PIE != No || r.NX != No || r.RELRO != "none" || r.Canary != No || r.Fortify != No || !r.Stripped {
		t.Errorf("%+v", *r)
	}
	if out, err := exec.Command("readelf", "-lW", p).Output(); err == nil && !strings.Contains(string(out), "RWE") {
		t.Errorf("readelf: stack not RWE\n%s", out)
	}
}

func TestPE(t *testing.T) {
	cc := "x86_64-w64-mingw32-gcc"
	on := build(t, cc, "on.exe", "-O2")
	off := build(t, cc, "off.exe", "-O2", "-Wl,--disable-dynamicbase,--disable-nxcompat,--disable-high-entropy-va")
	r, err := Inspect(on)
	if err != nil {
		t.Fatal(err)
	}
	// what objdump says of the same file
	want := Yes
	if out, err := exec.Command("x86_64-w64-mingw32-objdump", "-p", on).Output(); err == nil && !strings.Contains(string(out), "NX_COMPAT") {
		want = No
	}
	if r.Format != "PE" || r.Bits != 64 || r.Arch != "x86-64" || r.Kind != KindExec || r.Subsystem != "console" || r.NX != want || r.PIE != want || r.HighASLR != want || r.Signed || !slices.Contains(r.Libraries, "KERNEL32.dll") {
		t.Errorf("on: %+v (objdump NX %v)", *r, want)
	}
	r, _ = Inspect(off)
	if r.NX != No || r.PIE != No || r.HighASLR != No {
		t.Errorf("off: %+v", *r)
	}
}

// This test program is a Go build: its version is read.
func TestGo(t *testing.T) {
	self, _ := os.Executable()
	r, err := Inspect(self)
	if err != nil {
		t.Fatal(err)
	}
	if r.Go != runtime.Version() || r.Canary != Unknown {
		t.Errorf("%+v, want %s", *r, runtime.Version())
	}
}

func TestNotProgram(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	os.WriteFile(p, []byte("hello, world"), 0o644)
	if _, err := Inspect(p); !errors.Is(err, ErrNotProgram) {
		t.Errorf("%v", err)
	}
	os.WriteFile(p, []byte("MZ but not really a program, just text"), 0o644)
	if _, err := Inspect(p); err == nil {
		t.Error("a broken MZ read")
	}
}

func TestEntropy(t *testing.T) {
	b := make([]byte, 1<<16)
	for i := range b {
		b[i] = byte(i * 7)
	}
	if e := entropy(strings.NewReader(string(b))); e < 7.9 {
		t.Errorf("uniform: %f", e)
	}
	if e := entropy(strings.NewReader(strings.Repeat("ab", 5000))); e < 0.99 || e > 1.01 {
		t.Errorf("two letters: %f", e)
	}
}
