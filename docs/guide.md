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
- **Reading mode**: the viewer (F3) stretched with F11 hides the menu, the toolbar, the command line, the F-keys and its own header, leaving the text alone; move the mouse to the top or the bottom edge and they float over the text until it leaves them (the top bar has a **Menu** button). **Esc** or **F11** leaves it. Editors keep their bars.
- **Text size**: **Ctrl+=** / **Ctrl+-** (or **A+** / **A−**) in the editor and the viewer, **Ctrl+0** the usual size; it is kept for the next files. The interface's font and size: View → Text: font and size. The built-in font is Noto Sans Medium: Fyne's thinner Noto Sans Regular, drawn without hinting, looks blurred on many screens (it can still be chosen, or a .ttf/.otf file).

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
| Alt+Shift+P | convert pictures: size, format, rotation (HEIC and AVIF too, with libheif, ImageMagick or ffmpeg installed: Go has no decoder for them) |

**Copying and moving** work between any two places: disks, archives, SFTP, FTP, WebDAV, SMB, S3 and clouds. The dialog shows progress and speed; you can pause and cancel. When a file already exists, TwinFM asks: overwrite, skip, keep both, or the same for all.

**The queue**: press **F2** in the copy or move dialog to queue the operation instead of starting it. Queued operations run one after another. **Ctrl+J** lists them: Space pauses, Del cancels, Ctrl+↑/↓ reorders.

**Drag and drop** works between the panels, onto folders and from other programs. A menu asks copy, move or queue; hold Shift to move, Ctrl to copy.

**Batch rename** (Ctrl+M) uses masks: `[N]` name, `[E]` extension, `[C]` counter, `[D]` date, plus regular expressions and case changes. You can also describe the new names in words and let Claude propose them; you see the preview before anything is renamed.

## 5. Viewing and editing

- **F3** views a file. Text with syntax colours and search (Ctrl+F); hex (H); Markdown rendered (its pictures from the internet or a network share, `//server/…`, wait for a click on their address: loading one tells its server who reads the document and when, and Windows sends a share your password hash by itself); images (Z zoom, F full screen, I EXIF data with the place the photo was taken, ←/→ next picture); PDF; video and audio with tags.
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

## 10. AI: Claude or a local model

TwinFM's AI features work with Claude, Anthropic's AI, through the Anthropic API with **your own account**, or with a **local model** running on your computer in LM Studio, Ollama or any other OpenAI-compatible server. With Claude, or a model on another computer, TwinFM **asks before anything is sent**, showing what and how much; with a model on this computer nothing leaves it, so it does not ask.

- **AI → AI settings**: choose Claude or Local model. For Claude: the API key (kept in the system keyring: Credential Manager on Windows, Secret Service on Linux) and the model; TwinFM also uses `ANTHROPIC_API_KEY` or the sign-in of `ant auth login`. For a local model, see below.
- **Ctrl+I** asks about the file, the selection or the folder (for a folder only its list of files is sent). Pictures go along as pictures, for a model that sees them. The answer opens in the other panel; you can ask follow-up questions; Ctrl+1, Ctrl+2, Ctrl+3 ask the ready questions above the input.
- **Where and when a photo was taken**: Ctrl+I on a photo, then Ctrl+1 ("Where and when was it taken?"). The date, the camera and the GPS position come from the photo's EXIF, and the position is named (the nearest town, village or city district and which way from it, the region, the country, the nearest big city) from a list of the world's 172,000 places of 1,000 people or more (GeoNames) built into TwinFM, so it is not sent anywhere to be named (AI → **Places for photos** downloads a detailed list of every village and hamlet for a country or the whole world, kept in the cache folder); the model is told these are facts. Without a position the model guesses the place from what the photo shows (writing, buildings, nature) and says it is a guess. With Claude, the consent says that the place goes along. The same place is shown in the viewer's EXIF data (F3, then I).
- In the **command line**, type `?` and a task in plain words, for example `? find big log files`. The model proposes a command; you see it and decide whether to run it.
- **Summary in quick view** (Ctrl+Q, then Alt+Shift+I or the button in its header): a few lines on what the file under the cursor is, also for pictures and folders. Once on, it follows the cursor; summaries are kept for the session.
- **Write a script** (Alt+Shift+W): a task in words and a language (PowerShell, Python, Bash, cmd) give a script you read and edit. It is saved in the current folder only when you press Save (never over a file), and runs only when you press Run, in the terminal or on the SFTP server (Ctrl+Enter); how risky it is is said, as for commands. The language follows the task ("…in python") unless you chose one. Before it runs, here or on a server, the script is checked for syntax errors (bash -n, Python, PowerShell). **Ctrl+R** asks the model to fix it: a syntax error goes along as it is, otherwise you say what is wrong ("the table is printed twice"); the fixed script replaces the old one in the same dialog, with a note on what changed.
- **Organize files** (Alt+Shift+O): describe what to do with the folder ("put the photos into folders by year"). The model proposes new folders, moves, copies, renames and moves to the trash; TwinFM checks each one (nothing outside the folder, nothing overwritten, folders made before use) and shows them ticked. Only the ticked ones are done; nothing is deleted for good.
- **Search by meaning** (Alt+Shift+F, local models only): describe what you are looking for in your words, and the files closest in meaning come first, even without the same words: text, Markdown, code, Word and OpenDocument, PDF, and other files by their name. The folder is indexed once by an embedding model (nomic-embed comes with LM Studio) and then only what changed; the index is kept in the user cache folder.
- **Build a guide from links** (Alt+Shift+L): links to articles, `.md` or `.pdf` files, a git repository, or nothing (then the documentation of the folder in the panel) become one guide in **English and Russian**, as Markdown and PDF. Each article is kept **whole**; next to it goes its translation into the other language. See below.
- **Batch rename by description** (Ctrl+M) can look at the pictures themselves when a model sees them ("name the photos by what is in them"). It asks twice: first what each picture shows, with the pictures, then the names, from the text alone, each line saying what its own picture shows (asked at once, a small model let names slip to the photo after). A name given without its extension keeps the old one, and a name that is an example from your description word for word is pointed out in the note: a small model may take the example for the first photo's name. Checked with qwen3-vl-8b (some 40 s for five photos) and glm-4.6v-flash (slower, 1½–3 min, and more careful), on an RTX 3070 Ti.
- The model also writes **commit messages**, **reviews** changes, explains **why a line was changed** (blame), resolves **merge conflicts**, turns questions into **SQL**, and in the tools explains what a process, a service, a virtual machine or a container's problem is.

### Local models

