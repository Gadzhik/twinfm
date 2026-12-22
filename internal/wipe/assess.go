package wipe

// Tri is yes, no or not known.
type Tri int

const (
	Unknown Tri = iota
	Yes
	No
)

// Place tells what lies under a file, as far as it can be found out.
type Place struct {
	FS        string // the file system's name: "btrfs", "ext4", "NTFS"
	CopyOnW   bool   // copy-on-write (btrfs, ZFS, bcachefs, APFS…): old bytes stay where they were
	Flash     Tri    // an SSD, NVMe or flash: the drive decides where a write goes
	Encrypted Tri    // the disk is encrypted (LUKS): what is left is not readable without the key
	Network   bool   // a network folder: the server keeps its own copies
	Memory    bool   // in memory only (tmpfs): gone at the latest with a restart
}

// copy-on-write and log-structured file systems: an overwrite goes to new blocks
var cowFS = map[string]bool{"btrfs": true, "zfs": true, "bcachefs": true, "f2fs": true, "nilfs2": true, "apfs": true, "refs": true}

var netFS = map[string]bool{"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "sshfs": true, "fuse.sshfs": true, "9p": true, "afpfs": true, "webdav": true, "davfs": true, "fuse.rclone": true}
