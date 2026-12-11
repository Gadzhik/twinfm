# TwinFM user guide

*Русская версия: [guide.ru.md](guide.ru.md)*

TwinFM is a dual-pane file manager for Linux and Windows. You work with the keyboard: one panel is active, the other is where files go when you copy or move them. Everything here is also in the menus, and **F1** lists every shortcut. **Ctrl+Shift+P** finds any command by its name.

You can open this guide in the program: **Help → User guide**.

Contents: 1. The window · 2. Moving around · 3. Selecting files · 4. File operations · 5. Viewing and editing · 6. Searching · 7. Archives · 8. Network and clouds · 9. Git · 10. Claude (AI) · 11. Tools: containers, services, processes, devices, logs · 12. Terminal, command line and tasks · 13. Settings, hotkeys and user commands · 14. Plugins · 15. Language · 16. Questions

## 1. The window

- **Two panels**, each with **tabs**, an **address bar** on top and a **status line** below: the selection, free space and, in a git repository, the branch.
- The **command line** under the panels runs commands in the active panel's folder.
- The **function key bar** at the bottom: F2 Rename, F3 View, F4 Edit, F5 Copy, F6 Move, F7 New folder, F8 Delete, F9 Terminal, F10 Quit. You can click the keys too.
- Viewers, editors and tools (services, processes and others) open **inside a panel**, not in separate windows. **Esc** closes them, **F11** stretches one over both panels.

## 2. Moving around

| Key | Action |
|---|---|
| Enter, double-click | open a folder, archive or file |
| Backspace, ← | parent folder |
| Tab | switch panels |
| Alt+← / Alt+→ | history back / forward |
| Ctrl+L | type an address (a path, or `sftp://…`, `smb://…`, `s3://…`) |
| Ctrl+P | jump to a folder, bookmark or tab |
| Ctrl+D, Alt+F1 / Alt+F2 | drives and bookmarks |
| Ctrl+B | bookmark the current folder |
| Ctrl+. | the same folder in the other panel |
| Ctrl+← / Ctrl+→ | open the folder under the cursor in the other panel |
| Ctrl+U | swap the panels |
| Ctrl+T / Ctrl+W | new tab / close tab; Ctrl+Tab switches tabs |
| Ctrl+↑ | open the folder under the cursor in a new tab |
| Ctrl+H | show hidden files |
| Ctrl+G | thumbnails or list |
| Ctrl+F3…Ctrl+F6 | sort by name, extension, date, size |
| Ctrl+R | refresh |

**Ctrl+P** remembers the folders you open and ranks them by how often and how recently you used them. Type parts of the path: `proj aur` finds `~/Projects/aurora`.

## 3. Selecting files

- **Insert** selects the file and moves down; **Space** selects too, and for a folder calculates its size.
- **Shift+arrows**, **Ctrl+click** and **Shift+click** select ranges.
- **+** selects by mask (`*.jpg`), **-** deselects, **\*** inverts. **Ctrl+A** selects all, **Ctrl+Shift+A** clears.
- **Typing letters** filters the list as you type; **Esc** clears the filter.

Commands work on the selection, or on the file under the cursor when nothing is selected.

## 4. File operations

| Key | Action |
|---|---|
| F5 / F6 | copy / move to the other panel |
| F2 | rename; **Ctrl+M** renames many files by a mask |
| F7 | new folder |
| F8, Delete | to the trash / Recycle Bin; **Shift+Delete** deletes permanently |
| Ctrl+C, Ctrl+X, Ctrl+V | copy, cut and paste files between folders (other programs get the paths as text) |
| Ctrl+Shift+C | copy full paths |
| Alt+Enter | properties and permissions |
| Ctrl+K | checksums (MD5, SHA) |
| Ctrl+Shift+F3 | compare two files side by side |
| Ctrl+F2 | compare the two folders; **Ctrl+Shift+S** synchronizes them |
| Ctrl+Shift+U | disk usage: what takes the space |
| Ctrl+Shift+D | find duplicate files by content |
| Alt+Shift+P | convert pictures: size, format, rotation |

**Copying and moving** work between any two places: disks, archives, SFTP, FTP, WebDAV, SMB, S3 and clouds. The dialog shows progress and speed; you can pause and cancel. When a file already exists, TwinFM asks: overwrite, skip, keep both, or the same for all.

