package permaudit

import "io/fs"

func groupShared(fs.FileInfo) bool { return false }
