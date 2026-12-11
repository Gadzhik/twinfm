# TODO

Shared task list. The Linux machine works on features; the Windows laptop
checks Windows builds and does the Windows-only work below. Take a task by
moving it to "In progress" with your machine's name in a commit, so the
other side sees it after `git pull`.

## In progress


## Checked on Windows, round 2 (kraens, 2026-12-11)

Fixed on the way: db46ca0, 4439a75, c31a46b, 85294c6, b6f5fc7 (and the flaky tests 2b1d3b8, 8e36d4b, 9bbfada).

- Windows backends, done (fee90ae):
  - **Services** (Ctrl+Shift+Y): the Service Control Manager through its API (no process per refresh, 2 ms), failed ones first; start / stop / restart, Ctrl+E automatic / manual; elevation through UAC when Windows refuses; F3 the configuration; Enter follows the service's events from the System and Application logs. *Not checked live*: start / stop (they would change this machine's services or bring up UAC with nobody at the screen); the API path and the elevation script are in the code, `TestWindowsServices` covers the list, status and event log
  - **Devices** (Alt+Shift+D): disks with model and bus, their letters with label, file system, size and free space (10 ms); no M / U on Windows; E detached a mounted ISO (checked), opens a CD tray, and ejects a USB disk through `CM_Request_Device_Eject` on its USB parent. *Not checked*: a real USB drive (none at hand) — please try one, with a file open on it too (Windows' veto should be reported)
- Claude (AI) with a fake Messages API (`ANTHROPIC_BASE_URL`): the key is stored in the Credential Manager (`TwinFM:anthropic-api-key`, not in config.json) and sent; "Remove the stored key" deletes it; Ctrl+I on a file with the consent dialog; Markdown (heading, list, code, table, Cyrillic) fine at 150 %; `? task` asks consent and proposes a command. *Not checked*: Ctrl+I on a folder / a selection, in the commit dialog
- Containers with Docker Desktop: list, log, F3, files (list, F3, copy both ways), images (used by, pull), volumes; no console flashes
  - fixed: the shell (T) command used single quotes, which cmd.exe does not know; the command typed into PowerShell lost its first letter (ESC + letter read as Alt+letter)
  - fixed: after a tap on a row, the views (containers, processes, services, devices, logs, SQLite tables…) lost their keys (Esc did nothing)
  - fixed (3e38c8d): typing `docker://ID/path` in the address bar opened the "Connect to server" dialog; it opens the running container's files now
- Processes: list, CPU (TwinFM 0.23 s CPU per 10 s with the view open), filter, `:port`, Del on notepad, Enter
  - fixed: PID / CPU / memory columns cut to "43…" in a half window at 150 %; Enter (and G in disk usage / duplicates, F in containers, Enter in devices) opened the folder behind a view covering the other panel
- SQLite: a database in a folder with spaces and Cyrillic, Cyrillic tables and columns
  - fixed: a database locked by another program fell back to the hex view; it is read from a copy now (with its journal rolled back) and the status says so
- Logs (Shift+F3): two files, one written by another program holding it open (FileShare.Read), CRLF, Cyrillic, levels coloured, truncate / delete / recreate reported
- Project tasks: npm scripts through cmd.exe with Cyrillic output; closing the view stops `npm → cmd → ping -t` (no ping left); Ctrl+Enter runs it in the terminal (cmd)
- Git: CRLF files keep CRLF when staging a part and after resolving conflicts, with and without core.autocrlf (tests 07deec4)
- Round 2b (2026-12-11, at the owner's request):
  - Archives with a password and **7-Zip 26.06** (installed with winget): TwinFM's zip (AES-256) and 7z with a Cyrillic password open in 7-Zip and refuse a wrong one (Cyrillic names kept); 7-Zip's AES zip, ZipCrypto zip and 7z open in TwinFM (Enter asks, a wrong password is said so) and extract byte for byte (menu → Extract; Alt+F9 is taken by the NVIDIA overlay on this laptop). 7-Zip itself refuses a non-ASCII password for zip
    - fixed (6594ba9): a 7z with encrypted file names (`-mhe=on`) failed with "sevenzip: error initialising … first byte not zero" instead of asking for the password; 7z times were shown in UTC
  - Pictures: a phone photo (EXIF orientation 6) shows upright in the viewer and the thumbnails; converted into a folder named in Cyrillic with spaces, upright, the orientation tag dropped
  - SFTP to a Linux server (Ubuntu 26.04 in WSL, a temporary sshd on 127.0.0.1:2222 with a key; removed afterwards): host key prompt, list, commands in the panel's folder with CRLF output, `tail -f` live and stopped on the server when the view closes; Alt+Shift+J follows journalctl there and stops it too
  - Esc closes the branch and cloud dialogs
  - Commit dialog without a git identity asks for name and e-mail and writes them to the repository only
    - fixed (f9e4379): committing with them empty closed the dialog and lost the message
    - note: git for Windows finds `~/.gitconfig` through HOMEDRIVE / HOMEPATH when HOME is not set
  - Claude: Ctrl+I on a folder (sends its listing, not the files), on a selection of two files, and "Write with Claude" in the commit dialog, with the consent dialog each time
  - Project tasks: Ctrl+Enter in a pwsh terminal tab runs `Set-Location -LiteralPath …; npm run …`; the shell picker applies to new tabs
  - Services: starting and stopping a real service (PerfHost) from the view works through the elevated PowerShell; the state and the dot update, Stop asks first. This laptop elevates admins without a prompt (ConsentPromptBehaviorAdmin = 0), so the UAC window itself was not seen
  - Still not checked: a real USB drive for Devices → E (none here)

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

### Done since the last check (please check on Windows too)
- Claude (AI), `internal/ai`, `internal/ui/ai.go`, `aiask.go`: **without a real key** start TwinFM with `ANTHROPIC_BASE_URL` pointing at a fake Messages API (the tests use `internal/ai/aitest`; a small script that streams SSE works too) and `ANTHROPIC_API_KEY=fake`. Check: AI → Claude (AI) settings stores a key in the **Windows Credential Manager** (`cmdkey /list` shows `TwinFM`), "Remove the stored key" deletes it; Ctrl+I on a file, a folder and a selection; the consent dialog; Markdown answers at 150 %; Ctrl+I in the commit dialog. Do not spend money on the real API without asking the owner
- Containers (Ctrl+Shift+O, `internal/containers`, `internal/ui/containers.go`) with Docker Desktop: the list, start / stop, the log (Enter), details (F3); a shell (T) in the embedded terminal with PowerShell **and** cmd (the command uses single quotes: may need another form for cmd); no console window flashes on the 3-second refresh. Use a throwaway container (`docker run -d --name twinfm-test nginx`), not real ones
- [x] **Windows devices** for the Devices view (Alt+Shift+D, `internal/devices`, `internal/ui/devicesview.go`): on Windows it says lsblk is missing. Volumes with letters, labels, file systems and free space (`GetLogicalDrives` / `GetVolumeInformation`, or `Get-Volume`), Enter opens the drive, E "safely removes" a USB drive (`CM_Request_Device_Eject` or the Shell's Eject verb)
- [x] **Windows services** for the Services view (Ctrl+Shift+Y, `internal/ui/services.go`): on Windows it says systemctl is missing. A Windows backend (`Get-Service` / `sc.exe query`, start / stop needing elevation, the event log instead of the journal) behind the same view would fit; `internal/services` would get a second implementation
- Processes (Ctrl+Shift+E, `internal/procs` with gopsutil): the list and CPU on Windows, the ports column (`:port` filter), Del on a test process (`notepad`), Enter to the program's folder, no console window and acceptable CPU use of TwinFM itself while the view is open
- Container images and volumes (2 / 3 in Ctrl+Shift+O): Docker Desktop and Podman on Windows: the lists, "used by", pull
- Archives with a password (Alt+F5, `internal/zipcrypt`, `internal/sevenz`): a zip and a 7z made by TwinFM with a password open in **7-Zip** (and the zip in WinRAR if it is there) with that password, and refuse a wrong one; a 7z / zip with a password made by 7-Zip opens in TwinFM (Enter asks for the password; Alt+F9 extracts). Windows Explorer cannot open AES zips: it should say so, not show garbage
- Pictures (Alt+Shift+P, I in the picture viewer): converting into a folder with a non-ASCII name; a phone photo shows upright in the viewer and thumbnails
- Logs (Shift+F3 on several selected files): two growing files at once; the level filter; a log replaced by a new file (renamed away, a new one written) is read from its start (Windows may refuse to rename a file that is open: then nothing to check). Alt+Shift+J on an SFTP panel connected to a Linux server follows its journal
- Files of a container (F in Ctrl+Shift+O, `containers.FS`): Docker Desktop on Windows, a Linux container: list, F3, copy both ways with F5
- Commands on a server (a panel on SFTP, the command line): from Windows to a Linux server, the output and its line ends, closing the view stops `tail -f`
- Git: blame, stash, staging by parts and merge conflicts on Windows: CRLF files keep their line ends after staging a part (Alt+Shift+G) and after resolving (Alt+Shift+M)
- Project tasks (Ctrl+Shift+R, `internal/tasks`, `platform.ShellCommand`): a task's output in the panel through cmd.exe, and closing the view stops the task with its children (`taskkill /T`): try `ping -t localhost` in a Makefile or a package.json script; Ctrl+Enter with PowerShell and cmd as the terminal's shell
- SQLite (F3 on a `.db`, `internal/sqlitedb` with modernc.org/sqlite): a database with a Windows path containing spaces and Cyrillic letters; a database open in another program (a browser's History file); the size of `twinfm.exe` (the driver adds several MB)
- Commands from plain words (`? task` in the command line, `internal/ui/aicmd.go`): the proposal should be for PowerShell / cmd when that shell is chosen in the terminal; "Run in the terminal" runs it in the embedded terminal in the panel's folder
- Follow a log (Shift+F3), `internal/ui/logview.go`: a log another program keeps open and writes to (e.g. `powershell -c "while(1){Add-Content x.log (Get-Date); sleep 1}"`), CRLF line ends, a file deleted and created again, a file emptied (truncate); errors / warnings coloured, filter, pause, Ctrl+I
- Escape in dialogs without focus (branch dialog, cloud dialog); the commit dialog with no git identity asks for name and e-mail (with "for all repositories" it writes the global config: use a test user or put it back)

- Round 3 (2026-12-11): local models and the features built on them
  - checked live with LM Studio on this laptop (RTX 3070 Ti 8 GB): qwen/qwen3.5-9b answers (`TestLiveLocal`: chat, JSON command, thinking), nomic-embed-text-v1.5 embeddings (768) and search by meaning (`semindex.TestLive`: Russian and English questions find the right files). The settings dialog's Test answered in 28 s (the first answer loads the model)
  - *not checked in the GUI yet* (the screen was in use): summary in quick view, pictures with a vision model, write a script, organize files, search by meaning, virtual machines; and anything with Ollama (qwen3:4b, llama3.2:3b are there). Tests cover each with a fake OpenAI-compatible server
  - Hyper-V: `Get-VM` refuses this user (not in Hyper-V Administrators): the view says so and Ctrl+H lists as administrator through UAC (not tried: nobody to answer UAC). No Hyper-V machine exists here; WSL distributions are listed (read only; none started or stopped by me)

### Distribution
- [x] **Scoop**: `bucket/twinfm.json` (portable exe as `twinfm.exe`, Start menu shortcut, `checkver` on GitHub releases, `autoupdate` with the hash from `SHA256SUMS`). Valid against Scoop's schema; the release job rewrites it for each `v*` tag (`packaging/scoop/update.py`), so `scoop bucket add twinfm https://github.com/Gadzhik/twinfm` + `scoop install twinfm` stays current. Not installed with Scoop yet (Scoop is not on this laptop)
- [ ] **winget**: manifests in `packaging/winget/manifests/g/Gadzhik/TwinFM/0.1.0` pass `winget validate`. **Needs the owner**: the first submission to microsoft/winget-pkgs is a PR from your GitHub account (`wingetcreate submit`, see `packaging/winget/README.md`); after it is merged, a CI step with `wingetcreate update` and a token secret can follow
- [ ] **Code signing**, so the "Unknown Publisher" warning goes away: SignPath Foundation (free for open source, needs an application) or Azure Trusted Signing (paid, identity validation); sign `twinfm.exe` in the release job. Needs the owner's account either way

## Later (ideas, not started)

- Linux packages: AppImage, AUR
