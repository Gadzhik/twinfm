package chronicle

import "io/fs"

// no file id without opening each file: moves are matched by size, time
// and name
func inode(fs.FileInfo) uint64 { return 0 }
