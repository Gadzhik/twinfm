package platform

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestShellCommand(t *testing.T) {
	dir := t.TempDir()
	out, err := ShellCommand(context.Background(), dir, "echo hello").Output()
	if err != nil || strings.TrimSpace(string(out)) != "hello" {
		t.Fatalf("%q %v", out, err)
	}
	// cancelling stops the children too: the grandchild must not write
	flag := filepath.Join(dir, "late")
	line := "sh -c 'sleep 1; touch late' ; true"
	if runtime.GOOS == "windows" {
		// powershell is a child of cmd.exe and writes the file itself:
		// killing only cmd.exe would leave it running
		line = `powershell -NoProfile -Command "Start-Sleep -Milliseconds 1500; Set-Content late x"`
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := ShellCommand(ctx, dir, line)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	cancel()
	cmd.Wait()
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(flag); err == nil {
		t.Fatal("a child outlived the cancel")
	}
}
