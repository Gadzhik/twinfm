//go:build windows

package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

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

// shFileOpStruct is SHFILEOPSTRUCTW (naturally aligned on 64-bit Windows).
type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

var procSHFileOperationW = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

// trash sends a file or folder to the Recycle Bin with the shell, in the
// process (a PowerShell per item took about half a second each). Where
// there is no Recycle Bin (some USB and network drives), Windows asks
// before deleting for good instead of doing it silently.
func trash(path string) error {
	const (
		foDelete           = 3
		fofSilent          = 0x0004
		fofNoConfirmation  = 0x0010
		fofAllowUndo       = 0x0040
		fofNoErrorUI       = 0x0400
		fofWantNukeWarning = 0x4000
	)
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	from, err := windows.UTF16FromString(filepath.Clean(abs))
	if err != nil {
		return err
	}
	from = append(from, 0) // the list ends with an empty string
	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarning,
	}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	switch {
	case r != 0:
		return fmt.Errorf("recycle bin: cannot delete %s (shell error 0x%x)", abs, r)
	case op.fAnyOperationsAborted != 0:
		return fmt.Errorf("recycle bin: deleting %s was cancelled", abs)
	}
	return nil
}
