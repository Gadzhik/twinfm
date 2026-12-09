//go:build windows

package platform

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// shellCommand runs cmdline with cmd.exe. The line is handed over verbatim:
// Go's argument escaping (\" for quotes) is not understood by cmd.exe and
// broke every command with a quoted path. /s /c "..." makes cmd strip just
// the outer quotes. The console window is hidden (TwinFM is a GUI program).
func shellCommand(cmdline string) *exec.Cmd {
	comspec := os.Getenv("ComSpec")
	if comspec == "" {
		comspec = "cmd.exe"
	}
	cmd := exec.Command(comspec)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: true,
		CmdLine:    `cmd.exe /s /c "` + cmdline + `"`,
	}
	return cmd
}

// Drives returns available drive roots like "C:/".
func Drives() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return []string{"C:/"}
	}
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) != 0 {
			out = append(out, string(rune('A'+i))+":/")
		}
	}
	return out
}

// FreeSpace returns free and total bytes on the volume containing path.
func FreeSpace(path string) (free, total uint64, ok bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false
	}
	var avail, tot, totFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &tot, &totFree); err != nil {
		return 0, 0, false
	}
	return avail, tot, true
}
