# Changelog

## v0.1.0

The first release of TwinFM, a dual-pane file manager for Linux and Windows.

### Files and panels
- Two panels with tabs, history, bookmarks, quick filter, thumbnails and system icons
- Ctrl+P jumps to the folders you use (ranked by frecency, zoxide style), bookmarks, tabs and paths; Ctrl+Shift+P runs any command by name
- Disk usage treemap (Ctrl+Shift+U) and a duplicate finder (Ctrl+Shift+D)
- Copy, move, delete (to the Trash / Recycle Bin), rename, batch rename, checksums, properties and permissions
- Operations run in the background: pause, cancel, and a queue (F2 in the copy dialog, Ctrl+J for the list)
- Drag and drop between panels, onto folders and from other programs
- Directory compare and synchronization

### Archives and network
- zip, tar, tar.gz, tar.bz2, tar.xz, 7z and rar open as folders; zip and tar can be changed in place
- SFTP, FTP/FTPS, WebDAV, SMB and S3

### Viewing and editing
- Quick view (Ctrl+Q) and viewer (F3): text with syntax colours, Markdown, hex, images, PDF pages, video frames, audio with playback
- Built-in editor with a Markdown preview, or an external editor (nvim, Helix, VS Code…)
- Embedded terminal with tabs and a choice of shell

### Extending
- Configurable hotkeys and user commands
- JavaScript plugins: commands and previews for your own file types

### Releases
- Version in Help → About, Help → Check for updates (an optional daily check at start)
- An application icon; Linux archive with `install.sh` and a menu entry, portable Windows exe

### Windows
- File attributes (R, H, S, A), hidden files, Read-only / Hidden in Properties
- Recycle Bin through the shell, console output in the OEM code page
