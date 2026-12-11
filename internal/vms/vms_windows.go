package vms

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"twinfm/internal/services"
)

const windows = true

func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func hyperVPresent() bool {
	_, err := os.Stat(filepath.Join(os.Getenv("SystemRoot"), "System32", "vmms.exe"))
	return err == nil
}

var elevated = services.Elevated

// ListHyperVElevated lists Hyper-V machines as administrator (Windows
// asks first).
func ListHyperVElevated(ctx context.Context) ([]VM, error) {
	f, err := os.CreateTemp("", "twinfm-vms-*.json")
	if err != nil {
		return nil, err
	}
	name := f.Name()
	f.Close()
	defer os.Remove(name)
	if err := elevated(ctx, hyperVList+" | Set-Content -LiteralPath "+psQuote(name)+" -Encoding UTF8"); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return ParseHyperV(b)
}
