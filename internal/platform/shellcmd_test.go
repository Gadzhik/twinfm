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
	if runtime.GOOS == "windows" {
		return
	}
	// cancelling stops the children too: the grandchild must not write
	flag := filepath.Join(dir, "late")
	ctx, cancel := context.WithCancel(context.Background())
	cmd := ShellCommand(ctx, dir, "sh -c 'sleep 1; touch late' ; true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	cancel()
	cmd.Wait()
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(flag); err == nil {
		t.Fatal("a child outlived the cancel")
	}
}