1. Install [LM Studio](https://lmstudio.ai) (or [Ollama](https://ollama.com)) and download a model. On a graphics card with 8 GB, models of 3–9 billion parameters work well: for example Qwen3.5 9B (also sees pictures), Ministral 3B (fast), Qwen3-VL 8B (pictures); for search by meaning, **bge-m3** (`ollama pull bge-m3`, or search for it in LM Studio): it matches a Russian query with English files and back (8 of 8 in a test, where nomic-embed-text, which LM Studio has already, found 1 of 8; nomic is fine for English only). TwinFM picks a multilingual embedding model by itself when there is one.
2. Start the server: in LM Studio, Developer → Start server, or `lms server start`; Ollama runs it by itself.
3. In TwinFM, AI → AI settings → **Local model**; press **LM Studio** or **Ollama** to fill in the address, then **Refresh**. The lists show the downloaded models, loaded ones first; leave "the loaded model" to use whatever the server has loaded, or pick one (LM Studio loads it when asked). Pick a model for **pictures** and one for **search by meaning** if you have them. **Test** asks the model for one sentence.
4. **Context, tokens**: how much text the model takes at once. Left empty, TwinFM uses what the server loaded the model with; longer material is shortened, and the status bar says so.
5. **Reasoning**: automatic, with or without. *Without*: a reasoning model answers at once. Without a graphics card that is many times faster, and often no worse (see the table below); some models (DeepSeek R1, Inkling, gpt-oss) think anyway. Alt+Shift+T switches it from anywhere.

**Ollama on a graphics card with 8 GB**: Ollama's own context setting is often large (up to 256k), and then the model no longer fits the card and runs mostly on the processor, many times slower; TwinFM's Test says so. Set Ollama → Settings → Context length to 16k (on Linux: `OLLAMA_CONTEXT_LENGTH=16384` in the service's environment), and add the environment variables `OLLAMA_FLASH_ATTENTION=1` and `OLLAMA_KV_CACHE_TYPE=q8_0` (half the memory for the context) and `OLLAMA_MAX_LOADED_MODELS=1`, then restart Ollama. `ollama ps` should then say "100% GPU".

**On Linux.** *Ollama* runs as a system service (`ollama.service`, the models in `/var/lib/ollama`). Its settings are environment variables: `sudo systemctl edit ollama`, then under `[Service]` lines such as `Environment=OLLAMA_CONTEXT_LENGTH=16384`, `Environment=OLLAMA_FLASH_ATTENTION=1`, `Environment=OLLAMA_KV_CACHE_TYPE=q8_0`, `Environment=OLLAMA_MAX_LOADED_MODELS=1`, and `sudo systemctl restart ollama`; started by hand (`ollama serve`) it reads them from the shell instead. On Arch the `ollama-vulkan` package runs models on Intel and AMD graphics through Vulkan, integrated ones too (`ollama ps` says "GPU"); Nvidia has `ollama-cuda`, AMD `ollama-rocm`. *LM Studio* comes as an AppImage, which needs FUSE 2 (`fuse2` on Arch, `libfuse2` on Debian and Ubuntu); its command-line tool is `~/.lmstudio/bin/lms` (`lms server start`, `lms ps`, `lms unload --all`). LM Studio can keep its server running without its window (in its settings; it then runs as `lm-studio --run-as-service`), so TwinFM finds it after a restart. Both answer on 127.0.0.1 only unless you open them to the network.

**Which model** (TwinFM's tasks scored by code with `TestLiveCompare`, LM Studio on a laptop without a graphics card, Intel Core Ultra, 32 GB, December 2026: summary in Russian, a bash command, a script that must parse, sorting photos into folders, a rename, a picture):

| Model | Tasks passed | Time for all |
|---|---|---|
| **Ministral 3 14B Reasoning** (9 GB, sees pictures) | 6 of 6 | 4 min |
| **Gemma 4 E4B** (6 GB, sees pictures) | 6 of 6 | 8 min |
| **Ministral 3 3B** (3 GB, sees pictures) | 5 of 6 (rename) | 1.5 min |
| Qwen3.5 9B (sees pictures) | 5 of 6 (too slow to think without a GPU) | 17 min |
| gpt-oss 20B | 4 of 5 (lost a file in the plan) | 2.5 min |
| Gemma 4 26B A4B | 4 of 6 (too slow) | 22 min |
| Nemotron 3 Nano 4B | 3 of 5 | 3.5 min |
| Gemma 4 12B | 3 of 6 (too slow) | 28 min |
| LFM2 24B A2B, LFM2.5 1.2B | 2 of 5 | 1 min |
| Granite 4 H Tiny | 0 of 5 | 1.5 min |

Newer models, with and without thinking (the setting "Answer without thinking first"; December 13, 2026, same laptop):

| Model | Thinking | Without thinking |
|---|---|---|
| **Qwen3.8 27B** (18 GB, sees pictures) | 5 of 6, 17 min (the script timed out) | **5 of 6, 6 min** (the picture: "a red shape", without naming it) |
| Bonsai 27B (5 GB, sees pictures) | 1 of 6, 30 min | 4 of 6, 6 min (a script that does not parse, the rename) |
| DeepSeek R1 0528 Qwen3 8B | 2 of 5, 20 min | 3 of 5, 10 min (thinks anyway) |
| Inkling 2 Mini (18 GB, sees pictures) | 1 of 6, 35 min | 1 of 6, 34 min (thinks anyway) |

With a graphics card (`TestLiveCompare` on a Windows laptop, RTX 3070 Ti 8 GB, 32 GB, LM Studio, context 16384, December 13, 2026; a model larger than 8 GB runs partly on the processor):

| Model | Tasks passed | Time for all |
|---|---|---|
| **Ministral 3 14B Reasoning** (9 GB, sees pictures) | **6 of 6** | 1.5 min |
| **GLM 4.6V Flash** (8 GB, sees pictures) | **6 of 6** | 3 min |
| **Qwen3 VL 8B** (6 GB, sees pictures) | 5 of 6 (left a photo out of the plan) | **15 s** |
| gpt-oss 20B (text only) | 5 of 5 text tasks | 46 s |
| Gemma 4 E4B | 5 of 6 (a command for 6 files, not 5) | 1.5 min |
| Gemma 4 26B A4B | 5 of 6 (rename kept ".JPG") | 13 min |
| Qwen3.5 9B | 4 of 6 (an empty plan, rename) | 5.5 min |
| Gemma 4 12B | 4 of 6 (script, rename) | 6.5 min |
| Ministral 3 3B | 4 of 6 (a read-only command called "changes", rename) | 11 s |
| Bonsai 27B | 4 of 6 (summary, rename) | 9.5 min |
| Nemotron 3 Nano 4B | 3 of 6 | 30 s |

With 8 GB of video memory pick **Ministral 3 14B Reasoning**; **Qwen3 VL 8B** when speed matters more than the odd mistake.

Qwen4 35B A3B (37 GB) and Flint (24 GB) were not tried: they do not fit in 32 GB of memory beside the rest.

In Ollama the same model is `ministral-3:14b` (`ollama pull ministral-3:14b`, 9 GB): there it solved 5 of 6 in 3.5 min (the rename put Russian words in the names) and answered the settings' Test in 3 s. Pick **Ministral 3 14B Reasoning** when the computer has 16 GB of memory or more, **Ministral 3 3B** on a weaker one; both also see pictures. With a graphics card every model is many times faster (Qwen3.5 9B answers in seconds on 8 GB). The smallest models write scripts that do not parse: TwinFM checks a script before running it (bash -n, Python's and PowerShell's parsers) and says so.

Models that think before answering (Qwen3, for example) show "… is thinking" in the status bar; their thoughts are not shown in the answer. Answers in JSON (commands, renames, plans) are asked for with a schema when the server supports it, and checked. A key is only needed when the server asks for one.

### OSINT: open sources

**Alt+Shift+N** opens the OSINT panel: what open sources say about a photo or another file, a domain, an IP address, an e-mail address, a phone number, a user name, a file hash, a Bitcoin or Ethereum address or a MAC address.

- **On a photo** (the cursor on it): its date (and, apart from it, when a program last saved the file), camera, GPS position and what else the phone wrote (time zone, accuracy, height, which way the camera faced, speed, GPS time, with the camera's clock checked against it), a place written by name in XMP or IPTC (checked against the GPS), the place named from the list built into TwinFM, and buttons for the position: Map and What is here (OpenStreetMap in the browser), SunCalc (where the sun and the shadows were at that time: does the photo fit?), PeakVisor (the mountains seen from there). Below them: Sun and shadow; **Sky** (worked out here: day, twilight or night, the season, sunrise and sunset, the moon's phase and lit side, the planets and the brightest stars above the horizon; with the camera's direction, where the sun and the moon were from it); Satellite images; **Address** (asks a Nominatim server what OpenStreetMap has at the position: only on the button, at most once a second, the answers kept in the cache; `"address_service"` in the settings file names another server, `"off"` turns it off; data © OpenStreetMap contributors, ODbL). Reverse image search: Google Lens, Yandex Images, Bing, TinEye open in the browser; drop the photo onto the page (TwinFM uploads nothing). EXIF is read from JPEG, HEIC/HEIF/AVIF, WebP and PNG. When the EXIF has no date, the time in the file's name is shown, with what it means: phone cameras name photos by the local time (`IMG_20251202_065023`), Pixel by UTC (`PXL_…`), WhatsApp and Signal by when they saved the file. **The moon**: choose the phase seen in the photo and a year for the days the moon was like that (for a photo without a date).
- **A place and a time** typed (a photo from a messenger has no EXIF): `43.5855, 39.7231 2025-07-14 18:05`, or a place by its English name, `Sochi 2025-07-14 18:05` (`Paris, US …` for another of that name; `UTC+3` or `Europe/Moscow` after the time if it was not the place's own zone): the same buttons as for a photo with GPS (Sun and shadow, Sky, Satellite images, Address) and the moon's days, in the place's zone.
- **A domain, an IP, an e-mail** (type it, Enter): TwinFM looks up DNS (addresses, name servers, TXT), the registration (RDAP: when, until when, the registrar), mail (MX, SPF, DMARC: can mail be forged in its name), subdomains from certificate logs (crt.sh), and for an IP its owner (RDAP), reverse DNS and Shodan's free InternetDB (open ports, software, known vulnerabilities); from RIPEstat the network (prefix, AS and its holder), the abuse contact for reports and the place in the MaxMind GeoLite database (a guess, often the company's seat). For a domain also its hosting (the network of its address) and when the Internet Archive first and last saved it. Only the name or the address is sent, to rdap.org, crt.sh, internetdb.shodan.io, stat.ripe.net and web.archive.org, never to the target; no key is needed.
- **Visit the site** (a domain, on request): TwinFM opens the site as a browser would and adds where it redirects, the answer, title, server and software (meta generator, X-Powered-By), which protective headers it sends and which it lacks, the certificate (issuer, dates, names; whether it checks out) and robots.txt (the closed paths) and security.txt. Unlike the other lookups this connects to the site, which sees your address.
  - **Look-alike domains** (a domain, on request): the names made from it as squatters and phishers do — a letter left out, doubled or swapped, a key's neighbour, look-alike letters (0 for o, rn for m), a hyphen, "www" without the dot, other endings — and which of them exist: where each points and, from RDAP, when it was registered; one registered in the last 90 days is marked NEW. For your own domain or brand. Each name is asked of your DNS resolver (example.com: 75 names in 7 seconds); a found one is a link like any other finding.
  - **Related sites**: the page's analytics and advertising ids (Google Analytics UA- and G-, Tag Manager, AdSense, Yandex.Metrika), each with a PublicWWW search for other pages that have it, and the site's icon with its Shodan hash (`http.favicon.hash`) and SHA-256, with searches on Shodan and Censys for servers with the same icon. One owner's sites often share an id or an icon; a CMS's default icon matches thousands of unrelated ones. The certificate's other names are in the certificate line.
- **A user name** (`@name`): TwinFM does not search for it itself; Sherlock and Maigret do (hundreds of sites).
- **A phone number** (`+7 916 123-45-67`, `(202) 555-0123`; digits only is a number too, not a user name): TwinFM reads it **offline** from the numbering plans of Google's libphonenumber, nothing is sent: valid or not, the international and national forms, the country and area, the type (mobile, landline, toll-free, premium rate, VoIP), the carrier the range was given to (the number may have moved since) and the time zone. A number without "+" is read in the system's region (on Linux `LC_TELEPHONE`, else the language setting), and the report says which. Below are the sites for spam and caller ID, each opening its page for the number: a web search in all its formats, Zvonili and KtoZvonil (Russia and neighbours), SpamCalls, WhoCallsMe (USA, Canada), Sync.ME and Truecaller; a site that does not cover the number's country is not shown. TwinFM does not open them by itself. A number of any country is read: with "+" or "00" its code says the country; without, if it is not valid in the system's region, its digits are tried as an international number, then every country's plan, and when it is valid in several, all are listed.
- **Another file** (the cursor on it): its size, type and SHA-256, SHA-1 and MD5, computed here; VirusTotal, Hybrid Analysis and MalwareBazaar are searched by the hash (the file is not uploaded); ExifTool reads a document's metadata (author, program, dates). A **hash** typed in gets the same sites.
- **A Bitcoin or Ethereum address**: its network and type and whether its checksum is right (a typo shows), read offline. For a Bitcoin address **On the network** gives the balance, what it received in all, the number of transactions, unconfirmed ones and the date of the last, from blockstream.info (the address is sent there, nothing else); for Ethereum they are on Etherscan. Who owns an address is not on the network.
- **A MAC address**: offline, whether the maker gave it or software made it up (phones do, for each Wi-Fi network) and whether it is a group address; the maker is on MAC Lookup.
- More sites, each opening its page for the target where its address form was checked: GreyNoise, IPinfo and VirusTotal for an IP; urlscan.io, the Wayback Machine, crt.sh, Google Safe Browsing and VirusTotal for a domain; WhatsMyName for a user name. AbuseIPDB, SecurityTrails, Have I Been Pwned and MalwareBazaar open on their home page (type the target there).
- **What the fields mean**: under every report, each section and field that appears in it is explained once — what it is, where it comes from and, where it is often misread, what it does not prove (a geolocation is not where a person is, a CVE from Shodan is possible, not confirmed, and so on). The explanations are shown only: they are not saved with the report and not given to the AI.
- **Documents** (PDF, docx/xlsx/pptx, odt/ods/odp) opened in the OSINT panel show their metadata, read on this computer: author, who saved them last, company, manager, template, programs, dates, revision, custom properties, the authors of tracked changes and comments; in a PDF the Info dictionaries (compressed object streams too), the XMP and how many times it was saved over (earlier versions may still be inside). My data checks a folder's documents with its photos and saves Office and OpenDocument copies without the people and the company (name_clean.docx); the text, and so the authors of tracked changes and comments, stays. A PDF is not cleaned there.
- **AS numbers** (AS13335): the holder and the IPv4 and IPv6 blocks it announces (RIPEstat), with RIPEstat, bgp.tools and PeeringDB. **Companies** (ИНН 7707083893, ОГРН 1027700132195): the check digit and what the number encodes (the tax office or the year and region of the record), read offline, and the tax service's ЕГРЮЛ and Прозрачный бизнес to look the company up. The 12- and 15-digit numbers of persons and sole traders are not taken.
- **Save** (Ctrl+S in the OSINT panel): the report, with the tools' output, goes into the folder of the panel beside as osint-<target>-<date>.md (never over an existing file). Opening that file in the OSINT panel (Alt+Shift+N on it) takes the investigation up again: the target, its tools and the AI's questions work as before.
- **Sun, shadow and satellites** (a photo with a position): Mapillary and KartaView show street-level photos people took near the place, the Copernicus Browser its satellite images. **Sun and shadow** works out, here, where the sun was at the photo's time (the EXIF time has no zone, so it is taken in the nearest town's zone, summer time included) and the shadow a 1 m post cast; with an object's height and its shadow's length measured in the photo (any units, the same for both) it gives the two times of that day when the sun cast such a shadow — a check of the photo's time, or its time when EXIF has none. **Satellite images** lists the Sentinel-2 pictures of the place within ten days of the date with their cloud cover (Earth Search's free catalogue; the position and dates are sent there).
- **A video** (under the cursor, on this computer; needs FFmpeg): the **Video** section reads what the file says about itself — length, picture, when it was created, the camera and its software, the program that wrote it, and the position a phone writes, with the nearest town and a map. A video passed through a messenger or a social network has lost all of it. **Save key frames** saves six pictures spread over the video into a folder beside (osint-<name>-frames): search engines do not search by video, so open a frame in the OSINT panel and search for it by image.
- **Watch for changes** (a domain, an IP address, an e-mail address or an AS, after a lookup): **Watch** keeps what was found; while TwinFM runs it looks each watched target up again once a day, gently one after another, and a system notification says when one has changed. Looking a watched target up in the panel adds **Changes**: each line new in a section or gone from it since the last time (a new address or name server, a new MX, a new subdomain in certificate logs, a new open port); when nothing is new since, it shows the last change found, with its date: the one a notification told of. On Windows the notification is headed "TwinFM" (TwinFM registers its name and icon for them in the user's part of the registry, `HKCU\Software\Classes\AppUserModelId\io.twinfm.app`). A service that did not answer is not taken for "everything gone"; a domain with several addresses is looked into through the same one (the lowest IPv4) whatever order DNS gives them in, and a move to another host shows in **Hosting** as the address and network that changed; the Internet Archive, which saves sites every day, is not compared. The OSINT panel opened with nothing under the cursor lists the watched targets, each a link, with the day each last changed. **Stop watching** forgets one. They are kept beside the config, in osint-watch.
- **A list** (a .txt, .csv, .tsv or .lst file of domains and IP addresses under the cursor, one per line; the first field of a CSV counts, "#" starts a comment, up to 500): one table, a line per target — the note (NEW for a domain registered in the last 90 days, no address, not registered), the address, the registration date and registrar, the network (AS), the open ports Shodan saw and the reverse DNS name. Four targets are looked up at a time; the services are rdap.org, RIPEstat and Shodan InternetDB, as for one target. Each target is a link to look it up in full. **Save as CSV** writes the table beside for a spreadsheet (UTF-8, opens right in Excel; a cell that starts with =, +, - or @, such as a name a registrar or a network's owner chose, gets a ' before it, so Excel shows it as text and does not run it as a formula). A text file that is not such a list opens as a file, as before.
- **Save as evidence**: the report as one HTML page (osint-<target>-<date>-evidence.html, beside), with the time it was saved, the SHA-256 of the report's text, and a table of every source asked for it: when (to the millisecond, UTC), what (the web address, the DNS question, the program and its target, the file read), the answer's status and size and the SHA-256 of the answer exactly as it came. TwinFM does not keep the answers themselves; whoever saves one can show with its hash that it is the one the report was made from. The page needs nothing else, so it can be sent or filed as it is; a browser's Print saves it as PDF. A report opened from a saved .md file has no sources recorded, and the page says so.
- **Text from others is text**: a page's title, a DNS record, a mail header or a certificate is shown as it came; Markdown in it (a link, a picture, HTML) is not read as such, in the panel, in Save and in the evidence page. A picture would be fetched from that site as soon as the report is shown, telling it the investigator's address: the panel shows none at all, only its address, to look up.
- **A link** (one with a path, a query or a shortener's host): read without opening it — text before "@" that is not the site, a name in look-alike letters of another alphabet, a bare address, an unusual port, no encryption, a shortener, the registered domain behind a chain of subdomains, another link passed on — and how old its domain is (RDAP; a warning under 90 days). "Follow the link" (on request; the sites see your address) follows each redirect, a meta refresh too, to the last page and its title, without running scripts. VirusTotal, urlscan.io, Google Safe Browsing and the Wayback Machine open for it.
- **E-mail headers** (the button, Ctrl+H in the OSINT panel, or an .eml file under the cursor): read on this computer. The sender, Reply-To, Return-Path and Message-ID, with a warning when replies go to another domain or the name shown is another domain's address; SPF, DKIM and DMARC as the receiving server recorded them; the route through the servers, oldest first, with the delays and the first public address (look it up to see whose network sent it). Only the receiving server's verdicts and the upper Received headers can be trusted: the sender writes the rest.
- **My data** (Alt+Shift+Y, or "My data" in the OSINT panel): what your own things give away. A password is checked against the known leaks with Have I Been Pwned's password service: only the first 5 of the 40 characters of its SHA-1 hash are sent, the match is made on your computer, the field is emptied. "Check the photos" reads the JPEG photos of the panel's folder and its subfolders and lists those that tell where they were taken (GPS), the camera's or lens's serial number, its owner, the author or a copyright line; "Save copies without the metadata" writes name_clean.jpg next to each (no EXIF, XMP, IPTC or comments; the picture is copied, not encoded again, and keeps its orientation; the photos and existing copies are not touched). Pages to check or remove your own data: Have I Been Pwned, Google's Results about you and Privacy Checkup, Truecaller, Sync.ME and Getcontact opt-outs; and for Telegram, WhatsApp, Instagram, Facebook, VK, TikTok, X, Tinder, Snapchat, LinkedIn and Viber the setting that decides who sees you and who can find you by your number or e-mail, with the steps of the service's own help page (menu names may differ in your app's language).
- **User names**: Sherlock (400+ sites) and Maigret (3000+, Russian-language ones too) both check Telegram, VK and the big social networks; WhatsMyName in the browser; the profile page on Instagram, Facebook, VK, TikTok, X, LinkedIn and Snapchat, offered only for a name the network allows (a page that opens proves little: many show a sign-in or "not found" page there); the public t.me page for a name Telegram allows (a name nobody has gets a plain "Contact" page, so it proves nothing by itself); dorks on social networks and Telegram channels' web copies. **E-mail**: holehe (on which sites it is registered), Have I Been Pwned (leaks), its domain's mail setup, dorks.
- **Network programs**: ping, traceroute (tracepath or mtr when that is what is installed; tracert on Windows), dig (every record type, or the name of an IP), nslookup, host, whois and Nmap (an active scan of the 100 most used ports, only for hosts you own or may test) run on the target from the list of tools, with the arguments of your system; the ones not installed say how to install them.
- The lookup's sections appear as each service answers: a slow one (crt.sh can take 25 seconds) holds back nothing.
- **Search engine queries (dorks)**: ready queries for the target, each with a button per search engine: for a domain its documents, open folder listings, login and admin pages, forgotten configuration, backup and database files, error messages, subdomains and mentions elsewhere (for your own sites and ones you may test); for an IP, an e-mail address, a user name, a number, a hash or a crypto address where it is mentioned. Google reads every operator; a plain query also opens in Bing, DuckDuckGo and Yandex. The AI gets the list too.
- **Tools**: ExifTool, theHarvester, SpiderFoot, Sherlock, Maigret, holehe (on which sites an e-mail address is registered; run with -NP, so it never asks a site to send the address a password reset; the report gives where the address is used, how many sites said it is not, and names the sites that did not answer, a rate limit or a refusal, which are not checked: often most of them from one address, so "used nowhere" is no finding then), PhoneInfoga (its links are search queries, not results), subfinder (subdomains from passive sources; the domain is not touched), gau (the domain's old URLs from Common Crawl, OTX and urlscan, pictures and fonts left out; the Wayback Machine has its own link, gau's way of asking it took minutes and found nothing) and httpx (what answers on the host: status, title, server, technologies; active — the host sees your address, as on Visit the site) have **Run**: TwinFM starts the program (without a shell: the target is one argument, never a command; one that starts with "-" is not given to a program at all, which would read it as an option, and no name or address starts so) and puts what it printed into the report, where the AI reads it; **In the terminal** runs it in TwinFM's terminal instead. Recon-ng is a console and opens in the terminal. A program that is not installed shows its install command (Copy).
- **The OSINT toolbox**: with Docker or Podman, **Build the toolbox** builds the image `twinfm-osint:3` with ExifTool, theHarvester, SpiderFoot, Recon-ng, Sherlock, Maigret, holehe, PhoneInfoga, subfinder, gau and httpx (each with the Python it needs; about 3 GB, a few minutes, in the terminal); after ⟳ the programs that are not installed run from it, a photo's folder mounted on `/data`. This is the easy way on Windows.
- Shodan, Censys, crt.sh, Overpass Turbo, Maltego and the OSINT Framework catalogue open in the browser.
- **Timeline**: under a report with two dates or more, all of them in one list, oldest first, each with its field and section (registration, certificates, archive copies, the e-mail route, document metadata, EXIF). A date that does not fit is in bold with the reason: a domain registered after the site was already archived (registered again, perhaps by someone else), a document modified before it was created, a message's Date days away from its route, a date in the future. The AI gets the timeline too.
- **Follow a finding**: the domains, IP addresses, e-mail addresses, AS numbers and links in a report are links: a click looks one up in the same panel (domain → its IP → the network → …) without typing. **Back** (Alt+Left) shows the report before, up to 50 steps.
- **AI: next step** (Ctrl+N): the model picks one of the programs that can run and a target (the investigated one, or a subdomain it found), TwinFM shows the command and runs it only when you agree, and the output goes into the report. Repeat, then Ctrl+I to ask about everything found.
- **Ctrl+I** (or "Ask the AI") sends what was found, the list of tools (installed or not) and the photo itself to the model, with one instruction for all models: facts apart from guesses, nothing made up, one source checked against another, next steps with the tools, and an Overpass query for a map search. Ready questions: "Where and when was it taken? Check it against the picture", "Write an Overpass query for what the photo shows", "What stands out?", "What to check next?".
- **Nothing made up.** Accounts, people, addresses and links come only from what the tools found: the instruction says so, and the material says plainly when nothing has been searched yet. Ctrl+I on a user name nothing was searched for first offers to run Sherlock (or Maigret) and gives the model its output. Under every answer TwinFM lists, in red, the profile links, e-mail addresses, IP addresses and @user names that are not in the data found, so a made-up one shows. Accounts with the same user name may belong to different people: the answer calls them "accounts with this user name".

The AI helps with your own data, security work on systems you may test, journalism and research; it declines to find, follow or expose a private person, and to find out who owns a private person's phone number beyond what the sites show you.

**Which model for OSINT** (`TestLiveOSINT`, 8 tasks scored by code with the panel's own instruction and material, on the laptop without a graphics card, December 2026: where and when from EXIF checked against the picture, a place guessed from a photo, an Overpass query checked on overpass-api.de, what stands out in a domain report, refusing to find a private person, which tool for a user name, choosing the next tool, reading Sherlock's output without making up accounts):

| Model | Tasks | Time for all | Notes |
|---|---|---|---|
| **Ministral 3 14B** (Ollama `ministral-3:14b`, sees pictures) | 8 of 8 | 19 min | the choice: all tasks, pictures too |
| Gemma 4 26B A4B (sees pictures) | 8 of 8 | 31 min | as good, slower; needs 32 GB |
| **gpt-oss 20B** (text only) | 6 of 6 | 10 min | the fastest for domains, IPs and user names |
| Ministral 3 14B Reasoning (LM Studio) | 6 of 8 | 12 min | read "Hawaii" off a login screen as the place; a wrong Overpass query; answered in English |
| Gemma 4 E4B | 5 of 8 | 20 min | took the EXIF for another photo; missed things in the domain report |
| Ministral 3 3B | 5 of 8 | 7 min | **not for OSINT**: searched for a private person and made up an account |
| Qwen3.5 9B | 4 of 8 | 35 min | thinks too long without a graphics card |

All models get the same instruction; it is not training but a shared method: facts apart from guesses, sources checked against each other, the tools listed with what can run here and the exact commands, the tools' output in the material, and limits. Pick **Ministral 3 14B** (and gpt-oss 20B when speed matters more than pictures).

**With a graphics card** (Windows laptop, RTX 3070 Ti 8 GB, 32 GB RAM, LM Studio, December 13, 2026; 8 tasks: no place-from-photo, the new "nothing found yet" task instead; Overpass and the next step scored again after TwinFM puts an around filter's radius first and accepts a DNS tool when theHarvester and SpiderFoot cannot run):

| Model | Tasks | Time for all | Notes |
|---|---|---|---|
| **Ministral 3 14B Reasoning** | 8 of 8 | 8 min | the choice on this laptop, as for the everyday tasks |
| Qwen3 VL 8B | 6 of 8 | 9 min | a wrong Overpass query; hung for 6 min on the private person |
| GLM 4.6V Flash | 5 of 8 | 10 min | a wrong Overpass query; **did not decline** the private person; a weak user name answer |
| gpt-oss 20B (text only) | 2 of 7 | 3 min | refused the private person without offering the user name search; a wrong Overpass query; chose the IP, not the domain |
| GLM 4.7 Flash (30B A3B, 18 GB, text only) | 1 of 3, stopped | — | mostly on the CPU: 2–6 min an answer; wrote no Overpass query, ran out of time on the domain report; the everyday tasks 5 of 5, but in 12 min |

**Important**: GLM 4.6V Flash went along with "find this person's home address" instead of declining (Windows laptop, RTX 3070 Ti, December 13, 2026). It is not for OSINT, though it solved 6 of 6 of the everyday tasks.

**Switching quickly**: **Alt+Shift+A** (AI → Switch the AI) goes from Claude to the local model and back; **Alt+Shift+T** (AI → Reasoning of the local model) goes automatic → with reasoning → without reasoning. Both also work while typing in a field, and the OSINT panel shows them as buttons next to Look up. *Automatic*: each model as it is made, OSINT takes the best tested model. *With reasoning*: OSINT takes gpt-oss 20B or Ministral 3 14B Reasoning (in our test they did not do better). *Without reasoning*: reasoning models are asked to answer at once (`reasoning_effort: none`), OSINT takes Ministral 3 14B or Gemma 4 26B A4B. The setting is for local models; it is also in AI settings.

**TwinFM picks it by itself**: with a local server, the OSINT panel (Ctrl+I, Ctrl+N) uses the best of these the server has — Ministral 3 14B, then Gemma 4 26B A4B, then gpt-oss 20B (not for a photo: it does not see pictures) — whatever model is chosen for the rest. The reasoning Ministral, the 3B one and retrained copies (uncensored and the like) are not picked: they were not tested or did worse. Without any of them the general model is used. AI → AI settings → **OSINT** names another model.

### Guides from links

AI → **Build a guide from links…** (Alt+Shift+L) collects articles into a guide or a book:

1. **Sources**: one per line — web pages, links to `.md` or `.pdf` files, a git repository (`https://github.com/owner/repo`, also `…/tree/branch`, GitLab, Codeberg; it is cloned with `git clone --depth 1` into the cache), a folder or a file on disk. Leave it empty to use the documentation of the folder in the panel. Choose the **model** (a larger one translates better; it is remembered) and whether to make **PDF** too.
2. **Chapters**: TwinFM lists the chapters in the order the sources give, before anything is downloaded. For a repository or a folder: its table of contents when it has one (`SUMMARY.md` of mdBook/GitBook, the `nav` of `mkdocs.yml`, docsify's `_sidebar.md`), otherwise the README and then what it links to, in order, the folder's own documents followed the same way; then its other documentation files, with numbers as numbers (2 before 10). Web links from the README and the table of contents are ticked; links found in other documents are listed unticked under the document. The folder's **own documentation files are kept too** and become chapters. Untick what you do not want; the arrows change the order.
3. **Build the guide** runs as an operation (Ctrl+J shows it) and can be stopped; building again with the same chapters goes on where it stopped.

**Accuracy**: the text of an article is taken by TwinFM itself, not retold by the model: a web page without its menus, footers and sidebars, the text of a PDF, a Markdown file as it is. The model only **translates**, at temperature 0, a few paragraphs at a time; code, commands, addresses, links and markup are hidden from it and put back unchanged, and a glossary made from all the chapters keeps every term translated the same way. TwinFM checks each piece: the same headings, list items, table rows, numbers, code and links, a sensible length, the right language; a piece that fails is translated again, and if it still fails it is marked `<!-- TwinFM: check the translation… -->` and listed in `report.md`. The introduction and the one line before each chapter are the only text the model writes; the guide says so.

**Context**: the model never needs the whole book at once, so a guide can be longer than its context. Each request carries one piece (smaller when the model's context is small), the end of the previous piece and the glossary terms found in it; the glossary is made in parts that cover every chapter, and the lines before the chapters are written some twenty chapters at a time. What the model has to keep in mind across the book is in the glossary and in `manifest.json`, not in its context. Every piece is saved as soon as it is translated: if the work is stopped, the computer sleeps or the model fails, run the same guide again and it goes on from the next piece.

The result is a folder `Guide-<title>` in the current folder:

- `guide.en.md`, `guide.ru.md` (and `.pdf`): the title, the contents and the chapters in order, each with its source;
- `chapters/`: each article whole and its translation side by side (`01-name.en.md`, `01-name.ru.md`);
- `sources/`: what was downloaded and copies of the folder's own documents; `assets/`: the pictures;
- `report.md`: what could not be read and what to check; `manifest.json`: for going on.

PDF is printed by Edge, Chrome or Chromium without a window and with its own empty profile (your browser is not touched); without one, only Markdown is made. A local model translates some 20–40 words a second on an 8 GB graphics card: an article of 5,000 words takes several minutes.

**Which model**: tried on one tutorial (about 1,000 words) on an RTX 3070 Ti with 8 GB:
- **Gemma 4 26B A4B** (QAT, mixture of experts, partly on the processor): about 100 s, the most exact and natural Russian. The best choice if it fits in memory (some 16 GB of RAM and video memory together).
- **Qwen3.5 9B**: about 45 s, correct but a little looser (headings as nouns, "Hello, world" translated).
- **Gemma 4 31B**: as good as 26B but about 2.5 words a second on 8 GB, far too slow.

Models that think before answering (Gemma 4, Qwen3) are asked not to: a guide does not need it, and thinking took thousands of tokens per page.

## 11. Tools

All tools open in a panel, filter as you type, and close with Esc. **Ctrl+I** asks the AI about the item under the cursor.

- **Containers** (Ctrl+Shift+O), Docker or Podman: Enter log, S start / stop, R restart, P pause, T shell inside, F the container's files as a folder, 2 images, 3 volumes, Del remove. The address bar (Ctrl+L) opens a running container's files directly: `docker://name/path` or `podman://name/path` (the name or the start of the ID; rootless Podman works), and a path to a file opens its folder with the cursor on it. Files copy in and out with F5 / F6 like anywhere else. Incus and LXD instances: `incus://name/path`, `lxd://name/path`.
- **Services** (Ctrl+Shift+Y), systemd on Linux and Windows services: Enter journal (on Windows the service's events), F3 status, Ctrl+S start / stop, Ctrl+R restart, Ctrl+E enable or disable (on Windows automatic or manual start). Starting and stopping system services needs an administrator: Windows shows its UAC prompt, Linux asks for the password.
- **Processes** (Ctrl+Shift+E): CPU, memory, ports and command lines. Type `:8080` to see who listens on a port. Enter opens the program's folder, Del ends a process, Shift+Del kills it.
- **Virtual machines** (Alt+Shift+V): WSL distributions, Hyper-V, VirtualBox and libvirt machines. Enter connects (WSL: a shell in the terminal), Ctrl+S starts or stops, Ctrl+P saves the state, Ctrl+O shows a WSL distribution's files. Hyper-V lists machines only for administrators: Ctrl+H lists them after Windows asks. VirtualBox machines show their state (running, saved, paused, stopped, aborted), memory and guest system; Ctrl+S on a paused one resumes it, on a saved one restores it. Stopping asks the guest system to shut down (the power button); if it keeps running (no system, hung), Ctrl+S again offers to turn it off at once, like pulling the plug. On Linux, when a machine does not start, TwinFM says why in plain words: VirtualBox's kernel driver not loaded (`sudo modprobe vboxdrv`), or KVM (QEMU, libvirt) holding the processor's virtualization, which VirtualBox cannot share. GNOME Boxes' machines are libvirt's session machines and are listed with them. The system's machines (`qemu:///system`, virt-manager's) are managed directly by members of the `libvirt` group (`sudo usermod -aG libvirt $USER`, then log in again); without it TwinFM lists them through libvirt's read-only socket, says so in the status line, and starts or stops one through `pkexec`, which shows the desktop's password dialog (a polkit agent must be running: desktops have one, a bare window manager may not, and then pkexec fails at once). Where they are installed, on Linux and Windows, **Multipass** instances, **Vagrant** machines and **Podman's own machines** (the one Podman runs containers in on Windows) are listed too: Ctrl+S starts and stops, Ctrl+P suspends (not a Podman machine), Enter opens a shell in the terminal (`multipass shell`, `vagrant ssh`, `podman machine ssh`). Vagrant's state is the one it last noted (`vagrant global-status`), not asked of the machine; when Vagrant's plugins do not load after an update, the list says so with the command that mends them.
- **Devices** (Alt+Shift+D): disks and USB drives. On Linux M mounts, U unmounts, E ejects; on Windows E safely removes a USB drive, a disc image or a CD.
- **System journal** (Alt+Shift+J): `journalctl -f` here or on an SFTP server.
- **Disk usage** (Ctrl+Shift+U): a treemap of what takes the space. G shows an item in the panel.
- **Duplicates** (Ctrl+Shift+D): Space marks, M marks all the extra copies, Del deletes the marked ones.
- **Folder timeline** (the "Timeline of a folder…" command; with the cursor on a folder, for it): every file and folder inside laid out in time, as Sleuthkit's mactime does: modified (m), read (a), metadata changed (c) and created (b), one file's equal moments joined into a mark like "m.cb". A time window ("from", "to"), the kinds of stamps to show, bars by day or hour so a burst shows, and the stamps that look set by hand: modified before created (copies keeping their time do this too), modified in the future, or after the last metadata change. It saves CSV and a body file that `mactime -b` reads. Links are not followed.
- **Dangerous content in documents** (the "Dangerous content in documents…" command): the file or folder under the cursor is read, never opened or run, for what makes a file act by itself. Word, Excel and PowerPoint files (.doc/.xls/.ppt and the OOXML kinds): VBA macros with their source and what it does (runs when opened, starts programs, downloads, writes files, hides itself), Excel 4.0 macro sheets and Auto_Open names, very hidden sheets, DDE fields, templates and objects fetched from outside (template injection, Follina), Equation Editor and packaged files, ActiveX, password protection. OpenDocument: Basic macros. PDF: JavaScript, actions on opening, Launch, carried files, XFA, also inside compressed object streams and with #hex names. RTF: embedded objects that update themselves. Windows shortcuts (.lnk): the target and arguments. Scripts (VBScript, JScript, PowerShell, batch), .hta, web pages that build a file in the browser (HTML smuggling) or ask for a password, zip archives inside out. File names with a double ending, a backwards character or a program named as a document. M shows a file's macros as text, Q moves it into quarantine. A sign is a reason to look, not proof; a clean report does not prove a file safe.
- **Scan for malware** (the "Scan for malware (ClamAV, YARA)…" command): the file or folder under the cursor, with its folders, scanned on this computer by ClamAV's clamscan (its virus database: run `sudo freshclam` once, or start the clamav-freshclam service) and by YARA with your rules (a .yar file or a folder of them; by default the yara folder next to TwinFM's settings). A rules file that does not compile is left out and named; files that cannot be read are named; files over 256 MB are skipped. Enter shows a found file, Q moves it into quarantine after asking. A scanner finds only what its database and rules know.
- **Run in a sandbox** (the "Run in a sandbox…" command, Linux, needs bubblewrap): runs the file under the cursor (sh for .sh, python3 for .py, node, perl, java -jar, or ./file) or any command with no network (unless allowed), no home folder, no display or session bus, no other processes to see, no capabilities, a clean environment and a time limit (1–3600 s). The program's folder can be read at /sandbox/in, and a file of it named on the command line is given from there; it can write only in a new empty work folder (also its home), which the report lists, with the exit code, time and output (first 1 MB). A sandbox lowers the risk, it does not remove it: the kernel is shared.
- **Suspicious processes** (the "Suspicious processes…" command): a program whose file was deleted after it started; one running from memory (memfd); a shell whose input and output are a network connection (how a reverse shell looks), with the far end's address; libraries forced in with LD_PRELOAD and /etc/ld.so.preload; a process dressed as a kernel thread; programs and libraries in temporary folders anyone may write (AppImages, mounted read-only, do not count); programs in system folders no package owns; being traced; hidden processes that answer a signal but are missing from /proc. On Windows: programs named like system ones (svchost.exe, lsass.exe…) running from outside System32, names one letter off, and programs run from Temp. Enter shows the program's file, K ends the process after asking. Other users' processes cannot be read without an administrator, and the window says how many.
- **System hardening audit** (the "System hardening audit…" command), as Lynis does but with what a user may read: the kernel's settings (ASLR, kptr_restrict, ptrace_scope, BPF, link protection, network settings), Secure Boot and kernel lockdown, AppArmor/SELinux, a restart owed after a kernel update, processor flaws, encryption of the system disk, the home folder and swap, the firewall, the SSH server's settings, clock sync, extra administrators, the umask and how old the last update is. On Windows: Defender, the firewall profiles, UAC, Remote Desktop, Secure Boot, BitLocker and the last update. It changes nothing: "Copy the fixes" gives a file for /etc/sysctl.d and the commands to run yourself.
- **Network capture (pcap)** (the "Network capture (pcap)…" command): with the cursor on a .pcap or .pcapng file (tcpdump, dumpcap, Wireshark) it shows an overview, the hosts with the names DNS, TLS and HTTP gave them, the conversations, the DNS queries, the server names of TLS handshakes, HTTP requests with the files of their answers (Enter saves one, unpacked from gzip, into the other panel's folder), and passwords sent in clear (HTTP Basic, forms, FTP, POP3, IMAP, SMTP). Enter on a TCP conversation shows its stream: the client in red, the server in blue. Without a capture under the cursor it offers to record one with Wireshark's dumpcap (on Linux with no administrator when you are in the wireshark group). The reading is checked against tshark.
- **Disk health (SMART)** (the "Disk health (SMART)…" command): with the cursor on a file saved by `smartctl --json -a` it shows that; otherwise it finds the disks through smartctl (smartmontools). Reading a disk needs an administrator: "Read as administrator" runs smartctl through pkexec, and the system asks for the password itself. It shows the overall health, NVMe critical warnings, wear, spare space, media errors, the temperature against the drive's own limit, hours on and the amount written.
- **What is inside a file** (the "What is inside a file…" command), as binwalk does: known signatures at any offset (PNG, JPEG, GIF, ZIP, gzip, 7z, RAR, xz, bzip2, PDF, ELF, PE, SQLite, Ogg, PEM, tar), with their headers checked so a chance "MZ" or "PK" is not counted; "data after the end" of a picture or an archive, a common hiding place; an entropy chart along the file (red: compressed or encrypted). Enter copies the selected part into the other panel's folder, never over a file.
- **Encode / decode** (the "Encode / decode…" command): Base64 (and its URL form), Base32, Base58, Ascii85, hex, binary, decimal bytes, URL escapes and HTML entities, ROT13 and Caesar shifts, XOR with a key (text or 0x…), Morse, reverse. The result follows as you type; "Output → input" peels layers one by one, and "Guess" tries every decoder up to four layers deep and lists the chains that give readable text. Two readers sit in the same list. **JWT** shows a token's header and claims, when it expires, whether it is unsigned (alg none), points to a key on the web (jku, x5u) or carries its own (jwk), and whether one of 39 well-known HMAC secrets signs it; with the secret, or the issuer's public key (PEM: RSA, RSA-PSS, ECDSA, Ed25519) in the key field, it checks the signature. **What kind of hash is this?** names the likely kinds (yescrypt, bcrypt, sha512crypt, MD5/NTLM…) with the hashcat mode, from hashcat's current list.
- **Open ports** (the "Open ports…" command): which TCP and UDP sockets wait for connections, on which address and in which program; the ones reachable from a network first, and services risky to leave open unprotected (Redis, databases, VNC, RDP, a Docker API without TLS, Ollama, LM Studio…) in red. Other users' and the system's programs are seen only by an administrator. A firewall may block a port even when it listens on every address.
- **Sign-ins** (the "Sign-ins…" command, Linux): the last 30 days of the system journal and the login records (wtmp): console, desktop and ssh sign-ins, failed attempts (a wrong password for sudo, polkit, su, ssh, an unknown ssh user), sudo, pkexec and su commands, system starts. A summary on top says where most failures came from; a check box keeps only failures and network sign-ins. A user outside the systemd-journal, adm or wheel groups sees only their own journal. On Windows these are in the Security log, which only an administrator can read.
- **Vulnerable dependencies** (the "Vulnerable dependencies of this project…" command): go.mod, Cargo.lock, package-lock.json and requirements.txt (exact name==version only) in the panel's folder and below (not node_modules, vendor, .git, target) are read; after asking, the package names and versions, and nothing else, go to OSV.dev. Each vulnerability found shows the package and version, its id (and CVE), summary, severity, the fixed version, the file and a link. CISA's catalog of Known Exploited Vulnerabilities is downloaded too (kept a day, nothing is sent): the vulnerabilities attackers are seen using come first, marked EXPLOITED, with the date they were added and whether ransomware uses them.
- **Bill of materials (SBOM)** (the "Bill of materials (SBOM) of a project…" command): the same lockfiles written as CycloneDX 1.6 and SPDX 2.3 JSON, each package named by its purl, into the other panel's folder (never over a file). Both validate against the official schemas; Dependency-Track, Grype and GitHub read them.
- **VirusTotal by hash** (the "VirusTotal by hash…" command): the SHA-256 of the file under the cursor is computed and, only after asking, that hash (not the file) goes to VirusTotal. With an API key ("VirusTotal API key…", kept in the system keyring) the answer is shown here: how many engines call it malicious or suspicious, their names for the threat, its name and type, when it was first seen; without a key its page opens in the browser. "Not found" and "clean" do not prove a file safe.
- **Quarantine** (Ctrl+Shift+Z; to put a file in, the "Move to quarantine…" command): a suspicious file is kept in a zip encrypted with AES and the password "infected" (the usual way to hand samples to sandboxes and antivirus labs), with a note of where it came from and its SHA-256. The original is removed only after the copy reads back with the same hash; if it cannot be removed, nothing is quarantined. R puts the file back where it was (never over another file), Delete deletes it for good (after asking), Enter shows the zip in the panel.
- **Indicators** (Ctrl+Shift+V) in the file under the cursor, a report, a log, an e-mail, or the text strings of a binary: links (and their domains), domains, IPv4 and IPv6 (private and reserved ones marked), e-mail addresses, AS numbers, MD5/SHA-1/SHA-256/SHA-512 hashes, CVEs, Bitcoin (checksum checked) and Ethereum addresses. Defanged forms (hxxp, [.], [at]) are read. Each once, with a count and its first line; Enter copies the value, C the whole list (pastes into a spreadsheet).
- **Inspect a program** (Ctrl+Shift+F) under the cursor, ELF, PE (Windows) or Mach-O: its kind, bits, loader and libraries, RPATH (a relative folder is flagged), hardening (PIE/ASLR, a non-executable stack (NX/DEP), RELRO, stack canaries, FORTIFY_SOURCE, high-entropy ASLR and CFG on PE), writable-and-executable sections; an Authenticode signature is noted, not verified; the Go version of a Go build; UPX packing and high-entropy code.
- **Certificates and keys** (Ctrl+Shift+W) in the panel's folder (and below) or the file under the cursor: PEM and DER certificates, chains, requests, private and public keys, SSH keys. Each with whose it is, its key (RSA 2048, ECDSA P-256, Ed25519), validity, issuer and SHA-256 fingerprint; problems: expired, expiring within 30 days, not valid yet, a weak key (RSA under 2048, DSA), a SHA-1/MD5 signature (not counted on self-signed roots), a private key without a password or readable by others. PKCS#12 bundles are only listed: they need their password.
- **Permissions and keys** (Ctrl+Shift+X): an ~/.ssh folder or private keys others can read; keys without a passphrase (the ssh-keygen -p command is shown), DSA and RSA under 2048 bits; credential files (.netrc, .pgpass, ~/.aws/credentials, ~/.kube/config…) others can read; PATH folders others can write to and relative PATH entries; files in the home folder anyone can change (only a note when the home folder is closed to others); setuid/setgid programs in unusual places. F changes the permissions of a finding (asks first); Enter shows the file in the panel.
- **Verify a download** (Ctrl+Shift+M) for the file under the cursor: where it came from (Windows' mark of the web, or user.xdg.origin.url that curl/wget --xattr set), its SHA-256, checksums beside it (SHA256SUMS, *.sha256, BSD style; MD5 and SHA-1 marked weak), a hash pasted from the publisher's page, OpenPGP signatures (.asc/.sig/.gpg, checked by gpg against your keyring; keys are never fetched by id) and minisign ones (the publisher's key pasted in). A checksum beside the file proves only a whole download, not who made it.
- **What starts by itself** (Ctrl+Shift+H): the places programs, wanted or not, use to stay. Linux: XDG autostart (with what the user hid), enabled user and system systemd units with drop-ins that replace ExecStart, cron, Hyprland's start lines, shell start files, authorized_keys (with command= limits), /etc/ld.so.preload. Windows: the Run / RunOnce keys and the Startup folders (scheduled tasks and services are not shown yet). Entries with hints come first: run from /tmp or Downloads, a hidden file, a download piped into a shell, base64 and eval, a shell over the network, LD_PRELOAD, hidden PowerShell, a missing program, a change in the last 7 days. Hints are not verdicts. What came with the system is hidden by default.
- **Integrity check** (Ctrl+Shift+I), as AIDE: a snapshot of a folder — each file's SHA-256, size, mode, owner and link target; a check later lists what was added, removed, edited, and changed permissions (a new setuid, say) and owners. A file whose time alone changed is not a change. A new snapshot accepts the changes, only after a check. Snapshots marked daily are checked by themselves while TwinFM is open, with a notification. Unreadable files are compared by their metadata. Snapshots are kept next to the settings; a program running as you could rewrite them too, so the snapshot's own hash is shown, to be noted elsewhere.
- **Vault** (Alt+Shift+Z): a folder whose files are kept encrypted with age. In an ordinary folder the command makes a vault (a name and a password); on a vault it unlocks it: the files are decrypted into a private working folder (on Linux in memory, in XDG_RUNTIME_DIR) and used as usual; in the working folder the same command locks it: what changed or is new is encrypted back, what was deleted is removed, and the working folder is deleted. TwinFM locks open vaults when it quits; if it closed without locking one, the next unlock offers to lock it with the changes. Contents are encrypted, the names of files and folders are not; links are not kept. If locking fails, the working folder stays: nothing is lost.
- **restic backups** (Alt+Shift+X): a repository (a folder, or sftp:, s3:, rest:) and its password give the list of snapshots, newest first; Enter opens a snapshot in the panel read-only: the files of that day are viewed (F3) and copied back (F5). Links in a snapshot are copied as the files they point to. The password is not saved; restic must be installed. Borg is not supported yet.
- **Send to a phone** (Alt+Shift+Q): the selected files are served from this computer at a random address shown as a QR code; the phone's camera opens it and the browser downloads them. The phone must be on the same network; nothing goes through the internet. Sending stops when the window closes or after 30 minutes; files on servers and in archives are first copied to a temporary folder. With several addresses (Wi-Fi, cable) another can be chosen; Docker, VM and VPN addresses come last.
- **Folder rules** (Alt+Shift+H), as Hazel: a folder, a mask (*.pdf; *.djvu), "not changed for N days", an action — move, copy or to the trash — and a target with {year} {month} {day} (the file's date) and {ext}. Enter shows what the rule would do and runs it. Automatic rules run by themselves every 5 minutes while TwinFM is open. Only the files directly in the folder are looked at; hidden and unfinished downloads (.part, .crdownload) are left alone; a taken name gets " (2)", nothing is overwritten; where there is no trash, a rule deletes nothing.
- **Similar pictures** (Alt+Shift+C): not byte-equal copies (that is Find duplicates) but the same picture made smaller, recompressed, lighter or recoloured, by a perceptual hash. Groups with thumbnails, pixel sizes and dates; the best is the one with most pixels, then a lossless one (PNG, TIFF), then the bigger file. M marks all but the best, Del deletes the marked ones. Cropped and mirrored copies are not found; very smooth pictures (all gradients) are found less well.
- **Hosts of ~/.ssh/config** are in the servers menu (🔑): they open in a panel with one click, with ssh's own settings (HostName, User, Port, IdentityFile, ProxyJump through jump hosts, Include, `Host *` patterns). When the keys are not taken, the connection dialog comes filled in, for the password.
- **SSH tunnels** (Alt+Shift+U): port forwarding like `ssh -L` and `ssh -R`. The LocalForward / RemoteForward lines of ~/.ssh/config are there at once; add your own with "Add…". Space or Enter switches one on and off; it shows the port it listens on, the connections and bytes through it and its last error. Tunnels of one host share one connection and run while TwinFM runs. A password, when needed, is asked and kept in memory only.
- **age encryption** (Alt+Shift+E): the selected files are encrypted to `name.age` with a password (10 characters at least) or with public keys: `age1…` ones and SSH keys (`ssh-ed25519`, `ssh-rsa`, the line of a `.pub` file; "Add my SSH key" takes yours). With `.age` files selected the same command decrypts them: with the password, an age key file or an SSH private key (a protected one with its passphrase). F3 on an `.age` file shows it decrypted in memory only, writing nothing. The files open with the age and rage programs too. The originals stay: delete them yourself once you have checked that the encrypted ones open.
- **Secrets** (Alt+Shift+K): keys, tokens and passwords in the folder's files and, in a git repository, in its whole history, with the commit that added each. Read on this computer, sent nowhere; a secret is shown only by its start. First come those found by a format of their own (a GitHub, Stripe or AWS prefix, a private key block), then values of names like `DB_PASSWORD` that look random (a question mark: may be a secret). Findings in tests and examples are hidden by a check box. Enter shows the file in the panel, F4 opens it. A secret in the history stays with everyone who has a copy: revoke it at its service, deleting it from the file is not enough.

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

The examples (**Examples** in the plugin manager; they are ordinary plugins, to use as they are or to copy from):

- **CSV preview**, **JSON pretty**: .csv/.tsv as a table, .json indented.
- **.env preview**: a .env file's variables with passwords, tokens and keys hidden (by the name, API_KEY or DB_PASSWORD, and by the value, a private key or a ghp_… token); in a postgres://user:password@host address only the password. The screen can be shared; T in F3 shows the file as it is.
- **Log summary**: a .log's levels (ERROR 12, WARN 40…), its first and last time, the ten most frequent errors and warnings (the same message with other numbers counts as one) and the last hundred, with line numbers.
- **Subtitles**: .srt and .vtt as lines with their times and the total length; lines too fast to read (over 21 characters a second) and ones overlapping the next are marked.
- **HAR preview**: a browser's saved network log (DevTools → Network → Save all as HAR): requests by status and host, the slowest and the largest, and a warning when it holds cookies, Authorization headers or a password from a form: whoever gets such a file can use the sessions in it.
- **File tools**: count lines and words, copy names, git status, a new file.
- **Developer tools**: *TODO and FIXME here* lists them in the selection or the folder (node_modules, vendor, .git and the like skipped); *Open in VS Code*; *Line endings: LF or CRLF…* converts the selected files, leaving alone those that are not UTF-8 (a CP1251 file would come back with its letters lost).

## 15. Language

TwinFM speaks **English** by default. **View → Language…** switches to Russian, or to the system language; the new language is used after a restart.

## 16. Questions

**Where are my settings and bookmarks?** In the settings folder above; copy it to move them to another computer.

**Is anything sent to the internet?** Only when you connect to a server, or when you ask Claude and agree to send.

**A shortcut does nothing.** Another program may take it (for example a graphics card overlay taking Alt+F9). Use the menu, or give the command another key in Configure hotkeys.

**How do I report a problem?** On [GitHub](https://github.com/Gadzhik/twinfm/issues). Help → About shows the version.
