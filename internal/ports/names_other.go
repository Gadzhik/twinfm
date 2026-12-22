//go:build !windows

package ports

// snapshotNames: elsewhere a process's name is read like the rest of it.
func snapshotNames() map[int32]string { return nil }
