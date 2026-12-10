# TODO

Shared task list. The Linux machine works on features; the Windows laptop
checks Windows builds and does the Windows-only work below. Take a task by
moving it to "In progress" with your machine's name in a commit, so the
other side sees it after `git pull`.

## In progress

(nothing)

## Checked on Windows (kraens, Windows 11 26300, 150 % display, 2026-12-10)

Everything below works on Windows; the bugs found are fixed in 3483614.

- Git in the panels: colours, branch and ahead / behind appear; no console window flashes (watched every new top-level window while a repository opened)
- Git history / branches / pull / push: Ctrl+Shift+L on a file (renames followed) and on a folder, Enter and C; Ctrl+Shift+B created and switched a branch; push set the upstream of the new branch, pull fast-forwarded. A remote that asks for a password (HTTP 401, no credential helper) fails at once with "terminal prompts disabled", no hang. *Not checked*: Git Credential Manager with a real account (it would open the GCM login window)
  - fixed: the diff of a commit from before a rename called the missing side by today's name
- Cloud storage through rclone (rclone v1.76.1, an alias remote): the list, open, copy both ways, rename, delete; no console window; `rclone.exe` is gone after F10
  - fixed: the tab was titled `cloudsim::/`
- Russian interface: starts in Russian with Windows formats in Russian (UI language en-US, region ru-RU); View → Язык → English works after a restart. In the menus, dialogs and function keys I opened no English was left and nothing was cut off at 150 % (not every dialog was opened)
- Compare files: CRLF kept on both sides after Alt+→ / Alt+← and Ctrl+S
- v0.1.0 release exe (hash matches SHA256SUMS):
  - version resource 0.1.0.0 / "v0.1.0", icon in the exe, manifest embedded (asInvoker, PerMonitorV2, longPathAware); text sharp at 150 %
  - a 399-character path opens and its file shows in F3 (LongPathsEnabled is 1 on this machine)
  - Help → About shows v0.1.0, Check now says it is the latest
  - Ctrl+P, Ctrl+Shift+P, Ctrl+Shift+U, Ctrl+Shift+D work; deleting duplicates says "PERMANENTLY delete" here because this machine has the Recycle Bin turned off (the confirmation is right about that)
  - `twinfm.exe <folder>` opens the folder in the left panel
  - fixed: Ctrl+Shift+P ranked "Open with default app" above "Find duplicates" for "dup"
  - first start of a downloaded copy (Zone.Identifier = Internet), started through the shell: Windows shows "Open File – Security Warning: The publisher could not be verified … Publisher: Unknown Publisher". Signing removes the "Unknown Publisher"; SmartScreen's blue "Windows protected your PC" window depends on reputation and was not shown in this test

## Windows (for the Windows laptop)

### Distribution
- [x] **Scoop**: `bucket/twinfm.json` (portable exe as `twinfm.exe`, Start menu shortcut, `checkver` on GitHub releases, `autoupdate` with the hash from `SHA256SUMS`). Valid against Scoop's schema; the release job rewrites it for each `v*` tag (`packaging/scoop/update.py`), so `scoop bucket add twinfm https://github.com/Gadzhik/twinfm` + `scoop install twinfm` stays current. Not installed with Scoop yet (Scoop is not on this laptop)
- [ ] **winget**: manifests in `packaging/winget/manifests/g/Gadzhik/TwinFM/0.1.0` pass `winget validate`. **Needs the owner**: the first submission to microsoft/winget-pkgs is a PR from your GitHub account (`wingetcreate submit`, see `packaging/winget/README.md`); after it is merged, a CI step with `wingetcreate update` and a token secret can follow
- [ ] **Code signing**, so the "Unknown Publisher" warning goes away: SignPath Foundation (free for open source, needs an application) or Azure Trusted Signing (paid, identity validation); sign `twinfm.exe` in the release job. Needs the owner's account either way

## Later (ideas, not started)

- Archives: zip with a password (AES), creating 7z
- Pictures: batch resize / convert, EXIF, rotate
- Devices: USB drives and disks, mount / eject
- Linux packages: AppImage, AUR
