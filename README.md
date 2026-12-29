# TwinFM

*Русская версия: [README.ru.md](README.ru.md)*

A fast, keyboard-first **dual-pane file manager** for **Linux and Windows**, written in Go with [Fyne](https://fyne.io). It ships as a single binary.

![TwinFM: two panels with tabs](docs/screenshots/main.png)

The **[user guide](docs/guide.md)** ([по-русски](docs/guide.ru.md)) explains how to work with TwinFM; in the program it is Help → User guide.

## Highlights

- **Two panels** with **tabs**, **history** (Alt+←/→) and **bookmarks** (Ctrl+D / Ctrl+B)
- **Jump anywhere** (Ctrl+P): folders you use, ranked by how often and how recently you opened them (type `proj aur` for `~/Projects/aurora`), bookmarks, tabs and paths. **Ctrl+Shift+P** runs any command by name
- **Claude (AI)**: ask about files, folders and logs (Ctrl+I) and get the answer in the other panel; type `? task in plain words` in the command line and Claude proposes the command (you see it and decide); Claude writes commit messages from your changes. Uses the Anthropic API with your account, and asks before anything is sent
- **Local models**: every AI feature also works with a model on your own computer, in LM Studio or Ollama: free, private, offline, and nothing is asked before sending. Search files by meaning (Alt+Shift+F), summaries in quick view, pictures described by a vision model, scripts written from a task (Alt+Shift+W), files organized by description with a checked plan (Alt+Shift+O), and guides built from links or a repository, each article whole with an exact translation into English or Russian, as Markdown and PDF (Alt+Shift+L)
- **OSINT** (Alt+Shift+N): where and when a photo was taken, what DNS, registries, certificate logs and Shodan say about a domain or an IP; ExifTool, theHarvester, SpiderFoot, Sherlock and Maigret run from the panel (or from a container image TwinFM builds), and the AI reads their output and picks the next step
- **Virtual machines** (Alt+Shift+V): WSL, Hyper-V, VirtualBox and libvirt; start, stop, connect
- **Containers** (Ctrl+Shift+O): Docker or Podman containers in a panel; start, stop, restart, remove, open a shell inside, follow the log, ask Claude what is wrong
- **Services** (Ctrl+Shift+Y): systemd services on Linux, the Service Control Manager's on Windows, with a filter; start, stop, restart, enable (on Windows: automatic or manual start; Windows asks for an administrator when one is needed), the status and the journal live (on Windows the service's events from the System and Application logs), ask Claude why one failed
- **Processes** (Ctrl+Shift+E): CPU, memory, listening ports and command lines; filter by `:port` to see who holds it, end or kill, ask Claude what a process is
- **Pictures**: EXIF orientation respected, EXIF data (I in the viewer), batch resize/convert/rotate (Alt+Shift+P)
- **Batch rename by description**: tell Claude how to name the files, check the preview, rename
- **Review by Claude**: of a compared change (Ctrl+I) or of the next commit (Alt+Shift+R)
- **Container images and volumes**: what uses what, clean up the rest, Claude advises
- **Files of a container**: browse, view, edit and copy a running container's files like a folder
- **Commands on a server**: the command line runs on the SFTP server a panel is on, with live output
- **Merge conflicts** (Alt+Shift+M): ours, base and theirs side by side, one key per side, or Claude resolves it
- **Staging by parts** (Alt+Shift+G): stage and unstage single changes of a file
- **Git stash** (Alt+Shift+S): put changes aside, look into, apply, pop and drop stashes
- **Git blame** (Alt+Shift+B), and Claude explains why a line was changed
- **Project tasks** (Ctrl+Shift+R): make, npm / pnpm / yarn scripts, go, cargo, just, Taskfile and compose, run with the output in a panel or in the terminal
- **SQLite browser** (F3 on a database): tables, a query field, and questions in plain words that Claude turns into SQL; never writes to the file
- **JSON / YAML / TOML as a tree** in the viewer, with the path of any value to copy
- **Archives**: zip, 7z and tar.gz made with Alt+F5, zip and 7z with an AES-256 password; protected zip, 7z and rar opened with their password
- **Devices** (Alt+Shift+D): disks and USB drives; on Linux mount / unmount / eject through udisks, on Windows the drive letters with their labels, file systems and free space, and "Safely remove" (E) for USB drives, disc images and CDs
- **Follow logs** (Shift+F3) like `tail -f`, several files at once, with errors and warnings in colour, a text and a level filter, pause and rotation noticed; the **system journal** (Alt+Shift+J), here or on an SFTP server
- **Cloud storage** (Ctrl+Shift+N): Google Drive, OneDrive, Dropbox, S3 and the other clouds of [rclone](https://rclone.org) open as folders — copy, view, rename and delete as on a disk
- **English and Russian** interface (View → Language; English by default, or the system language)
- **Git** in the panels: changed, staged, new and ignored files in colour, the branch in the status line; stage, commit, diff with HEAD, history of a file, branches, pull and push from the Git menu
- **Compare files** (Ctrl+Shift+F3): side by side, changed words marked, copy changes across and save
- **Disk usage** (Ctrl+Shift+U): a treemap of what takes the space, with the biggest items listed. **Find duplicates** (Ctrl+Shift+D) compares files by content and deletes the extra copies
- **SSH config and tunnels**: the hosts of ~/.ssh/config (ProxyJump too) open with one click; SSH tunnels (Alt+Shift+U) like `ssh -L` / `-R`, from your config or added, switched on and off, with their traffic
- **Encrypt files with age** (Alt+Shift+E): a password or public keys (age's own and SSH ones), on any file system the panels show; decrypt with the same key, or view an `.age` file decrypted in memory (F3)
- **Folder timeline**: MACB times as mactime lays them out, a window, bursts, stamps set by hand; CSV and body file
- **Look at my network**: the devices on your own network, their makers and open services, the risky ones explained, new devices and ARP spoofing told — asked for first
- **Check my site**: certificate, TLS versions and ciphers, HTTP to HTTPS, protective headers, cookies, CORS, an open .git or .env — every request listed and asked for first
- **Docker files checked**: Dockerfiles and compose files for root, privileged containers, the Docker socket and host folders, secrets written in, unchecked downloads, ports open to every network
- **Firewall rules explained**: nftables, ufw and Docker rules in words, and what happens to a new connection on each port (IPv4 and IPv6), with the rule that decides
- **Decoy files** against ransomware: watched while TwinFM is open; an encrypted, renamed or deleted decoy raises the alarm with the programs that may be doing it, to pause, dump or end
- **Memory of a process**: its map with code not loaded from files, a dump (gcore / MiniDumpWriteDump), programs loaded by hand, secrets and addresses in the dump
- **What a program can do** (ELF, PE, Mach-O, Go): network, processes, code injection, keyboard hooks, autostart, shadow-copy deletion, reverse shells — each with its evidence, never run
- **Check an e-mail** (.eml, .msg): the real sender, the servers on the way, the receiving server's verdict, DKIM/SPF/DMARC online when asked, lying links, attachments checked like documents
- **Dangerous content in documents**: VBA and Excel 4.0 macros with their source, DDE, remote templates, PDF JavaScript (also in object streams), RTF objects, .lnk targets, scripts, HTML smuggling, double endings
- **Scan for malware** with ClamAV and your YARA rules, when installed; found files go into quarantine
- **Run in a sandbox** (Linux, bubblewrap): no network, no home folder, no display, a time limit, only a fresh folder to write in
- **Suspicious processes**: deleted or in-memory programs, reverse shells, LD_PRELOAD, fake kernel threads, hidden processes; Windows look-alikes
- **System hardening audit**: kernel settings, Secure Boot, encryption, firewall, SSH, updates (Linux and Windows), with the fixes to copy
- **Network capture (pcap)**: conversations, DNS, TLS server names, HTTP files, passwords in clear, TCP streams; recording through dumpcap
- **Disk health (SMART)**: smartctl's report read and explained (wear, spare, media errors, temperature), from a saved file or through pkexec
- **What is inside a file**: embedded files and data after the end (binwalk-like), an entropy chart, carving out
- **Encode / decode**: Base64/32/58/85, hex, binary, URL, HTML, ROT13, Caesar, XOR, Morse, with a layer-peeling guess; a JWT reader that checks signatures and weak secrets, and a hash identifier with hashcat modes
- **Open ports**: listeners, their programs and whether a network can reach them, risky services flagged
- **Sign-ins**: logins, failed attempts, sudo/pkexec/su from the journal and wtmp (Linux)
- **Vulnerable dependencies**: go.mod, Cargo.lock, package-lock.json, requirements.txt checked against OSV.dev, after asking; the ones in CISA's Known Exploited list first
- **Bill of materials (SBOM)**: the same dependencies as CycloneDX 1.6 and SPDX 2.3 with purls
- **VirusTotal by hash**: only the SHA-256 is sent, after asking; detections shown with an API key from the keyring
- **Quarantine** (Ctrl+Shift+Z): suspicious files kept in "infected" zips, restored or deleted for good
- **Indicators** (Ctrl+Shift+V): IPs, domains, links, hashes, CVEs and wallets from a report, a log or a binary, defanged ones too
- **Inspect a program** (Ctrl+Shift+F): ELF / PE / Mach-O hardening (PIE, NX, RELRO, canaries, FORTIFY, ASLR, DEP, CFG), libraries, packing
- **Certificates and keys** (Ctrl+Shift+W): expiry, weak keys and signatures, keys without a password, in a folder or a file
- **Permissions and keys** (Ctrl+Shift+X): loose SSH and credential files, keys without a passphrase, weak keys, writable PATH folders, setuid programs in odd places, with a fix
- **Verify a download** (Ctrl+Shift+M): SHA256SUMS, a pasted hash, gpg and minisign signatures, and where the file came from
- **What starts by itself** (Ctrl+Shift+H): autostart, systemd units and drop-ins, cron, shell start files, SSH keys, ld.so.preload, Windows Run keys — with hints worth a look
- **Integrity check** (Ctrl+Shift+I): AIDE-like snapshots of a folder (hashes, modes, owners, links) and what changed since; daily checks with notifications
- **Vault** (Alt+Shift+Z): a folder kept encrypted with age; unlock it into a private working folder, lock it back with the changes
- **restic backups** (Alt+Shift+X): a repository's snapshots, each opened read-only in a panel to view and copy files back
- **Send to a phone** (Alt+Shift+Q): a QR code the phone's camera opens; served on the local network only, under a random path, until the window closes
- **Folder rules** (Alt+Shift+H): sort files as Hazel does — mask, age, move/copy/trash to {year}/{month}/{ext} folders; preview first, or run by themselves
- **Similar pictures** (Alt+Shift+C): the same picture resized, recompressed or recoloured, grouped with thumbnails; keep the best, delete the rest
- **Find secrets** (Alt+Shift+K): keys, tokens and passwords left in files and in the whole git history (with the commit that added them), read on this computer and shown only by their start
- **Copy, move and delete between any two places**: local disks, archives, SFTP, FTP/FTPS, WebDAV, SMB and S3. Operations show progress and speed, can be paused and cancelled, and ask how to resolve conflicts (overwrite, skip, keep both, or the same for all)
- **Operations queue**: press F2 in the copy/move dialog to queue an operation. Queued operations run one after another, and Ctrl+J lists them so you can pause, cancel or reorder
- **Drag and drop** between panels, onto folders and from other programs, with a copy / move / queue menu (hold Shift to move, Ctrl to copy)
- **Archives as folders**: zip / jar / docx / epub, tar, tar.gz, tar.bz2, tar.xz, 7z and rar. You can also **write into** zip and tar archives (copy in, delete, rename, edit files inside). Alt+F5 packs files and Alt+F9 extracts them
- **Network**: **SFTP** (keys, ssh-agent, password, known_hosts check), **FTP/FTPS**, **WebDAV** (Nextcloud, NAS), **SMB** (Windows and Samba shares) and **S3** (AWS, MinIO, R2, Backblaze, Wasabi). You can save connections, or type addresses such as `sftp://user@host/path`, `smb://host/share` or `s3://endpoint/bucket` into the address bar
- **Quick view** (Ctrl+Q) in the other panel shows:
  - text with syntax colours and rendered Markdown;
  - images, PDF pages, and video frames with media info;
  - audio with tags, cover art and playback;
  - archive contents, and thumbnails of the pictures inside folders
- **Viewer** (F3) with text, hex, Markdown, images, PDF and media modes, and search. A **built-in editor** (F4) includes a Markdown editor with live preview, or F4 can open an **external editor** (nvim, Helix and nano run inside the panel; VS Code and other GUI editors open in their own window)
- **Plugins in JavaScript**: add commands with hotkeys, and previews for your own file types. No runtime to install
- **Embedded terminal** (F9) below the panels, with tabs and a choice of shell: bash, zsh, fish or nu on Linux; PowerShell 7, Windows PowerShell, cmd, Git Bash or WSL on Windows
- **Search** (Alt+F7) by name mask and content, and a **quick filter** that works as you type
- **Directory sync** (Ctrl+Shift+S) and **compare** (Ctrl+F2)
- **Batch rename** (Ctrl+M) with `[N] [E] [C] [D]` masks, regex and case changes
- **Checksums** (Ctrl+K), **properties and permissions** (Alt+Enter), and folder sizes (Space)
- **Trash / Recycle Bin** on delete; Shift+Del deletes permanently
- **Thumbnails mode** (Ctrl+G), **system icons**, dark and light themes
- **Configurable hotkeys** and **user commands** with `%p %n %f %s %o %O` placeholders
- Viewers and editors open **inside the panels**, not in separate windows. F11 stretches one over both panels

F1 shows every keyboard shortcut.

## Screenshots

| | |
|---|---|
| ![Markdown in quick view](docs/screenshots/quickview.png) | ![Viewer with syntax colours](docs/screenshots/viewer.png) |
| **Quick view**: rendered Markdown next to the file list | **Viewer** (F3): syntax colours, search, hex |
| ![Thumbnails](docs/screenshots/thumbnails.png) | ![PDF preview](docs/screenshots/pdf.png) |
| **Thumbnails** and image preview | **PDF pages** in quick view |
| ![Operations queue](docs/screenshots/queue.png) | ![CSV preview from a plugin](docs/screenshots/plugin-preview.png) |
| **Operations queue** (Ctrl+J): pause, cancel, reorder | A **plugin** previews CSV files as a table |
| ![Jump to a folder](docs/screenshots/palette.png) | ![Duplicates](docs/screenshots/duplicates.png) |
| **Ctrl+P**: jump to the folders you use | **Duplicates**: mark the extra copies, delete them |
| ![Git status in the panel](docs/screenshots/git.png) | ![Diff with HEAD](docs/screenshots/diff.png) |
| **Git**: changed (yellow), staged (blue), new (green), ignored (dim) | **Diff with HEAD** (Ctrl+Shift+G) / **compare files** (Ctrl+Shift+F3) |
| ![Local model settings](docs/screenshots/local-ai-settings.png) | ![A local model's answer](docs/screenshots/local-ai-answer.png) |
| **Local models**: LM Studio or Ollama, the downloaded models listed, Test | **Ctrl+I** answered by Qwen3.5 9B in LM Studio, nothing sent anywhere |
| ![Windows services](docs/screenshots/services-windows.png) | ![Processes](docs/screenshots/processes.png) |
| **Services** on Windows, filtered as you type | **Processes**: CPU, memory, ports, command lines |
| ![Devices on Windows](docs/screenshots/devices-windows.png) | ![Virtual machines and WSL](docs/screenshots/virtual-machines.png) |
| **Devices**: disks and their drives, safely remove | **Virtual machines**: WSL, Hyper-V, VirtualBox, libvirt |

On Linux:

| | |
|---|---|
| ![Linux services](docs/screenshots/services-linux.png) | ![Processes on Linux](docs/screenshots/processes-linux.png) |
| **Services**: systemd units, system and user, filtered as you type | **Processes**: CPU, memory, ports, command lines |
| ![Devices on Linux](docs/screenshots/devices-linux.png) | ![Virtual machines on Linux](docs/screenshots/virtual-machines-linux.png) |
| **Devices**: disks, LUKS, Btrfs, mount and eject | **Virtual machines**: libvirt, VirtualBox, Incus, Multipass, Vagrant |
| ![Local model settings on Linux](docs/screenshots/local-ai-settings-linux.png) | ![A local model's answer on Linux](docs/screenshots/local-ai-answer-linux.png) |
| **Local models**: LM Studio or Ollama on Linux | **Ctrl+I** on a systemd service, answered by Qwen3.5 9B in LM Studio from its status and journal |

![Disk usage treemap](docs/screenshots/disk-usage.png)

**Disk usage** (Ctrl+Shift+U): every file and folder is a tile sized by the space it takes. Enter opens a folder, Backspace goes back, G shows the item in the file panel.

## Plugins

Plugins are JavaScript files in the `plugins` folder next to the settings:

- Linux: `~/.config/twinfm/plugins`
- Windows: `%AppData%\twinfm\plugins`

TwinFM includes the JavaScript engine ([goja](https://github.com/dop251/goja)), so there is nothing to install. A plugin can:

- add commands to the **Plugins** menu, with hotkeys;
- preview its own file types in quick view and F3;
- use the panels (folder, files, selection), dialogs, local files and external programs.

```js
twinfm.plugin({ name: "Hello", version: "1.0" });

twinfm.command({
  id: "count", title: "Count selected", keys: "Ctrl+Alt+H",
  run: function (ctx) {
    twinfm.message(ctx.panel.selected.length + " item(s) selected");
  }
});

twinfm.previewer({
  extensions: ["log"],
  preview: function (file) {
    var lines = twinfm.fs.readText(file.path).split("\n");
    return { text: lines.filter(function (l) { return /ERROR/.test(l); }).join("\n") };
  }
});
```

**Plugins → Manage plugins** opens the plugin manager, where you can:

- turn plugins on and off;
- reload them after editing;
- see a plugin's errors and log;
- install examples: a CSV table preview, a JSON formatter and file tools;
- open the full **API reference**.

![Plugin manager](docs/screenshots/plugins.png)

## Download

Get the latest version from [Releases](../../releases/latest):

- **Linux** (x86-64): `TwinFM-…-x86_64.AppImage` is one file: make it executable (`chmod +x`) and run it; OpenGL and X11 or Wayland come from the system, as for any desktop program.
- **Linux** (x86-64): `twinfm-…-linux-amd64.tar.gz`. Unpack it and run `./install.sh` to install TwinFM for your user (`~/.local/bin` and an application menu entry; `./install.sh --system` installs for everyone, `--uninstall` removes it). Or simply run `./twinfm`.
- **Arch Linux**: `packaging/aur/twinfm-git/PKGBUILD` builds a package from the latest source: `makepkg -si` in that folder (needs `go` and `git`).
- **Windows** (x86-64): `twinfm-…-windows-amd64.exe` is portable: download and run, nothing to install. The `.zip` has the same program with the license. The exe is not signed yet, so Windows may warn about an unknown publisher on the first start.
- **Windows with [Scoop](https://scoop.sh)**: `scoop bucket add twinfm https://github.com/Gadzhik/twinfm`, then `scoop install twinfm` (adds `twinfm` to PATH and a Start menu entry; `scoop update twinfm` updates it).

`twinfm <folder>` opens that folder in the left panel. **Help → Check for updates** looks for a newer release; **Help → About** can turn on a daily check at start (off by default).

Optional tools:

- `ffmpeg` / `ffprobe` show video frames and media information;
- `ffplay` plays audio;
- `git` shows git status, history and branches in the panels;
- `rclone` opens cloud storage (Google Drive, OneDrive, Dropbox…).

Every push to `main` is built too: the binaries are in the run's artifacts on the [Actions](../../actions) tab.

## Building

```sh
make linux        # bin/twinfm
make windows      # bin/twinfm.exe, cross-compiled with MinGW (mingw-w64-gcc / gcc-mingw-w64)
make dist         # release archives in dist/ (after both builds)
make appimage     # dist/TwinFM-<version>-x86_64.AppImage from bin/twinfm (needs appimagetool)
make test
```

Building needs Go (see `go.mod`) and a C compiler, because Fyne and the PDF renderer use cgo.

- **Linux**: you also need the OpenGL, X11 and Wayland development packages. On Debian/Ubuntu: `libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev wayland-protocols`.
- **Windows**: you can also build natively with MSYS2/MinGW gcc: `go build -ldflags -H=windowsgui ./cmd/twinfm`.

## Settings

TwinFM keeps its settings in `~/.config/twinfm/config.json` (on Windows: `%AppData%\twinfm`). It never saves passwords. An Anthropic API key entered in AI → Claude (AI) settings is kept in the system keyring (Secret Service on Linux, Credential Manager on Windows); TwinFM also uses `ANTHROPIC_API_KEY` or the sign-in of `ant auth login`.

## Translations

The interface texts are in English in the code; `internal/ui/i18n/<language>.json` maps them to another language (`ru.json` is Russian). Plural forms of nouns are entries like `"plural:file": "файл|файла|файлов"` (for 1, 2–4 and 5+). `go test ./internal/ui -run TestTranslations` lists every text without a translation. To add a language, copy `ru.json`, translate it and add the language to `Languages` in `internal/ui/i18n.go`.

## License

TwinFM is free software under the [GNU Affero General Public License v3.0](LICENSE) (AGPL-3.0-only). The PDF preview uses [MuPDF](https://mupdf.com) through [go-fitz](https://github.com/gen2brain/go-fitz), which are licensed under the AGPL as well. Other dependencies use permissive licenses (BSD, MIT, Apache 2.0). The list of towns that names where a photo was taken comes from [GeoNames](https://www.geonames.org) under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
