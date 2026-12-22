package ui

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/widget"

	"twinfm/internal/memdump"
)

// a target that lets this user read it and waits; never does anything else
const memTarget = `#define _GNU_SOURCE
#include <sys/prctl.h>
#include <sys/mman.h>
#include <stdio.h>
#include <unistd.h>
int main(void) {
	prctl(PR_SET_PTRACER, PR_SET_PTRACER_ANY, 0, 0, 0);
	void *m = mmap(0, 4096, PROT_READ | PROT_WRITE | PROT_EXEC, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	printf("ready %p\n", m);
	fflush(stdout);
	sleep(60);
	return 0;
}
`

func TestMemoryView(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux")
	}
	gcc, err := exec.LookPath("gcc")
	if err != nil || memdump.Gcore() == "" {
		t.Skip("no gcc or gcore")
	}
	src := filepath.Join(t.TempDir(), "t.c")
	os.WriteFile(src, []byte(memTarget), 0o644)
	bin := filepath.Join(t.TempDir(), "memtarget")
	if b, err := exec.Command(gcc, "-o", bin, src).CombinedOutput(); err != nil {
		t.Skipf("%v %s", err, b)
	}
	cmd := exec.Command(bin)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	app := duApp(t, dir)
	pid := cmd.Process.Pid
	uiDoWait(func() { app.memoryDoc(app.panels[1], pid, "memtarget", dir) })
	rows := func() string {
		var s []string
		uiDoWait(func() {
			l := app.panels[1].doc.owner.(*docList)
			for i := 0; i < l.Length(); i++ {
				o := l.CreateItem()
				l.UpdateItem(i, o)
				s = append(s, o.(*widget.Label).Text)
			}
		})
		return strings.Join(s, "\n")
	}
	all := rows()
	for _, w := range []string{"!  executable memory not loaded from a file: 1 regions, 4 KB", "!  memory that can be both written and run: 1 regions", "memtarget", "(its own memory)"} {
		if !strings.Contains(all, w) {
			t.Errorf("no %q in\n%s", w, all)
		}
	}
	if !strings.Contains(docText(app), "Memory — memtarget ("+strconv.Itoa(pid)+")") {
		t.Error(docText(app))
	}
	uiDoWait(func() { app.panels[1].doc.onRune('d') })
	waitFor(t, func() bool { return strings.Contains(overlayText(app), "Write the memory of memtarget") })
	tapButton(t, app, "Dump")
	core := filepath.Join(dir, "memtarget-"+strconv.Itoa(pid)+"-memory."+strconv.Itoa(pid))
	deadline := time.Now().Add(60 * time.Second)
	for {
		if fi, err := os.Stat(core); err == nil {
			if fi.Mode().Perm() != 0o600 {
				t.Fatal(fi.Mode())
			}
			if fi.Size() > 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no dump; " + overlayText(app))
		}
		time.Sleep(100 * time.Millisecond)
	}
	// the dump's report opens in the other panel; the memory view stays
	waitFor(t, func() bool {
		d := app.panels[0].doc
		if d == nil {
			return false
		}
		_, isList := d.owner.(*docList)
		return isList && strings.Contains(docText(app), "Memory — memtarget")
	})
	var txt string
	uiDoWait(func() {
		l := app.panels[0].doc.owner.(*docList)
		for i := 0; i < l.Length(); i++ {
			o := l.CreateItem()
			l.UpdateItem(i, o)
			txt += o.(*widget.Label).Text + "\n"
		}
	})
	if !strings.Contains(txt, "Linux memory dump (core)") {
		t.Error(txt)
	}
}

func TestNoRightText(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	for scope, w := range map[int]string{1: "sudo sysctl kernel.yama.ptrace_scope=0", 2: "only root", 3: "nobody", -1: "another user"} {
		if s := noRightText(&memdump.ErrNoRight{Scope: scope}); !strings.Contains(s, w) {
			t.Error(scope, s)
		}
	}
}
