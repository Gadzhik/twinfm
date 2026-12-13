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

## Linux (for the Linux machine): round 3 counterparts

Round 3 (2026-12-11, kraens) added local models, new AI features and virtual
machines, built and checked on Windows. Each item below is the Linux side of
it: check it, and where it says "add", write the Linux part. Take items into
"In progress" as usual.

### Guides from links on Linux
- [x] **PDF through Chromium**: *done (Linux machine, 2026-12-12)*: printed with Arch's `/usr/bin/chromium`, Cyrillic in Noto Sans embedded, code in a mono font; the snap fallback is added (a snap browser prints through `~/snap/<name>/common`, copying the guide there when it is outside home or under a hidden folder), tested only with a fake snap path: no snap Chromium here. Was: `guide.FindBrowser` looks for `chromium`, `chromium-browser`, `google-chrome(-stable)`, `microsoft-edge(-stable)`, `brave-browser` on PATH. Check printing (`TWINFM_TEST_PDF=1 go test -run TestPrintPDF ./internal/guide`) with the distribution's Chromium, also the snap one (snap Chromium may not read files outside home: then write the page into the user cache folder instead of the guide's folder, **add** that fallback in `internal/guide/pdf.go`), and Cyrillic fonts (Noto/DejaVu must be installed, else boxes: say so in the report)
- [ ] **git clone** of a repository with the system git; cache in `~/.cache/twinfm/guide-repos`
- [ ] A guide from a local docs folder (`/usr/share/doc/<package>`, a project in home) and from a repository; live translation with Ollama: `TWINFM_LIVE_LOCAL=http://127.0.0.1:11434/v1 TWINFM_LIVE_MODEL=<model> TWINFM_LIVE_PIECES=3 go test -run TestLiveTranslate -v ./internal/guide`

### Local models on Linux
- [x] *checked (2026-12-12): the service with its environment, `ministral-3:14b` pulled with the owner's consent: model list (kind vlm, loaded context 8192 from `/api/ps`), chat, JSON, picture, TestLiveCompare 5 of 6 in 3.5 min; the settings dialog lists it by itself and Test answers in 2.9 s.* **Ollama as a systemd service**: TwinFM's settings → Local model → Ollama → Refresh / Test with the `ollama` service (`/v1`, `/api/ps`, `/api/show`); qwen3 thinking ("… is thinking", no thoughts in the answer)
- [x] *done (2026-12-12): on Linux the hint adds the `systemctl edit ollama` lines and `ollama serve`'s variables.* **add**: the "model is in main memory" hint (`slowHint` in `internal/ui/ai.go`) says "Ollama: Settings → Context length", which is the Windows/macOS app. On Linux say how: `sudo systemctl edit ollama` → `Environment="OLLAMA_CONTEXT_LENGTH=16384"`, plus `OLLAMA_FLASH_ATTENTION=1`, `OLLAMA_KV_CACHE_TYPE=q8_0` (what fixed it on the Windows laptop: qwen3:4b went from 43 GB / 86 % CPU to 4 GB / 100 % GPU, a script from >8 min to 73 s). Same for a user-run `ollama serve`
- [x] *checked (2026-12-12, Linux machine, no GPU): JIT loading of a model not loaded, model list with kinds and contexts, thinking (qwen3.5-9b: "thinking…", no thoughts in the answer), embeddings (nomic, 768); 11 models compared with `TestLiveCompare`, table in the guide: Ministral 3 14B Reasoning and Gemma 4 E4B solve all 6 tasks, Ministral 3 3B 5 of 6 in 1.5 min.* **LM Studio on Linux** (AppImage, `lms server start`): presets, model list (`/api/v0/models`), JIT loading of a model that is not loaded
- [ ] Live tests on the Linux machine: `TWINFM_LIVE_LOCAL=http://127.0.0.1:11434/v1 TWINFM_LIVE_MODEL=<model> go test -run 'TestLiveLocal|TestLiveAIFeatures' ./internal/ai ./internal/ui`; `TWINFM_LIVE_EMBED=nomic-embed-text go test -run TestLive ./internal/semindex` (`ollama pull nomic-embed-text` first)
- [ ] A server on another machine (e.g. the Windows laptop's Ollama exposed on the LAN): the consent dialog names the server; nothing goes without it

### The new AI features on Linux
- [x] **Summary in quick view** (Alt+Shift+I): text, pictures, folders; the cache follows the cursor *done (Linux, 2026-12-13, Ollama ministral-3:14b): a contract, a Markdown note, photos with and without EXIF; the summary follows the cursor and comes back from the cache at once. Fixed on the way: names translated, "upcoming" for a past date, a date on the screen called EXIF*
- [ ] *2026-12-12: Ctrl+I on a photo checked live with ministral-3:14b in Ollama: EXIF date and place (offline GeoNames list) given as facts, a guess from the picture without GPS; batch rename by content still to check.* **Pictures with a vision model**: Ctrl+I on photos, batch rename by what is in them; HEIC/WebP if `pics` reads them on Linux
- [ ] *2026-12-13 Linux: Bash is the default, the script is saved 755 and runs in the embedded terminal (zsh) with Ctrl+Enter; python3 and SFTP still to check.* **Write a script** (Alt+Shift+W): the default language on Linux should be Bash (`aiscript.go` picks by `runtime.GOOS`): check; saved with mode 755; "Run" in the embedded terminal (bash, zsh, fish: `runInTerminal` uses the shell's cd command); `python3` found; on an SFTP panel "Run on the server"
- [ ] *2026-12-13 Linux: the plan from ministral-3:14b made the year folders and moved the photos (Ctrl+Enter); the trash failed for files on /tmp (tmpfs): fixed, a drive's own `.Trash-<uid>`, checked live with F8; restoring from a desktop's trash and SFTP's refusal still to check. Later the same day: a file F8'd in the home trash (a folder with spaces and Cyrillic) is listed by `gio trash --list` with its right path and `gio trash --restore` puts it back; GLib keeps no trash on system mounts (/tmp, tmpfs: "Trashing on system internal mounts is not supported"), so neither does TwinFM now: F8 there asks about deleting for good, always, and a plan's "to the trash" refuses. SFTP's refusal still to check.* **Organize files** (Alt+Shift+O): "to the trash" goes through the freedesktop trash (`platform.trashFreedesktop`): files on another mount go to `<mount>/.Trash-<uid>`, restorable from the desktop's trash; on a panel over SFTP the trash is refused (only local folders)
- [ ] *2026-12-13 Linux: checked live with Ollama: nomic-embed-text matched only 1 of 8 queries in another language than the file, bge-m3 8 of 8 (`TestLiveLanguages`); TwinFM now prefers a multilingual model and says when the one in use is English-only; ↑ ↓ mark a hit and Enter shows it. On Windows: download bge-m3 in LM Studio and run `TWINFM_LIVE_EMBED=<its id> go test -run TestLiveLanguages ./internal/semindex`.* **Search by meaning** (Alt+Shift+F): the index in `~/.cache/twinfm/semindex` (`XDG_CACHE_HOME` honoured); a home folder with thousands of files (the 5000-file limit; `node_modules`, `.git`, `target` skipped); PDFs through go-fitz; *added (2026-12-12): skipped, from `/proc/self/mountinfo` (nfs, cifs, smb3, sshfs, rclone, 9p, davfs, gvfs)*; *done: `~/.local/share/Trash` (and `$XDG_DATA_HOME/Trash`) and mounted network folders are skipped unless the search starts inside one; `<mount>/.Trash-<uid>` falls under the hidden-folder rule*
- [ ] `docker://name/path` and `podman://name/path` in the address bar with rootless Podman and with Docker; F1 → User guide

### Virtual machines on Linux (Alt+Shift+V, `internal/vms`)
- [x] **libvirt** *done (Linux machine, 2026-12-12)*: both connections listed (system read through the read-only socket without the `libvirt` group, which the status line then explains); start / stop / save on `qemu:///system` through `pkexec` without the group; Enter opens `virt-viewer -c <uri>` or else `virt-manager --connect <uri> --show-domain-console`. Checked live with a throwaway session machine (listed, started, console opened in virt-manager, removed); no system machines on this computer and this user is in the group, so the pkexec path is unit-tested only. Was: `virsh list --all` sees only `qemu:///session` for a user; the machines of virt-manager are in `qemu:///system`. **add**: list both (`virsh -c qemu:///system`), say when the user is not in the `libvirt` group, and do start / stop / save on the system connection through polkit (as systemctl does) or `pkexec`, the counterpart of Windows' Ctrl+H (UAC). Connect with `virt-viewer -c qemu:///system <name>` or `virt-manager --show-domain-console`
- [ ] **VirtualBox** on Linux (`VBoxManage`): list, start (gui), ACPI shutdown, save state
- [x] *done (2026-12-12): listed with type and memory, start / stop, Enter `incus shell` (`lxc shell`) in the terminal, Ctrl+O and `incus://name/path` / `lxd://…` show the files (`containers.InstanceFS`: exec + cat, streamed both ways). Tested with a fake incus only: neither is installed here; a real Incus check is still to do (a VM needs its agent for files).* **add**: **Incus / LXD** (`incus list --format json`, `lxc list`): system containers and VMs; start / stop; a shell in the terminal (`incus exec <name> -- bash`); **files in the panel** through `incus file pull/push`, like the container FS of Docker (`internal/containers/files.go`); this is what Ctrl+O does for WSL on Windows
- [ ] **add**: **Multipass** (`multipass list --format json`), **Vagrant** (`vagrant global-status`), **GNOME Boxes** (it is libvirt session), **Podman machines** (`podman machine list --format json`)
- [ ] **add** (idea): open a stopped VM's disk read-only as a folder with `guestmount --ro` (libguestfs) when it is installed
- [ ] Ctrl+I on the list with a local model

### Processes, services, devices: Linux additions
The Windows work made these better on Windows; on Linux they were already there, but a file manager can do more with them:
- [x] *done (2026-12-12): **Ctrl+O** in the Processes view opens `/proc/<pid>` read-only (`vfs.ProcFS`) in the other panel, environ / cmdline one entry to a line; Enter still opens the program's folder. New panel command **Ctrl+Shift+J** "Go to the link's target" follows `fd/N`, `cwd`, `exe` (and any local symlink) to the file with the cursor on it. Fixed on the way: views (processes, services, containers, devices, VMs, images) took the keys back on every refresh.* **Processes as folders** (add): Enter on a process could open `/proc/<pid>/` as a read-only folder: `cwd` and `root` as links you can follow, `fd/` (its open files, each a link to the file: F3 views it, G goes to it), `environ` and `cmdline` shown as text (NUL → newline), `status`, `maps`, `limits`, `cgroup`. Today Enter opens the program's folder: keep that on another key (e.g. Alt+Enter) or the other way round
- [x] *done (2026-12-12): F3 says which unit the process runs in (system or user) and lists its open files (sockets and pipes counted); **Ctrl+Y** opens the Services view filtered on that unit.* **add**: F3 on a process shows its systemd unit (from `/proc/<pid>/cgroup`) with a jump to it in the Services view; the open files and sockets (who holds this file / this mount busy: the answer to "cannot unmount, target is busy" in Devices)
- [x] *done (2026-12-12): **Ctrl+K** in Processes: reload (SIGHUP), pause / resume (SIGSTOP / SIGCONT), lower / raise the priority (renice); Del / Shift+Del and these on another user's process (or a higher priority) offer to do it through `pkexec` after asking. The pkexec path is unit-tested with a fake; not run live (it would ask for the password).* **add**: signals (SIGHUP to reload, SIGSTOP / SIGCONT to pause and resume), `renice`, and ending another user's process through `pkexec kill` after asking (Windows does the same through UAC)
- [x] *done (2026-12-12): F3 says that only root sees another user's sockets.* **add**: the ports column for other users' processes needs root: say so, as Windows' Hyper-V list does
- [ ] Services: the system's units started / stopped through polkit with the desktop's password dialog when TwinFM is not started from a terminal (check there is no hang without a polkit agent: a minimal i3 / sway session)
- [x] *done (2026-12-12): a "target is busy" from unmount (U) or eject (E) lists the processes using the mount point (open file, working folder, mapped file; `procs.Holding`); when none of the user's does, it says another user's may and how to see it. Not tried with a real stick.* Devices: eject while a process keeps the drive busy: name the process (`/proc/*/fd` and `/proc/*/cwd` under the mount point), as Windows names it

### Docs and screenshots for Linux
- [ ] Linux screenshots like the Windows ones (no personal data: panels on `/usr/share`, user names blurred): Services (systemd), local AI settings with Ollama + an answer, Devices (lsblk), Processes, Virtual machines (libvirt / Incus)
- [ ] The guide's "Local models" section: Ollama on Linux (systemd service, the environment above) and LM Studio's AppImage; the VMs section: libvirt groups and polkit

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
  - clicked through in the GUI (sandbox profile, LM Studio qwen/qwen3.5-9b + nomic): summary in quick view (README in ~30 s; follows the cursor; describes a picture), write a script (PowerShell, marked "only reads", saved into the folder), organize files (photos into 2023/2024, setup-old.exe into Old: done and checked on disk), search by meaning ("where do I pay the monthly rent" → rent-contract.txt first, 70 %; a click shows it in the panel). With LM Studio closed the first request says the server does not answer and how to start it. Fixed after it: the "thinking…" note stayed in the status line after the answer; the plan text came in German (the language is now named from the task's letters)
  - Ollama tuned for this laptop (context 16384, flash attention, q8_0 KV cache, one model loaded): qwen3:4b fits the GPU (4 GB, 100 %), a script in 73 s, an organize plan in 43 s (before: on the CPU, timed out)
  - not clicked in the GUI: virtual machines view with a running machine (none here), pictures batch rename by content
  - Hyper-V: `Get-VM` refuses this user (not in Hyper-V Administrators): the view says so and Ctrl+H lists as administrator through UAC (not tried: nobody to answer UAC). No Hyper-V machine exists here; WSL distributions are listed (read only; none started or stopped by me)

- Round 4 (Linux, 2026-12-12): photos, OSINT and the model choice — **please check on Windows**
  - **Which local model**: 11 LM Studio models were scored by code on TwinFM's tasks (`TestLiveCompare` in `internal/ui/ailivecompare_test.go`; table in the guide, "Local models"). Run the same on this laptop's GPU and add a column: `$env:TWINFM_LIVE_LOCAL="http://127.0.0.1:1234/v1"; $env:TWINFM_LIVE_MODEL="mistralai/ministral-3-14b-reasoning"; $env:TWINFM_LIVE_SEES="1"; go test -count=1 -run '^TestLiveCompare$' -v ./internal/ui` for ministral-3-14b-reasoning, ministral-3-3b, gemma-4-e4b, qwen3.5-9b (8 GB: the 14B may not fit the card; say how fast it is half on the CPU). Download with `lms get`.
  - Linux results (no GPU): Ministral 3 14B (Ollama) and Gemma 4 26B A4B 8 of 8, gpt-oss 20B 6 of 6 text tasks, Ministral 3 3B fails the limits (do not recommend it for OSINT). Scored again with `rescore`-style rules: an Overpass server that is full is retried, not counted against the model.
  - **The OSINT model check**: `TestLiveOSINT` (`internal/ui/ailiveosint_test.go`) with the same models; it needs `TWINFM_LIVE_PHOTO` (a landscape JPEG without personal data), `TWINFM_LIVE_PHOTO2` + `TWINFM_LIVE_PHOTO2_WORD` (a recognisable place and a regexp, e.g. a Windows wallpaper from `C:\Windows\Web\Wallpaper` and the word of its place); it asks overpass-api.de once per model.
  - **Where and when a photo was taken** (Ctrl+I on a phone photo, then Ctrl+1; F3 then I): the date and the place named offline (`internal/geo`), a photo with a Cyrillic path; a HEIC photo has no EXIF read (only JPEG): say whether that matters on Windows (phones' photos copied from an iPhone)
  - **Batch rename of photos by content** with a vision model (Ctrl+M, "Ask AI", description "date, city and what is in it"): names with the EXIF date and the city
  - **OSINT panel** (Alt+Shift+N): on a photo (map, SunCalc, PeakVisor open in the default browser), a domain and an IP (DNS through the Windows resolver, RDAP, crt.sh, InternetDB), a user name; "Copy the install command" gives the winget line for ExifTool
  - **OSINT toolbox in Docker Desktop**: "Build the toolbox" runs `docker build` in the embedded terminal (PowerShell): the Dockerfile is written to `%LOCALAPPDATA%\twinfm\osint-toolbox`; then ⟳, and Run for Sherlock / theHarvester / ExifTool on a photo goes through `docker run -v C:\…:/data` (check the volume path with a drive letter and spaces), output in the report; "In the terminal" quotes for PowerShell (`osint.Quote` doubles `'`)
  - **AI: next step** (Ctrl+N in the OSINT panel): the model picks a runnable tool, TwinFM asks, runs it, the output goes into the report; then Ctrl+I about it. With LM Studio on the GPU, and with Claude only with a fake API (`aitest`), never a real key
  - no console window flashes when a tool runs (`platform.HideWindow` in `osint.Run`)

### Distribution
- [x] **Scoop**: `bucket/twinfm.json` (portable exe as `twinfm.exe`, Start menu shortcut, `checkver` on GitHub releases, `autoupdate` with the hash from `SHA256SUMS`). Valid against Scoop's schema; the release job rewrites it for each `v*` tag (`packaging/scoop/update.py`), so `scoop bucket add twinfm https://github.com/Gadzhik/twinfm` + `scoop install twinfm` stays current. Not installed with Scoop yet (Scoop is not on this laptop)
- [ ] **winget**: manifests in `packaging/winget/manifests/g/Gadzhik/TwinFM/0.1.0` pass `winget validate`. **Needs the owner**: the first submission to microsoft/winget-pkgs is a PR from your GitHub account (`wingetcreate submit`, see `packaging/winget/README.md`); after it is merged, a CI step with `wingetcreate update` and a token secret can follow
- [ ] **Code signing**, so the "Unknown Publisher" warning goes away: SignPath Foundation (free for open source, needs an application) or Azure Trusted Signing (paid, identity validation); sign `twinfm.exe` in the release job. Needs the owner's account either way

## Later (ideas, not started)

- Linux packages: AppImage, AUR
