package ports

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// snapshotNames are the program names of every process. Windows tells
// them to anyone through a process snapshot, while opening another
// user's process (svchost of a service, System) needs an administrator.
func snapshotNames() map[int32]string {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)
	out := map[int32]string{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		out[int32(e.ProcessID)] = windows.UTF16ToString(e.ExeFile[:])
	}
	return out
}
