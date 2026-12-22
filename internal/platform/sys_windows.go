//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hideWindow starts a console program without a console window. Unlike
// HideWindow (SW_HIDE) it leaves the windows of GUI programs alone.
func setHidden(path string, hidden bool) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return &os.PathError{Op: "GetFileAttributes", Path: path, Err: err}
	}
	if hidden {
		attrs |= windows.FILE_ATTRIBUTE_HIDDEN
	} else {
		attrs &^= windows.FILE_ATTRIBUTE_HIDDEN
	}
	if err := windows.SetFileAttributes(p, attrs); err != nil {
		return &os.PathError{Op: "SetFileAttributes", Path: path, Err: err}
	}
	return nil
}

func hideWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

// shellCommand runs cmdline with cmd.exe. The line is handed over verbatim:
// Go's argument escaping (\" for quotes) is not understood by cmd.exe and
// broke every command with a quoted path. /s /c "..." makes cmd strip just
// the outer quotes. There is no console window (TwinFM is a GUI program).
func shellCommand(cmdline string) *exec.Cmd {
	comspec := os.Getenv("ComSpec")
	if comspec == "" {
		comspec = "cmd.exe"
	}
	cmd := exec.Command(comspec)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /s /c "` + cmdline + `"`}
	hideWindow(cmd)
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
func trash(path string) (Trashed, error) {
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
		return Trashed{}, err
	}
	if root, no := noRecycleBin(abs); no {
		// FOF_ALLOWUNDO there deletes for good, silently with these flags
		return Trashed{}, fmt.Errorf("%w (%s)", ErrNoTrash, root)
	}
	from, err := windows.UTF16FromString(filepath.Clean(abs))
	if err != nil {
		return Trashed{}, err
	}
	start := time.Now()
	from = append(from, 0) // the list ends with an empty string
	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarning,
	}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	switch {
	case r != 0:
		return Trashed{}, fmt.Errorf("recycle bin: cannot delete %s (shell error 0x%x)", abs, r)
	case op.fAnyOperationsAborted != 0:
		return Trashed{}, fmt.Errorf("recycle bin: deleting %s was cancelled", abs)
	}
	t := Trashed{Original: filepath.Clean(abs)}
	if dir, err := recycleDir(abs); err == nil {
		t.File, t.Info = findRecycled(dir, t.Original, start)
	}
	return t, nil
}

// recycleDir is the user's folder of the Recycle Bin on the file's drive:
// <drive>\$Recycle.Bin\<the user's SID>.
func recycleDir(abs string) (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.VolumeName(abs)+`\`, "$Recycle.Bin", u.User.Sid.String()), nil
}

func renameNoReplace(from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	// no MOVEFILE_REPLACE_EXISTING: an existing file is an error
	err = windows.MoveFileEx(f, t, 0)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
		return ErrRestoreExists
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

var procGetOEMCP = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetOEMCP")

// decodeOutput turns the output of a console program into a string. cmd.exe
// and most console programs write in the OEM code page (866 on Russian
// Windows, 437 or 850 in the West) unless the system uses UTF-8.
func decodeOutput(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	cp, _, _ := procGetOEMCP.Call()
	if s, ok := decodeCodePage(b, uint32(cp)); ok {
		return s
	}
	return string(b)
}

func decodeCodePage(b []byte, cp uint32) (string, bool) {
	if len(b) == 0 {
		return "", true
	}
	n, err := windows.MultiByteToWideChar(cp, 0, &b[0], int32(len(b)), nil, 0)
	if err != nil || n <= 0 {
		return "", false
	}
	w := make([]uint16, n)
	if _, err = windows.MultiByteToWideChar(cp, 0, &b[0], int32(len(b)), &w[0], n); err != nil {
		return "", false
	}
	return windows.UTF16ToString(w), true
}

// shellGroup makes the context's end stop the command with the processes
// it started (taskkill /T), not only cmd.exe.
func shellGroup(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		k := exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(cmd.Process.Pid))
		hideWindow(k)
		if err := k.Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
