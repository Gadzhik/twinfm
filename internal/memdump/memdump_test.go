package memdump

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"twinfm/internal/maldoc"
)

func lines(fs []maldoc.Finding) string {
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "%d %s | %s\n", f.Level, fmt.Sprintf(f.Text, f.Args...), f.Detail)
	}
	return b.String()
}

func expect(t *testing.T, fs []maldoc.Finding, want ...string) {
	t.Helper()
	all := lines(fs)
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Errorf("no %q in\n%s", w, all)
		}
	}
}

func TestParseLine(t *testing.T) {
	r, ok := parseLine("7f00a000-7f00c000 r-xp 00001000 fd:01 1234                       /opt/my app/lib x.so")
	if !ok || r.Start != 0x7f00a000 || r.Size() != 0x2000 || r.Offset != 0x1000 || r.Path != "/opt/my app/lib x.so" || !r.Exec() || r.Write() || r.Anonymous() {
		t.Errorf("%+v", r)
	}
	r, ok = parseLine("55d0-55e0 rw-p 00000000 00:00 0 ")
	if !ok || r.Path != "" || !r.Anonymous() {
		t.Errorf("%+v", r)
	}
	if _, ok := parseLine("garbage"); ok {
		t.Error("garbage")
	}
}

func TestLook(t *testing.T) {
	var regs []Region
	for _, l := range []string{
		"1000-2000 r-xp 00000000 fd:01 1 /usr/bin/x",
		"3000-5000 rwxp 00000000 00:00 0 ",
		"6000-7000 rwxp 00000000 00:00 0 [stack]",
		"8000-9000 r-xp 00000000 00:01 9 /memfd:payload (deleted)",
		"a000-b000 r-xp 00000000 00:00 0 [vdso]",
	} {
		r, _ := parseLine(l)
		regs = append(regs, r)
	}
	expect(t, Look(regs), "2 the stack can run code", "1 runs code from a file that exists only in memory (/memfd:payload)",
		"1 executable memory not loaded from a file: 1 regions, 8 KB", "1 memory that can be both written and run: 1 regions")
}

// The target is built here; it lets any process of this user read it
// (PR_SET_PTRACER_ANY), puts the start of its own program into new
// executable memory, and keeps a token-shaped secret and an address made
// while running. It does nothing else and is stopped by the test.
const target = `#define _GNU_SOURCE
#include <sys/prctl.h>
#include <sys/mman.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
int main(void) {
	prctl(PR_SET_PTRACER, PR_SET_PTRACER_ANY, 0, 0, 0);
	char hdr[4096];
	int fd = open("/proc/self/exe", O_RDONLY);
	if (fd < 0 || read(fd, hdr, sizeof hdr) != sizeof hdr) return 1;
	close(fd);
	void *m = mmap(0, 8192, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	memcpy(m, hdr, sizeof hdr);
	const char *al = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";
	char *tok = malloc(64);
	strcpy(tok, "gh"); strcat(tok, "p_");
	unsigned s = 12345;
	for (int i = 0; i < 36; i++) { s = s * 1103515245u + 12345u; tok[4 + i] = al[(s >> 16) % 62]; }
	tok[40] = 0;
	char *u = malloc(64);
	strcpy(u, "http:"); strcat(u, "//192.0.2.1/stage2");
	printf("ready %p %s %s\n", m, tok + 40, u + 64 - 64 + 18);
	fflush(stdout);
	sleep(60);
	return tok[0] + u[0];
}
`

func TestDumpAndAnalyze(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux")
	}
	gcc, err := exec.LookPath("gcc")
	if err != nil || Gcore() == "" {
		t.Skip("no gcc or gcore")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "t.c"), []byte(target), 0o644)
	bin := filepath.Join(dir, "target")
	if b, err := exec.Command(gcc, "-O0", "-o", bin, filepath.Join(dir, "t.c")).CombinedOutput(); err != nil {
		t.Skipf("%v %s", err, b)
	}
	cmd := exec.Command(bin)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	ready := make(chan bool, 1)
	var addr string
	go func() {
		l, err := bufio.NewReader(out).ReadString('\n')
		if f := strings.Fields(l); len(f) > 1 {
			addr = strings.TrimPrefix(f[1], "0x")
		}
		ready <- err == nil
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("target did not start")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("target did not start")
	}
	pid := cmd.Process.Pid
	regs, err := Regions(pid)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, Look(regs), "executable memory not loaded from a file: 1 regions, 8 KB", "memory that can be both written and run: 1 regions")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	core, err := Dump(ctx, pid, "tar/get", dir)
	var nr *ErrNoRight
	if errors.As(err, &nr) {
		t.Skipf("the system does not allow it here: %s", nr.Out)
	}
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(core) != fmt.Sprintf("tar_get-%d-memory.%d", pid, pid) {
		t.Error(core)
	}
	if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err != nil {
		t.Error("the target ended")
	}
	r, segs, err := Analyze(core)
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) == 0 {
		t.Fatal("no segments")
	}
	expect(t, r.Findings, "2 a whole program (ELF) in executable memory not loaded from a file, at "+addr+":",
		"1 secrets in its memory: GitHub token (1)", "0 internet addresses in its data", "http://192.0.2.1/stage2")
	if strings.Contains(lines(r.Findings), "no NT_FILE") {
		t.Error("NT_FILE not read")
	}
	// a second dump does not overwrite the first
	core2, err := Dump(ctx, pid, "tar/get", dir)
	if err != nil || core2 == core {
		t.Error(core2, err)
	}
	if _, _, err := Analyze(bin); err == nil {
		t.Error("a program read as a core")
	}
}

func TestNoProcess(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux")
	}
	if _, err := Regions(1 << 30); err == nil {
		t.Error("no error")
	}
}

func TestTexts(t *testing.T) {
	known := map[string]bool{}
	for _, s := range Texts {
		known[s] = true
	}
	var regs []Region
	for _, l := range []string{"3000-5000 rwxp 00000000 00:00 0 ", "6000-7000 rwxp 00000000 00:00 0 [stack]", "7000-8000 rwxp 00000000 00:00 0 [heap]",
		"8000-9000 r-xp 00000000 00:01 9 /memfd:x (deleted)", "9000-a000 r-xp 00000000 00:01 9 /tmp/a.so (deleted)"} {
		r, _ := parseLine(l)
		regs = append(regs, r)
	}
	for _, f := range Look(regs) {
		if !known[f.Text] {
			t.Errorf("%q not in Texts", f.Text)
		}
	}
}
