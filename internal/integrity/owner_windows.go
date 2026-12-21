package integrity

import "io/fs"

// owner: Windows files have no uid; their ACLs are not compared.
func owner(fs.FileInfo) (uid, gid int) { return -1, -1 }
