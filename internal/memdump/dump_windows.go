//go:build windows

package memdump

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	dbghelp           = windows.NewLazySystemDLL("dbghelp.dll")
	miniDumpWriteDump = dbghelp.NewProc("MiniDumpWriteDump")
)

const (
	miniDumpWithFullMemory   = 0x2
	miniDumpWithHandleData   = 0x4
	miniDumpWithThreadInfo   = 0x1000
	miniDumpWithUnloadedMods = 0x20
)

func dumpWindows(pid int, path string) (string, error) {
	for i := 1; fileExists(path); i++ {
		path = fmt.Sprintf("%s-%d.dmp", path[:len(path)-4], i)
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return "", &ErrNoRight{Scope: -1, Out: err.Error()}
		}
		return "", err
	}
	defer windows.CloseHandle(h)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	r, _, callErr := miniDumpWriteDump.Call(uintptr(h), uintptr(pid), f.Fd(),
		miniDumpWithFullMemory|miniDumpWithHandleData|miniDumpWithThreadInfo|miniDumpWithUnloadedMods, 0, 0, 0)
	f.Close()
	if r == 0 {
		os.Remove(path)
		if errno, ok := callErr.(syscall.Errno); ok && errno == syscall.Errno(windows.ERROR_ACCESS_DENIED) {
			return "", &ErrNoRight{Scope: -1, Out: callErr.Error()}
		}
		return "", fmt.Errorf("MiniDumpWriteDump: %v", callErr)
	}
	return path, nil
}
