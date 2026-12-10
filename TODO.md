# TODO

Shared task list. The Linux machine works on features; the Windows laptop
checks Windows builds and does the Windows-only work below. Take a task by
moving it to "In progress" with your machine's name in a commit, so the
other side sees it after `git pull`.

## In progress

- kraens (Windows laptop): checking "Done since v0.1.0" and the v0.1.0 release on Windows; Scoop bucket and winget manifest

## Done since v0.1.0 (please check on Windows too)

- Git in the panels (`internal/gitstat`, `internal/ui/git.go`): runs `git.exe` with a hidden console window (`CREATE_NO_WINDOW`), so check that no console flashes when a folder of a repository opens, and that colours / the branch appear (Git for Windows must be in PATH; without it the panels show no git state)
- Cloud storage through rclone, Ctrl+Shift+N (`internal/vfs/rclone*.go`, `internal/ui/cloud.go`): install rclone (`winget install Rclone.Rclone`), add a remote with `rclone config`, then open it, copy a file both ways, rename, delete. Check that no console window appears, and that `rclone.exe` is gone from the Task Manager after TwinFM quits (on Windows it is stopped through the API at quit; it does not end by itself if TwinFM crashes)
- Russian interface (`internal/ui/i18n.go`, `i18n/ru.json`): with Windows in Russian, TwinFM should start in Russian (system language through Fyne's `lang.SystemLocale`); View → Язык switches. Look for texts left in English and for words cut off in narrow buttons
- Git history / branches / pull / push (`internal/ui/githistory.go`): with Git for Windows, check Ctrl+Shift+L on a file and on a folder, switching branches (Ctrl+Shift+B), and pull / push against a remote that needs credentials (Git Credential Manager should still work; a remote that would ask in a terminal must fail with a message, not hang)
- Compare files, Ctrl+Shift+F3 (`internal/diff`, `internal/ui/diffview.go`): check CRLF files (line ends are kept when saving) and Alt+← / Alt+→

## Windows (for the Windows laptop)

### Check the v0.1.0 release on Windows
Download `twinfm-v0.1.0-windows-amd64.exe` from
https://github.com/Gadzhik/twinfm/releases/tag/v0.1.0 and check:
- [ ] The icon shows in Explorer, on the taskbar and in Alt+Tab; file Properties → Details shows version v0.1.0 (resources come from `cmd/twinfm/winres/twinfm.rc`, built with windres)
- [ ] The manifest (`cmd/twinfm/winres/twinfm.manifest`) does no harm: per-monitor DPI on a scaled display (text sharp, no double scaling), long paths (> 260 chars) open
- [ ] Help → About shows v0.1.0; Help → Check for updates says it is the latest
- [ ] Ctrl+P / Ctrl+Shift+P palette, Ctrl+Shift+U disk usage, Ctrl+Shift+D duplicates (delete goes to the Recycle Bin)
- [ ] `twinfm.exe C:\some\folder` opens the folder in the left panel
- [ ] SmartScreen: note what it says on first start (for the signing task below)

### Distribution
- [ ] **winget**: a manifest for `Gadzhik.TwinFM` (portable installer type pointing at the release `.exe`), submitted to microsoft/winget-pkgs; ideally updated by CI on each `v*` tag (e.g. `wingetcreate update` with a token)
- [ ] **Scoop**: a `bucket/twinfm.json` in this repo (portable exe, `checkver` on GitHub releases, `autoupdate` with the hash from `SHA256SUMS`), so `scoop bucket add twinfm https://github.com/Gadzhik/twinfm` works
- [ ] **Code signing**, so SmartScreen does not warn: look at SignPath Foundation (free for open source) or Azure Trusted Signing; sign `twinfm.exe` in the release job

## Later (ideas, not started)

- Cloud storage through rclone (Google Drive, OneDrive, Dropbox…) as folders
- Russian interface, language choice in settings
- Archives: zip with a password (AES), creating 7z
- Pictures: batch resize / convert, EXIF, rotate
- Devices: USB drives and disks, mount / eject
- Linux packages: AppImage, AUR