**The queue**: press **F2** in the copy or move dialog to queue the operation instead of starting it. Queued operations run one after another. **Ctrl+J** lists them: Space pauses, Del cancels, Ctrl+↑/↓ reorders.

**Drag and drop** works between the panels, onto folders and from other programs. A menu asks copy, move or queue; hold Shift to move, Ctrl to copy.

**Batch rename** (Ctrl+M) uses masks: `[N]` name, `[E]` extension, `[C]` counter, `[D]` date, plus regular expressions and case changes. You can also describe the new names in words and let Claude propose them; you see the preview before anything is renamed.

## 5. Viewing and editing

- **F3** views a file. Text with syntax colours and search (Ctrl+F); hex (H); Markdown rendered; images (Z zoom, F full screen, I EXIF data, ←/→ next picture); PDF; video and audio with tags.
- **JSON, YAML and TOML** show as a tree: ←/→ close and open, E / C expand or collapse everything, Ctrl+C copies the path of a value, T shows the text.
- **SQLite databases** open as tables. Enter opens a table, Ctrl+Enter runs the SQL you type, Ctrl+I turns a question in plain words into SQL. TwinFM never writes to the database; when another program has it open, it reads a copy.
- **Ctrl+Q** turns on **quick view**: the other panel shows the file under the cursor as you move.
- **F4** edits in the built-in editor (with a Markdown preview), or in an external editor you choose in **Commands → Editor…**. nvim, Helix and nano run inside the panel.
- **Shift+F3** follows log files like `tail -f`: several files at once, errors and warnings in colour, a text and a level filter, Ctrl+End to follow the end.

## 6. Searching

- **Typing in a list** filters it: in the panels, and in the services, processes and other tool views. Esc clears.
- **Ctrl+F / Alt+F7** searches files by a name mask and by content.
- **Ctrl+P** jumps to folders, bookmarks and tabs; **Ctrl+Shift+P** runs a command by its name (or type `>` in Ctrl+P).
- In the viewer, **Ctrl+F** searches the text (Enter next, Shift+Enter previous).

## 7. Archives

- **Enter** on an archive opens it like a folder: zip (and jar, docx, epub), tar, tar.gz, tar.bz2, tar.xz, 7z and rar.
- You can **write into** zip and tar archives: copy files in, delete, rename, edit files inside.
- **Alt+F5** packs the selection into zip, 7z or tar.gz. zip and 7z can have a password (AES-256); 7-Zip and other programs open them.
- **Alt+F9** extracts to the other panel (also in the Files menu).
- Archives with a password ask for it when you open them; a wrong password is said so.

## 8. Network and clouds

