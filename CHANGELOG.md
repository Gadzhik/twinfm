# Changelog

## Unreleased

- **Local models** (AI → AI settings → Local model): every AI feature also works with a model on your computer in LM Studio, Ollama or another OpenAI-compatible server (llama.cpp, vLLM, Jan…): free, private, offline. Presets for LM Studio and Ollama, the downloaded models listed (loaded first, which see pictures, which make embeddings), a Test button, the context size taken from the server; nothing is asked before sending to a model on this computer. Thinking models show "… is thinking" while they think and their thoughts stay out of the answer; JSON answers use the server's schema support with fallbacks and are checked; long material is shortened to the model's context
- **Pictures for models that see**: Ctrl+I on pictures sends them (downscaled to 1024 px), and batch rename by description looks at the photos themselves
- **Summary in quick view** (Alt+Shift+I): a few lines on the file under the cursor, pictures and folders too, following the cursor
- **Search by meaning** (Alt+Shift+F, local embedding model): a question in words finds the closest files of the folder (text, code, Markdown, Word/OpenDocument, PDF, other files by name); the index is kept in the cache and updated for what changed
- **Write a script** (Alt+Shift+W): PowerShell, Python, Bash or cmd from a task in words; saved only on Save, never over a file; run in the terminal or on the SFTP server only on the button
- **Organize files** (Alt+Shift+O): "photos into folders by year" becomes a checked list of new folders, moves, copies, renames and moves to the trash inside the folder; only the ticked ones are done, nothing is overwritten or deleted for good
- **Virtual machines** (Alt+Shift+V): WSL distributions, Hyper-V (listed as administrator with Ctrl+H), VirtualBox and libvirt machines; start, stop, save, connect (a WSL shell in the terminal, vmconnect, virt-viewer), a WSL distribution's files in the panel, ask the AI
- `docker://name/path` and `podman://name/path` in the address bar open a running container's files
- F1 has a User guide button
- **User guide** in English and Russian ([docs/guide.md](docs/guide.md), [docs/guide.ru.md](docs/guide.ru.md)), also built into the program: Help → User guide opens it in the interface's language. A Russian README ([README.ru.md](README.ru.md))
- **English by default**: the interface no longer follows the system language unless you choose View → Language → System
- **Claude (AI)**, through the Anthropic API. Nothing is sent before you agree; sign in with `ant auth login`, set `ANTHROPIC_API_KEY`, or enter an API key in AI → Claude (AI) settings (kept in the system keyring, not in the config file). Opus 5.5 by default; Sonnet or Haiku in the settings
  - **Ask Claude about files** (Ctrl+I): the selection, the file under the cursor or the current folder go along with the first question, and the answer streams into the other panel as Markdown. Follow-up questions, quick questions (explain, find problems, summarize), copy the answer
  - **Commands from plain words**: type `?` and a task in the command line ("? find files over 100 MB not changed for a year"); Claude proposes one command for your system and shell, explains it and says whether it only reads, changes files or is dangerous. You can edit it, put it into the command line, copy it or run it in the terminal; nothing runs by itself, and a dangerous one runs only with its button. Only the task, the folder's path and the selected names are sent
  - **Commit messages**: "Write with Claude" (Ctrl+I) in the commit dialog writes the message from the staged changes, in the style of the repository's recent commits
- **Containers** (Ctrl+Shift+O, menu Admin): the Docker or Podman containers in a panel, running ones first, refreshed every 3 seconds. Start / stop (S), restart (R), pause (P), remove a stopped one (Del), a shell inside it in the terminal (T), details (F3), and its log followed live (Enter). Ctrl+I asks Claude about the container: its settings without the environment variables (they often hold passwords) and the end of its log
- **Services** (Ctrl+Shift+Y, menu Admin; Linux with systemd): the system's or your own (Ctrl+U) services, failed first, then running; type to filter by name or description. Start / stop (Ctrl+S, stopping asks first), restart (Ctrl+R), enable / disable (Ctrl+E), status (F3), the journal followed live (Enter). systemd asks for the password itself when a system service needs it. Ctrl+I asks Claude about the service with its status and the end of its journal
  - **On Windows**: the Service Control Manager's services, read through its API every 3 seconds (no command is run for the list). Ctrl+E switches between automatic and manual start; Enter follows the service's events in the System and Application logs instead of the journal; F3 shows its program, account, start type, dependencies and last exit code. When starting or stopping needs an administrator, Windows asks (UAC) and an elevated PowerShell does it
