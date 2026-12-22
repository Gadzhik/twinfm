//go:build linux

package prochunt

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func copyFile(t *testing.T, src, dst string) {
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(out, in)
	out.Close()
}

func start(t *testing.T, cmd *exec.Cmd) int32 {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return int32(cmd.Process.Pid)
}

func findings(r *Result, pid int32) map[string]Finding {
	m := map[string]Finding{}
	for _, f := range r.Findings {
		if f.PID == pid {
			m[f.Kind] = f
		}
	}
	return m
}

// Real processes made to show each sign; the scan finds them, and only them.
func TestSigns(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep")
	}
	sleep, _ = filepath.EvalSymlinks(sleep)
	// a program deleted after it started, run from a temporary folder
	dir, err := os.MkdirTemp("/tmp", "prochunt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	gone := filepath.Join(dir, "updater")
	copyFile(t, sleep, gone)
	delPID := start(t, exec.Command(gone, "30"))
	time.Sleep(100 * time.Millisecond)
	os.Remove(gone)
	// a program running from memory
	fd, err := unix.MemfdCreate("payload", 0)
	if err != nil {
		t.Fatal(err)
	}
	mf := os.NewFile(uintptr(fd), "memfd")
	in, _ := os.ReadFile(sleep)
	mf.Write(in)
	mc := exec.Command("/proc/self/fd/3", "30")
	mc.ExtraFiles = []*os.File{mf}
	memPID := start(t, mc)
	mf.Close()
	// a program dressed as a kernel thread
	kc := exec.Command(sleep, "30")
	kc.Args[0] = "[kworker/0:2]"
	kwPID := start(t, kc)
	// libraries forced in
	lib := "/usr/lib/libm.so.6"
	if _, err := os.Stat(lib); err != nil {
		lib = ""
	}
	var prePID, tmpPrePID int32
	tmpLib := filepath.Join(dir, "libhook.so")
	if lib != "" {
		pc := exec.Command(sleep, "30")
		pc.Env = append(os.Environ(), "LD_PRELOAD="+lib)
		prePID = start(t, pc)
		copyFile(t, lib, tmpLib)
		tc := exec.Command(sleep, "30")
		tc.Env = append(os.Environ(), "LD_PRELOAD="+tmpLib)
		tmpPrePID = start(t, tc)
	}
	// a shell whose input and output are a TCP connection
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			defer c.Close()
			time.Sleep(30 * time.Second)
		}
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cf, _ := conn.(*net.TCPConn).File()
	conn.Close()
	sh := exec.Command("sh", "-c", "sleep 30; true")
	sh.Stdin, sh.Stdout = cf, cf
	shPID := start(t, sh)
	cf.Close()
	// a plain one: nothing to say
	plainPID := start(t, exec.Command(sleep, "30"))
	time.Sleep(300 * time.Millisecond)

	r, err := Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !r.HiddenDone || len(r.Hidden) != 0 {
		t.Errorf("hidden %v", r.Hidden)
	}
	check := func(pid int32, kind string, st Status, detail string) {
		t.Helper()
		f, ok := findings(r, pid)[kind]
		if !ok || f.Status != st || !strings.Contains(fmt.Sprintf(f.Detail, f.Args...), detail) {
			t.Errorf("pid %d %s: %+v (all: %v)", pid, kind, f, findings(r, pid))
		}
		if !slices.Contains(Texts, f.Kind) || !slices.Contains(Texts, f.Detail) {
			t.Errorf("%q / %q not in Texts", f.Kind, f.Detail)
		}
	}
	check(delPID, "Program file deleted", Bad, gone)
	check(delPID, "Runs from a temporary folder", Warn, gone)
	check(memPID, "Runs from memory", Warn, "/memfd:payload")
	check(kwPID, "Pretends to be a kernel thread", Bad, "[kworker/0:2]")
	if prePID != 0 {
		if _, err := exec.LookPath("pacman"); err == nil {
			check(prePID, "Libraries forced in from installed packages", Info, lib)
		}
		check(tmpPrePID, "Libraries forced in (LD_PRELOAD)", Warn, tmpLib)
		check(tmpPrePID, "Library from a temporary folder", Warn, tmpLib)
	}
	check(shPID, "Shell wired to the network", Bad, ln.Addr().String())
	if m := findings(r, plainPID); len(m) != 0 {
		t.Errorf("plain sleep: %v", m)
	}
	if r.Scanned < 6 {
		t.Errorf("scanned %d", r.Scanned)
	}
}

func TestHexAddr(t *testing.T) {
	for in, want := range map[string]string{
		"0100007F:1F90":                         "127.0.0.1:8080",
		"0202000A:0016":                         "10.0.2.2:22",
		"00000000000000000000000001000000:01BB": "[::1]:443",
		"0000000000000000FFFF00000100007F:0050": "127.0.0.1:80",
	} {
		if got := hexAddr(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// The hidden-process check sees nothing on a system without a rootkit,
// and it notices a process missing from a listing.
func TestHidden(t *testing.T) {
	ents, _ := os.ReadDir("/proc")
	listed := map[int32]bool{}
	for _, e := range ents {
		var n int32
		if _, err := fmt.Sscan(e.Name(), &n); err == nil {
			listed[n] = true
		}
	}
	self := int32(os.Getpid())
	if h := hidden(listed); len(h) != 0 {
		t.Errorf("%v", h)
	}
	_ = syscall.Getpid
	delete(listed, self)
	// this process is still in /proc's own listing on the second look,
	// so it is not reported: the second look is what spares races
	if h := hidden(listed); slices.Contains(h, self) {
		t.Errorf("%v", h)
	}
}

func TestLookalike(t *testing.T) {
	for in, want := range map[string]string{"scvhost.exe": "svchost.exe", "svhost.exe": "sihost.exe / svchost.exe", "lsasss.exe": "lsass.exe", "expl0rer.exe": "explorer.exe"} {
		if got, ok := lookalike(in); !ok || got != want {
			t.Errorf("%s: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"svchost.exe", "chrome.exe", "code.exe", "steam.exe"} {
		if got, ok := lookalike(in); ok {
			t.Errorf("%s looks like %s", in, got)
		}
	}
	root := `C:\Windows`
	for _, c := range []struct {
		name, exe string
		want      string
	}{
		{"svchost.exe", `C:\Windows\System32\svchost.exe`, ""},
		{"svchost.exe", `C:\Windows\SysWOW64\svchost.exe`, ""},
		{"explorer.exe", `C:\Windows\explorer.exe`, ""},
		{"svchost.exe", `C:\Users\me\AppData\Roaming\svchost.exe`, "Named like a Windows program"},
		{"scvhost.exe", `C:\Windows\System32\scvhost.exe`, "Named almost like a Windows program"},
		{"setup.exe", `C:\Users\me\AppData\Local\Temp\x\setup.exe`, "Runs from a temporary folder"},
		{"code.exe", `C:\Program Files\VS Code\code.exe`, ""},
	} {
		f, ok := winPlace(c.name, c.exe, root)
		if (c.want == "") == ok || ok && f.Kind != c.want {
			t.Errorf("%s %s: %v %+v", c.name, c.exe, ok, f)
		}
	}
}