- **Ctrl+N** opens the connect dialog: **SFTP** (keys, ssh-agent or a password), **FTP/FTPS**, **WebDAV**, **SMB** and **S3**. You can save connections.
- You can also type addresses in the address bar (Ctrl+L): `sftp://user@host/path`, `smb://host/share`, `s3://endpoint/bucket`.
- SFTP checks the server's key against `known_hosts` and shows the fingerprint for a new server.
- On an SFTP panel the **command line runs on the server**, with live output; **Alt+Shift+J** follows the server's system journal.
- **Ctrl+Shift+N** opens **cloud storage** through [rclone](https://rclone.org): Google Drive, OneDrive, Dropbox, S3 and others. Install rclone and set up your clouds with `rclone config` first; TwinFM tells you how.
- Passwords are never saved.

## 9. Git

In a git repository the panels colour changed, staged, new and ignored files, and the status line shows the branch.

| Key | Action |
|---|---|
| Ctrl+Shift+G | diff of the file with HEAD |
| Ctrl+Shift+Insert | stage / unstage |
| Alt+Shift+G | stage by parts (single changes of a file) |
| Ctrl+Shift+K | commit; Ctrl+I there lets Claude write the message |
| Ctrl+Shift+L | history of a file |
| Alt+Shift+B | blame: who changed each line, and Claude explains why |
| Alt+Shift+S | stashes |
| Alt+Shift+M | resolve merge conflicts: O ours, T theirs, B both |
| Ctrl+Shift+B | switch or create a branch |
| Alt+Shift+R | Claude reviews the next commit |

Pull and push are in the **Git** menu. When git does not know your name and e-mail yet, the commit dialog asks for them and saves them for that repository (or for all, if you tick the box).

## 10. Claude (AI)

TwinFM can ask Claude, Anthropic's AI, about your files. It uses the Anthropic API with **your own account**, and **asks before anything is sent**, showing what and how much.

- **AI → Claude (AI) settings**: the API key (kept in the system keyring: Credential Manager on Windows, Secret Service on Linux) and the model. TwinFM also uses `ANTHROPIC_API_KEY` or the sign-in of `ant auth login`.
- **Ctrl+I** asks about the file, the selection or the folder (for a folder only its list of files is sent). The answer opens in the other panel; you can ask follow-up questions.
- In the **command line**, type `?` and a task in plain words, for example `? find big log files`. Claude proposes a command; you see it and decide whether to run it.
- Claude also writes **commit messages**, **reviews** changes, explains **why a line was changed** (blame), resolves **merge conflicts**, proposes **file names**, turns questions into **SQL**, and in the tools explains what a process, a service or a container's problem is.

## 11. Tools

All tools open in a panel, filter as you type, and close with Esc. **Ctrl+I** asks Claude about the item under the cursor.

- **Containers** (Ctrl+Shift+O), Docker or Podman: Enter log, S start / stop, R restart, P pause, T shell inside, F the container's files as a folder, 2 images, 3 volumes, Del remove.
- **Services** (Ctrl+Shift+Y), systemd on Linux and Windows services: Enter journal (on Windows the service's events), F3 status, Ctrl+S start / stop, Ctrl+R restart, Ctrl+E enable or disable (on Windows automatic or manual start). Starting and stopping system services needs an administrator: Windows shows its UAC prompt, Linux asks for the password.
- **Processes** (Ctrl+Shift+E): CPU, memory, ports and command lines. Type `:8080` to see who listens on a port. Enter opens the program's folder, Del ends a process, Shift+Del kills it.
- **Devices** (Alt+Shift+D): disks and USB drives. On Linux M mounts, U unmounts, E ejects; on Windows E safely removes a USB drive, a disc image or a CD.
- **System journal** (Alt+Shift+J): `journalctl -f` here or on an SFTP server.
- **Disk usage** (Ctrl+Shift+U): a treemap of what takes the space. G shows an item in the panel.
- **Duplicates** (Ctrl+Shift+D): Space marks, M marks all the extra copies, Del deletes the marked ones.

## 12. Terminal, command line and tasks

- **F9** shows the terminal below the panels, in the active panel's folder; **Ctrl+Shift+T** opens another tab. Choose the shell in the list: bash, zsh, fish or nu on Linux; PowerShell 7, Windows PowerShell, cmd, Git Bash or WSL on Windows. **Shift+F9** opens your system terminal.
- **Ctrl+E** focuses the command line. Commands run in the active panel's folder (on the server, for an SFTP panel).
- **Project tasks** (Ctrl+Shift+R) lists what a project can run: make, npm / pnpm / yarn scripts, go, cargo, just, Taskfile and compose. Enter runs a task with the output in the other panel, Ctrl+Enter runs it in the terminal.

## 13. Settings, hotkeys and user commands

- Settings are kept in `~/.config/twinfm/config.json` on Linux and in `%AppData%\twinfm` on Windows.
- **Commands → Configure hotkeys…** changes any shortcut.
- **Commands → Edit user commands…** adds your own commands with hotkeys. In the command, `%p` is the folder, `%n` the name, `%f` the full path, `%s` the selection, `%o` the other panel's folder, `%O` the path under the other panel's cursor. Example: `git -C %p log --oneline -20`.
- **View** switches the theme (dark or light), the icons (system or built-in) and the language.

## 14. Plugins

Plugins are JavaScript files in the `plugins` folder next to the settings. They add commands with hotkeys and previews for your own file types; nothing has to be installed. **Plugins → Manage plugins** turns them on and off, reloads them, shows their errors and installs examples; **Plugins → Plugin API reference** describes everything a plugin can use.

## 15. Language

TwinFM speaks **English** by default. **View → Language…** switches to Russian, or to the system language; the new language is used after a restart.

## 16. Questions

**Where are my settings and bookmarks?** In the settings folder above; copy it to move them to another computer.

**Is anything sent to the internet?** Only when you connect to a server, or when you ask Claude and agree to send.

**A shortcut does nothing.** Another program may take it (for example a graphics card overlay taking Alt+F9). Use the menu, or give the command another key in Configure hotkeys.

**How do I report a problem?** On [GitHub](https://github.com/Gadzhik/twinfm/issues). Help → About shows the version.