- **Processes** (Ctrl+Shift+E, menu Admin; Linux, Windows, macOS): every process with its CPU, memory, the ports it listens on and its command line, refreshed every 3 seconds; sort by a column, type to filter by name, command, user, PID or `:port` ("who listens on 8080?"), only mine (Ctrl+U). Del asks the process to quit, Shift+Del kills it at once (both after asking; never TwinFM itself); F3 shows its parents and children; Enter opens its program's folder; Ctrl+I asks Claude what it is
- **Archives with a password and 7z**: Alt+F5 packs into zip, 7z or tar.gz; zip and 7z can have a password (AES-256; zip in WinZip's format, which 7-Zip, WinRAR and most programs open). Entering an archive whose files or names are protected asks for the password (again when it is wrong) and keeps it for the session only; the same for Alt+F9 extraction. Password-protected zip (AES and the old `zip -e` kind), 7z and rar are read; files added into an encrypted zip are encrypted too. The 7z writer is TwinFM's own (LZMA2, one solid block); names in it stay readable
- **Devices** (Alt+Shift+D, Linux): disks and what is on them (partitions, LUKS, LVM) with size, file system, label and mount points, refreshed every 3 seconds; Enter opens a partition in the other panel, mounting it first through udisks (no root); M / U mount and unmount, E ejects a removable disk (unmounts all of it and powers it off), after moving panels off it; a system disk is never ejected; Ctrl+I asks Claude about the list (without UUIDs)
  - **On Windows** (no lsblk): each disk with its model and bus, then its drive letters with label, file system, size and free space; CD drives and mounted disc images apart. Windows mounts drives itself, so there is no M / U; E is "Safely remove": a USB drive is ejected as the notification area does (Windows says which program keeps it busy), a disc image is detached, a CD drive opens its tray
- **Logs**: Shift+F3 on several selected files follows them all at once, each line with its file's name; a level filter (all / warnings and errors / errors only) next to the text filter; a log rotated by renaming (logrotate's default) is noticed and the new file is read from its start. **System journal** (Alt+Shift+J): `journalctl -f` of every unit or one, by level, from the last lines, the last hour, today or this boot, kernel only, the system's or your session's; on a panel connected over SFTP it follows the server's journal
- **Pictures**: photos show the right way up everywhere (viewer, quick view, thumbnails) as their EXIF orientation says; I in the picture viewer shows the EXIF data (camera, date, exposure, GPS); Alt+Shift+P converts the selected pictures into the other panel: fit into a width/height, JPEG/PNG/GIF/BMP, JPEG quality, rotation; existing files are skipped and EXIF (GPS included) is not copied
- **Batch rename by description** (Ctrl+M): describe the new names in words ("photos as 2024-05-01 Trip 01.jpg by date"); Claude gets the names with sizes and dates and its names show in the preview, checked for duplicates and slashes like any other; changing the mask goes back to the rules
- **Review by Claude**: Ctrl+I in a comparison (Ctrl+Shift+F3, the git diff, history, staging by parts) sends the change as a unified diff and asks for a review: bugs, missed edge cases, security, what reads wrong. Alt+Shift+R reviews what the next commit would hold: the staged changes, or every change when nothing is staged
- **Container images and volumes** (2 and 3 in the containers view, 1 goes back): images with their size, age and the containers made from them, unnamed leftovers of older builds marked; volumes with the containers mounting them. Del removes what nothing uses (after asking; a volume's data is lost and the question says so), U pulls an image again with the output in the panel, F3 shows the details, Ctrl+I asks Claude what can be cleaned up
- **Files of a container** (F in the containers view): a running container's files open in the panel next to the list, as a folder like any other: browse, view (F3), edit, copy to and from it (F5), create folders, rename and delete. Listing needs a shell in the container; contents go through `docker cp` / `podman cp`, links followed
- **Commands on a server**: with a panel on a server connected over SFTP, the command line runs the command there, in the panel's folder, over the same SSH connection; the output streams into the other panel (`tail -f` and `journalctl -f` included), closing it stops the command, and the panel is reloaded when it ends. `?` tasks for Claude are written for the server, and "Run on the server" runs them there
- `twinfm sftp://user@host/dir` opens the connect dialog filled in
- Fixed: on the first connection to a server, the "Connecting…" progress could cover the question about the host key and leave the window stuck
- **Merge conflicts** (Alt+Shift+M on a conflicted file): each conflict as our side, the base (when git wrote it, `merge.conflictStyle diff3`) and their side, with the result below; O takes ours, T theirs, B both, R brings the markers back, the result can be typed; Ctrl+I asks Claude to resolve the conflict (the file around it is sent) and to say what each side changed. Ctrl+S saves, and once every conflict is resolved stages the file, which tells git it is resolved
- **Staging by parts** (Alt+Shift+G on a file): the changes not staged yet side by side with the index; S stages the change under the cursor (the file itself is left alone), I switches to what is staged, where U takes a change back out; a new file emptied of staged changes leaves the index again
- **Git stash** (Alt+Shift+S): the repository's stashes in a panel; N puts the changes aside with a message (new files too, if wanted), Enter shows what a stash holds as a coloured patch, A applies it, P applies and removes it, Del removes it after asking
- **Git blame** (Alt+Shift+B on a file): every line with the commit, date and author that last changed it (renames followed, lines not committed yet marked); Enter shows what that commit changed in the file, Ctrl+I asks Claude why the line was changed, with the commit's message and patch
- **Project tasks** (Ctrl+Shift+R, or `!` in the palette): what the project in the current folder can run, found in it and in the folders above up to the repository's root: make targets (with their `##` descriptions), package.json scripts (npm, pnpm, yarn or bun by the lock file), go build / test / vet, cargo, just recipes, Taskfile tasks, docker compose. Enter runs the task with its output in the other panel (errors coloured, "done in 9.2 s" or a red "failed: exit status 2", Ctrl+I asks Claude what went wrong; closing it stops the task and everything it started); Ctrl+Enter runs it in the terminal. The last task comes first
- Ctrl+Enter in the palette (Ctrl+P) opens in the other panel again
- **SQLite databases** (F3 on a database file, found by its content, not its name): tables with row counts and views on the left, rows in a grid; type SQL and Ctrl+Enter, or write a question in plain words and press Ctrl+I: Claude gets the schema (not the rows) and writes the query, which runs at once with its explanation. Always read-only: the file is opened so that nothing can write to it. Ctrl+C copies the rows as tab-separated text, F3 shows the schema
- **JSON, YAML and TOML as a tree** in the viewer (F3): opens as a tree with keys in the file's order; arrows move, open and close, E / C expand / collapse all, Ctrl+C copies the jq-style path of the value (`.services.web.image`). Several YAML documents in one file, anchors and aliases, TOML tables and arrays of tables. T shows the text, R the tree again; a file that does not parse opens as text with the error in the status line
- **Follow a log** (Shift+F3), like `tail -f`: new lines come in as the file grows, errors red and warnings yellow, a filter (text or regular expression), pause, and truncated or rotated files are read again from the start; terminal colour codes are removed. Ctrl+I sends the lines in view to Claude to find what went wrong
- Escape closes dialogs even when nothing in them has the focus; the commit dialog asks for the author's name and e-mail when git does not know them
- Windows: a Scoop bucket in this repository (`scoop bucket add twinfm https://github.com/Gadzhik/twinfm`, then `scoop install twinfm`), updated by each release; winget manifests ready in `packaging/winget`
- Fixes: the command palette ranks the best match of the first letter ("dup" finds Find duplicates first); git history names the file as it was called in old commits; cloud tabs no longer show a double colon
- Cloud storage through rclone (Network → Cloud storage, Ctrl+Shift+N): every remote of the rclone config (Google Drive, OneDrive, Dropbox, S3, Mega, pCloud…) opens as a folder; the clouds are also in the drives menu (Ctrl+D) and can be bookmarked. TwinFM runs `rclone rcd` in the background, on 127.0.0.1 with a random password, and stops it on exit. Needs rclone; without it the dialog says how to get it
- Git history (Ctrl+Shift+L): the commits that changed the file or folder under the cursor (renames followed); Enter shows what a commit changed in the file, C the whole commit. Switch or create branches (Ctrl+Shift+B), pull (fast-forward only) and push (sets the upstream of a new branch) from the Git menu; git never waits for a password in an invisible terminal
- Russian interface. View → Language chooses English, Russian or the system language (applied at the next start)
- Git in the panels: in a git work tree file names are coloured (changed yellow, staged blue, new green, ignored dimmed, conflicts red) and the status line shows the branch, ahead / behind and the number of changes. The Git menu (and the context menu) stages and unstages (Ctrl+Shift+Insert), commits (Ctrl+Shift+K), discards changes and compares a file with HEAD (Ctrl+Shift+G); turn it off with Git → Show git status in panels. Needs the `git` command
- Compare files (Ctrl+Shift+F3): two files side by side, the changed words marked; N / P jump between changes, Alt+← / Alt+→ copy a change to the other side, Ctrl+S saves. Compares the file under the cursor with the other panel's file, or two selected files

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
