package ui

import (
	"runtime"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"

	"twinfm/internal/vfs"
)

// Action is a command that can be bound to keys and shown in menus.
type Action struct {
	ID       string
	Title    string
	Group    string
	Defaults []string
	Run      func(a *App)
}

// actions is the registry of all rebindable commands, in menu/help order.
// It is filled in init() because several actions refer back to it.
var actions []Action

func init() { actions = defaultActions() }

func defaultActions() []Action {
	return []Action{
		// files
		{"view", "View", "Files", []string{"F3"}, (*App).view},
		{"follow_log", "Follow log (tail -f)", "Files", []string{"Shift+F3"}, (*App).followLog},
		{"edit", "Edit", "Files", []string{"F4"}, (*App).edit},
		{"hex_edit", "Hex editor: change the bytes of a file of any size", "Files", []string{"Alt+H"}, (*App).hexEdit},
		{"edit_builtin", "Edit in built-in editor", "Files", []string{"Ctrl+Shift+F4"}, (*App).editBuiltin},
		{"new_file", "New file", "Files", []string{"Shift+F4"}, (*App).newFile},
		{"copy", "Copy to other panel", "Files", []string{"F5"}, func(a *App) { a.copyOrMove(false) }},
		{"move", "Move to other panel", "Files", []string{"F6"}, func(a *App) { a.copyOrMove(true) }},
		{"rename", "Rename", "Files", []string{"F2", "Shift+F6"}, (*App).rename},
		{"batch_rename", "Batch rename", "Files", []string{"Ctrl+M"}, (*App).batchRename},
		{"pictures", "Convert pictures (size, format, rotation)…", "Files", []string{"Alt+Shift+P"}, (*App).convertPictures},
		{"mkdir", "New folder", "Files", []string{"F7"}, (*App).mkdir},
		{"ocr", "Read the text in pictures and scans (OCR, tesseract)…", "Files", []string{"Ctrl+O"}, (*App).ocrFiles},
		{"flat_view", "Flat view: all files of the subfolders in one list (again: the folder of the file)", "Files", []string{"Alt+B"}, (*App).toggleFlat},
		{"undo", "Undo the last file operation (rename, move, copy, new folder, trash)", "Files", []string{"Ctrl+Z"}, (*App).undoLast},
		{"delete", "Delete to trash", "Files", []string{"F8", "Delete"}, func(a *App) { a.deleteSel(false) }},
		{"delete_perm", "Delete permanently", "Files", []string{"Shift+Delete", "Shift+F8"}, func(a *App) { a.deleteSel(true) }},
		{"wipe", "Delete securely: overwrite with random bytes, then delete…", "Files", nil, (*App).wipeSel},
		{"open_default", "Open with default app", "Files", nil, (*App).openDefaultCurrent},
		{"link_target", "Go to the link's target", "Files", []string{"Ctrl+Shift+J"}, (*App).goToLinkTarget},
		{"compare_files", "Compare files", "Files", []string{"Ctrl+Shift+F3"}, (*App).compareFiles},
		{"pack", "Pack into archive", "Files", []string{"Alt+F5"}, (*App).pack},
		{"extract", "Extract archive to other panel", "Files", []string{"Alt+F9"}, (*App).extract},
		{"checksums", "Checksums MD5/SHA", "Files", []string{"Ctrl+K"}, (*App).checksums},
		{"properties", "Properties / permissions", "Files", []string{"Alt+Return", "Alt+Enter"}, (*App).properties},
		{"tags", "Tags: colours and words for the selected files…", "Files", []string{"Alt+T"}, (*App).showTags},
		{"recent_files", "Recent files: those opened, viewed or edited here", "Bookmarks", []string{"Ctrl+Alt+R"}, (*App).showRecent},
		{"search_words", "Search the words in files (a word index: PDF, office files, text, code)", "Commands", []string{"Ctrl+Alt+W"}, (*App).searchWords},
		{"search_pictures", "Find pictures by what they show (a local model that sees them describes them once)", "Commands", []string{"Ctrl+Alt+I"}, (*App).searchPictures},
		{"smart_folders", "Smart folders: saved searches shown as a folder…", "Files", []string{"Ctrl+Alt+F"}, (*App).showSmartFolders},
		{"smart_new", "New smart folder…", "Files", nil, (*App).newSmartFolder},
		{"photo_sort", "Sort photos and videos into folders by date…", "Files", nil, (*App).showPhotoSort},
		{"video_tools", "Video: cut a piece, the sound alone, GIF, smaller, join, a sheet of frames…", "Files", []string{"Alt+V"}, (*App).showVideoTools},
		{"to_pdf", "To PDF: Word, Excel, PowerPoint, OpenDocument (LibreOffice), Markdown", "Files", nil, (*App).docsToPDF},
		{"md_html", "Markdown to a web page (.html)", "Files", nil, (*App).markdownToHTML},
		{"watermark", "Watermark: text on pictures (JPEG, PNG) and PDFs…", "Files", nil, (*App).showWatermark},
		{"music_tags", "Music tags: title, artist, album…; rename by tags or tags from names", "Files", []string{"Alt+M"}, (*App).showMusicTags},
		{"split", "Split a file into parts (name.001, .002…, checked with a .crc)…", "Files", nil, (*App).showSplit},
		{"join", "Join parts (name.001, .002…) back into one file", "Files", nil, (*App).showJoin},
		{"pdf", "PDF: join, split, take out or turn pages, make smaller, password…", "Files", []string{"Alt+P"}, (*App).showPDFTools},
		{"tag_red", "Colour tag red: on / off", "Files", []string{"Ctrl+Alt+1"}, func(a *App) { a.toggleColour("red") }},
		{"tag_orange", "Colour tag orange: on / off", "Files", []string{"Ctrl+Alt+2"}, func(a *App) { a.toggleColour("orange") }},
		{"tag_yellow", "Colour tag yellow: on / off", "Files", []string{"Ctrl+Alt+3"}, func(a *App) { a.toggleColour("yellow") }},
		{"tag_green", "Colour tag green: on / off", "Files", []string{"Ctrl+Alt+4"}, func(a *App) { a.toggleColour("green") }},
		{"tag_blue", "Colour tag blue: on / off", "Files", []string{"Ctrl+Alt+5"}, func(a *App) { a.toggleColour("blue") }},
		{"tag_purple", "Colour tag purple: on / off", "Files", []string{"Ctrl+Alt+6"}, func(a *App) { a.toggleColour("purple") }},
		{"tag_gray", "Colour tag gray: on / off", "Files", []string{"Ctrl+Alt+7"}, func(a *App) { a.toggleColour("gray") }},
		{"copy_paths", "Copy full path(s)", "Files", []string{"Ctrl+Shift+C"}, (*App).copyPaths},
		{"clip_copy", "Copy files to clipboard", "Files", []string{"Ctrl+C", "Ctrl+Insert"}, func(a *App) { a.clipSet(false) }},
		{"clip_cut", "Cut files to clipboard", "Files", []string{"Ctrl+X"}, func(a *App) { a.clipSet(true) }},
		{"clip_paste", "Paste files", "Files", []string{"Ctrl+V", "Shift+Insert"}, (*App).clipPaste},
		{"quit", "Quit", "Files", []string{"F10"}, (*App).quit},
		// selection
		{"select_all", "Select all", "Select", []string{"Ctrl+A"}, func(a *App) { a.activePanel().selectAll(true) }},
		{"select_none", "Deselect all", "Select", []string{"Ctrl+Shift+A"}, func(a *App) { a.activePanel().selectAll(false) }},
		{"select_invert", "Invert selection", "Select", nil, func(a *App) { a.activePanel().invertSel() }},
		{"select_mask", "Select by mask", "Select", nil, func(a *App) { a.askMask("Select files", true) }},
		{"deselect_mask", "Deselect by mask", "Select", nil, func(a *App) { a.askMask("Deselect files", false) }},
		{"all_sizes", "Calculate folder sizes", "Select", []string{"Alt+Shift+Return"}, (*App).calcAllSizes},
		// commands
		{"search", "Search", "Commands", []string{"Ctrl+F", "Alt+F7"}, (*App).showSearch},
		{"quick_view", "Quick view", "Commands", []string{"Ctrl+Q"}, (*App).toggleQuickView},
		{"compare", "Compare directories", "Commands", []string{"Ctrl+F2", "Shift+F2"}, (*App).compareDirs},
		{"sync", "Synchronize directories", "Commands", []string{"Ctrl+Shift+S"}, (*App).showSync},
		{"same_dir", "Same folder in other panel", "Commands", []string{"Ctrl+."}, (*App).sameDirOther},
		{"open_other", "Open folder in other panel", "Commands", []string{"Ctrl+Left", "Ctrl+Right"}, (*App).openInOther},
		{"swap", "Swap panels", "Commands", []string{"Ctrl+U"}, (*App).swapPanels},
		{"terminal", "Embedded terminal show / hide", "Commands", []string{"F9"}, (*App).openTerminal},
		{"terminal_new", "New terminal tab", "Commands", []string{"Ctrl+Shift+T"}, func(a *App) { a.term.newSession(a.term.shellSel.Selected) }},
		{"jobs", "Operations and queue", "Commands", []string{"Ctrl+J"}, (*App).toggleJobs},
		{"containers", "Containers (Docker / Podman)", "Admin", []string{"Ctrl+Shift+O"}, (*App).showContainers},
		{"vms", "Virtual machines and WSL", "Admin", []string{"Alt+Shift+V"}, (*App).openVMs},
		{"services", "Services (systemd, Windows)", "Admin", []string{"Ctrl+Shift+Y"}, (*App).showServices},
		{"journal", "System journal (journalctl -f)…", "Admin", []string{"Alt+Shift+J"}, (*App).showJournal},
		{"devices", "Devices: disks, USB drives (mount, eject)", "Admin", []string{"Alt+Shift+D"}, func(a *App) { a.showDevices() }},
		{"processes", "Processes", "Admin", []string{"Ctrl+Shift+E"}, (*App).showProcesses},
		{"tasks", "Project tasks (make, npm, go…)", "Commands", []string{"Ctrl+Shift+R"}, (*App).showTasks},
		{"terminal_ext", "External terminal here", "Commands", []string{"Shift+F9"}, (*App).openExternalTerminal},
		{"focus_cmd", "Focus command line", "Commands", []string{"Ctrl+E"}, func(a *App) { a.win.Canvas().Focus(a.cmdLine) }},
		{"focus_addr", "Edit address", "Commands", []string{"Ctrl+L"}, func(a *App) { a.win.Canvas().Focus(a.activePanel().addr) }},
		{"refresh", "Refresh", "Commands", []string{"Ctrl+R"}, (*App).refreshBoth},
		{"palette", "Go to folder, bookmark or tab…", "Commands", []string{"Ctrl+P"}, (*App).showPalette},
		{"commands", "Run a command…", "Commands", []string{"Ctrl+Shift+P"}, (*App).showCommands},
		{"disk_usage", "Disk usage…", "Commands", []string{"Ctrl+Shift+U"}, (*App).showDiskUsage},
		{"duplicates", "Find duplicates…", "Commands", []string{"Ctrl+Shift+D"}, (*App).showDuplicates},
		{"low_space", "Warn when a drive is almost full: on / off", "Commands", nil, (*App).toggleLowSpace},
		{"cleanup", "Clean up: empty folders, links to nothing, junk files, caches, big old files…", "Commands", nil, (*App).showCleanup},
		{"mailcheck", "Check an e-mail: real sender, servers, signatures, links, attachments…", "Commands", nil, (*App).showMailCheck},
		{"lan", "Look at my network: devices, makers, open services…", "Commands", nil, (*App).showLAN},
		{"sitecheck", "Check my site: certificate, TLS, headers, open files…", "Commands", nil, (*App).showSiteCheck},
		{"dockeraudit", "Check Dockerfiles and compose files: root, privileges, secrets, open ports…", "Commands", nil, (*App).showDockerAudit},
		{"firewall", "Firewall rules explained: what each rule does, which ports are open…", "Commands", nil, (*App).showFirewall},
		{"decoys", "Decoy files: notice ransomware at work…", "Commands", nil, (*App).showDecoys},
		{"memdump", "Memory of a process: its map, a dump, programs loaded by hand…", "Commands", nil, (*App).showMemDump},
		{"progcap", "What a program can do: network, processes, keyboard, code injection…", "Commands", nil, (*App).showProgCap},
		{"maldoc", "Dangerous content in documents: macros, PDF scripts, links, shortcuts…", "Commands", nil, (*App).showMaldoc},
		{"malscan", "Scan for malware (ClamAV, YARA)…", "Commands", nil, (*App).showMalscan},
		{"sandbox", "Run in a sandbox: no network, no home folder…", "Commands", nil, (*App).showSandbox},
		{"sbom", "Bill of materials (SBOM) of a project: CycloneDX and SPDX…", "Commands", nil, (*App).showSBOM},
		{"timeline", "Timeline of a folder: when files were modified, read, changed, created…", "Files", nil, (*App).showTimeline},
		{"scenarios", "Scenarios: chains of steps for files (convert, rename, copy, pack…)…", "Files", []string{"Ctrl+Alt+S"}, (*App).showScenarios},
		{"scenario_1", "Run scenario 1", "Files", nil, (*App).runFlow1},
		{"scenario_2", "Run scenario 2", "Files", nil, (*App).runFlow2},
		{"scenario_3", "Run scenario 3", "Files", nil, (*App).runFlow3},
		{"scenario_4", "Run scenario 4", "Files", nil, (*App).runFlow4},
		{"scenario_5", "Run scenario 5", "Files", nil, (*App).runFlow5},
		{"scenario_6", "Run scenario 6", "Files", nil, (*App).runFlow6},
		{"scenario_7", "Run scenario 7", "Files", nil, (*App).runFlow7},
		{"scenario_8", "Run scenario 8", "Files", nil, (*App).runFlow8},
		{"scenario_9", "Run scenario 9", "Files", nil, (*App).runFlow9},
		{"snapshots", "Snapshots of the system: a file or folder as it was (btrfs, shadow copies, Time Machine)…", "Files", []string{"Ctrl+Alt+T"}, (*App).showSystemSnapshots},
		{"versions", "Versions of a file: earlier states, deleted files, bring back…", "Files", []string{"Ctrl+Alt+V"}, (*App).showVersions},
		{"chronicle", "Chronicle of changes: what was created, changed, deleted, moved, and when…", "Files", []string{"Ctrl+Alt+H"}, (*App).showChronicle},
		{"prochunt", "Suspicious processes: deleted programs, reverse shells, hidden processes…", "Commands", nil, (*App).showProcHunt},
		{"harden", "System hardening audit: kernel, boot, disks, firewall, SSH, updates…", "Commands", nil, (*App).showHarden},
		{"netcap", "Network capture (pcap): who talked to whom, DNS, TLS, HTTP files, passwords; or record one…", "Commands", nil, (*App).showNetcap},
		{"smart", "Disk health (SMART)…", "Commands", nil, (*App).showSmart},
		{"carve", "What is inside a file: embedded files, data after its end, entropy…", "Files", nil, (*App).showCarve},
		{"codec", "Encode / decode: Base64, hex, ROT13, XOR, Morse…", "Commands", nil, (*App).showCodec},
		{"ports", "Open ports: what listens, and who could connect…", "Commands", nil, (*App).showPorts},
		{"logins", "Sign-ins: who logged in, failed, used sudo…", "Commands", nil, (*App).showLogins},
		{"osv", "Vulnerable dependencies of this project (OSV.dev, asks first)…", "Commands", nil, (*App).showOSV},
		{"virustotal", "VirusTotal by hash (asks first)…", "Files", nil, (*App).showVirusTotal},
		{"vt_key", "VirusTotal API key…", "Commands", nil, (*App).showVTKey},
		{"quarantine", "Quarantine: suspicious files kept where they cannot run…", "Files", []string{"Ctrl+Shift+Z"}, (*App).showQuarantine},
		{"quarantine_add", "Move to quarantine…", "Files", nil, (*App).quarantineCurrent},
		{"iocs", "Indicators in a file: addresses, domains, hashes, CVEs…", "Files", []string{"Ctrl+Shift+V"}, (*App).showIOCs},
		{"binfo", "Inspect a program (ELF / PE): hardening, libraries…", "Files", []string{"Ctrl+Shift+F"}, (*App).showBinInfo},
		{"certs", "Certificates and keys here: expiry, weak keys…", "Commands", []string{"Ctrl+Shift+W"}, (*App).showCerts},
		{"permaudit", "Permissions and keys: loose modes, keys without a passphrase…", "Commands", []string{"Ctrl+Shift+X"}, (*App).showPermAudit},
		{"verify", "Verify a download (checksum, signature, origin)…", "Files", []string{"Ctrl+Shift+M"}, (*App).showVerify},
		{"autostart", "What starts by itself (autostart, services, cron…)…", "Commands", []string{"Ctrl+Shift+H"}, (*App).showAutostart},
		{"integrity", "Integrity check: what changed in this folder…", "Commands", []string{"Ctrl+Shift+I"}, (*App).showIntegrity},
		{"vault", "Vault: unlock, lock or make one (age-encrypted folder)…", "Files", []string{"Alt+Shift+Z"}, (*App).vaultCommand},
		{"backups", "Backups (restic snapshots)…", "Files", []string{"Alt+Shift+X"}, (*App).showBackups},
		{"phone", "Send to a phone (QR code)…", "Files", []string{"Alt+Shift+Q"}, (*App).sendToPhone},
		{"rules", "Folder rules (sort files automatically)…", "Files", []string{"Alt+Shift+H"}, (*App).showRules},
		{"similar", "Find similar pictures (resized, recompressed, recoloured)…", "Commands", []string{"Alt+Shift+C"}, (*App).showSimilar},
		{"age", "Encrypt or decrypt files (age: a password or keys)…", "Files", []string{"Alt+Shift+E"}, (*App).ageFiles},
		{"syncthing", "Syncthing: this folder's sync state, conflict copies and old versions…", "Commands", nil, (*App).showSyncthing},
		{"tunnels", "SSH tunnels (port forwarding)…", "Commands", []string{"Alt+Shift+U"}, (*App).showTunnels},
		{"secrets", "Find secrets (keys, tokens, passwords) in files and the git history…", "Commands", []string{"Alt+Shift+K"}, (*App).showSecrets},
		{"hotkeys", "Configure hotkeys…", "Commands", nil, (*App).showHotkeys},
		{"user_commands", "Edit user commands…", "Commands", nil, (*App).showUserCommands},
		{"editor_settings", "Editor…", "Commands", nil, (*App).showEditorSettings},
		// git
		{"git_diff", "Diff with HEAD", "Git", []string{"Ctrl+Shift+G"}, (*App).gitDiff},
		{"git_stage", "Stage / unstage", "Git", []string{"Ctrl+Shift+Insert"}, (*App).gitStage},
		{"git_hunks", "Stage by parts…", "Git", []string{"Alt+Shift+G"}, (*App).gitHunks},
		{"git_discard", "Discard changes…", "Git", nil, (*App).gitDiscard},
		{"git_commit", "Commit…", "Git", []string{"Ctrl+Shift+K"}, (*App).gitCommit},
		{"git_log", "History", "Git", []string{"Ctrl+Shift+L"}, (*App).gitHistory},
		{"git_tree", "Branch tree (all branches)", "Git", nil, (*App).gitTree},
		{"git_review", "Review the changes with Claude", "Git", []string{"Alt+Shift+R"}, (*App).gitReview},
		{"git_blame", "Blame: who changed each line", "Git", []string{"Alt+Shift+B"}, (*App).gitBlame},
		{"git_conflicts", "Resolve conflicts…", "Git", []string{"Alt+Shift+M"}, (*App).gitConflicts},
		{"git_stash", "Stashes…", "Git", []string{"Alt+Shift+S"}, (*App).gitStashes},
		{"git_branch", "Switch branch…", "Git", []string{"Ctrl+Shift+B"}, (*App).gitBranch},
		{"git_pull", "Pull", "Git", nil, (*App).gitPull},
		{"git_push", "Push", "Git", nil, (*App).gitPush},
		{"git_toggle", "Show git status in panels", "Git", nil, (*App).toggleGit},
		// AI
		{"ai_ask", "Ask Claude about the selection…", "AI", []string{"Ctrl+I"}, (*App).askClaude},
		{"ai_summary", "Summary of the file under the cursor (quick view)", "AI", []string{"Alt+Shift+I"}, (*App).summarize},
		{"ai_script", "Write a script…", "AI", []string{"Alt+Shift+W"}, (*App).writeScript},
		{"ai_organize", "Organize files by description…", "AI", []string{"Alt+Shift+O"}, (*App).organize},
		{"ai_search", "Search by meaning…", "AI", []string{"Alt+Shift+F"}, (*App).searchByMeaning},
		{"ai_knowledge", "Knowledge base for the AI (rules and reference)…", "AI", nil, (*App).openKnowledge},
		{"ai_guide", "Build a guide from links…", "AI", []string{"Alt+Shift+L"}, (*App).buildGuide},
		{"osint", "OSINT: what open sources say about a photo, a domain, an IP, a phone number or a user name…", "AI", []string{"Alt+Shift+N"}, (*App).showOSINT},
		{"mydata", "My data: a password in the leaks, photos that give away the place, removing your number…", "AI", []string{"Alt+Shift+Y"}, (*App).showMyData},
		{"ai_settings", "AI settings (Claude or a local model)…", "AI", nil, func(a *App) { a.showAISettings(nil, nil) }},
		{"places", "Places for photos: a detailed list of villages for a country or the world…", "AI", nil, (*App).showPlaces},
		{"ai_switch", "Switch the AI: Claude or the local model", "AI", []string{"Alt+Shift+A"}, (*App).toggleAIProvider},
		{"ai_reasoning", "Reasoning of the local model: automatic, with, without", "AI", []string{"Alt+Shift+T"}, (*App).cycleReasoning},
		// plugins
		{"plugins", "Manage plugins…", "Plugins", nil, (*App).showPlugins},
		{"plugins_reload", "Reload plugins", "Plugins", nil, (*App).reloadPlugins},
		{"plugins_api", "Plugin API reference", "Plugins", nil, (*App).showPluginAPI},
		// navigation & tabs
		{"back", "History back", "Tabs", []string{"Alt+Left"}, func(a *App) { a.activePanel().back() }},
		{"forward", "History forward", "Tabs", []string{"Alt+Right"}, func(a *App) { a.activePanel().forward() }},
		{"new_tab", "New tab", "Tabs", []string{"Ctrl+T"}, (*App).newTab},
		{"sessions", "Sessions: the tabs of both panels kept under a name…", "Tabs", []string{"Alt+S"}, (*App).showSessions},
		{"close_tab", "Close tab", "Tabs", []string{"Ctrl+W"}, func(a *App) { p := a.activePanel(); p.closeTab(p.active) }},
		{"next_tab", "Next tab", "Tabs", []string{"Ctrl+Tab"}, func(a *App) { a.activePanel().nextTab(1) }},
		{"prev_tab", "Previous tab", "Tabs", []string{"Ctrl+Shift+Tab"}, func(a *App) { a.activePanel().nextTab(-1) }},
		{"open_new_tab", "Open folder in new tab", "Tabs", []string{"Ctrl+Up"}, (*App).openInNewTab},
		// network
		{"connect", "Connect…", "Network", []string{"Ctrl+N"}, func(a *App) { a.showConnect(vfs.ConnParams{Proto: "sftp"}) }},
		{"disconnect", "Disconnect current", "Network", nil, (*App).disconnectCurrent},
		{"cloud", "Cloud storage (rclone)…", "Network", []string{"Ctrl+Shift+N"}, (*App).showCloud},
		{"peers", "Other computers (TwinFM): open their folders, share yours…", "Network", []string{"Ctrl+Alt+N"}, (*App).showPeers},
		{"localsend", "LocalSend: send files to phones and computers nearby, receive from them…", "Network", []string{"Ctrl+Alt+P"}, (*App).showLocalSend},
		{"web_access", "Phone access (browser): your shared folders on the phone…", "Network", []string{"Ctrl+Alt+B"}, (*App).showWebAccess},
		// view
		{"hidden", "Show hidden files", "View", []string{"Ctrl+H"}, (*App).toggleHidden},
		{"thumbs", "Thumbnails / list", "View", []string{"Ctrl+G"}, (*App).toggleThumbs},
		{"sections", "Menu sections: show or hide groups of commands (administration, security, OSINT…)…", "View", nil, (*App).showSections},
		{"theme", "Toggle dark / light theme", "View", nil, (*App).toggleTheme},
		{"themes", "Theme: neon, ocean, forest, sand, high contrast…", "View", nil, (*App).showThemes},
		{"highlight", "Active panel highlight: style and colour…", "View", nil, (*App).showHighlight},
		{"look", "Text: font and size…", "View", nil, (*App).showLook},
		{"language", "Language…", "View", nil, (*App).showLanguage},
		{"icons", "Icons: the system's, an icon theme, colour or plain…", "View", nil, (*App).showIcons},
		{"sort_name", "Sort by name", "View", []string{"Ctrl+F3"}, func(a *App) { a.activePanel().setSort(vfs.SortName) }},
		{"sort_ext", "Sort by extension", "View", []string{"Ctrl+F4"}, func(a *App) { a.activePanel().setSort(vfs.SortExt) }},
		{"sort_time", "Sort by date", "View", []string{"Ctrl+F5"}, func(a *App) { a.activePanel().setSort(vfs.SortTime) }},
		{"sort_size", "Sort by size", "View", []string{"Ctrl+F6"}, func(a *App) { a.activePanel().setSort(vfs.SortSize) }},
		// bookmarks
		{"bookmarks", "Bookmarks / drives…", "Bookmarks", []string{"Ctrl+D"}, func(a *App) { a.showLocationMenu(a.activePanel(), nil) }},
		{"loc_left", "Drives / bookmarks (left)", "Bookmarks", []string{"Alt+F1"}, func(a *App) { a.showLocationMenu(a.panels[0], nil) }},
		{"loc_right", "Drives / bookmarks (right)", "Bookmarks", []string{"Alt+F2"}, func(a *App) { a.showLocationMenu(a.panels[1], nil) }},
		{"add_bookmark", "Bookmark current folder", "Bookmarks", []string{"Ctrl+B"}, (*App).addBookmark},
		{"manage_bookmarks", "Manage bookmarks…", "Bookmarks", nil, (*App).manageBookmarks},
		{"guide", "User guide", "Help", nil, (*App).showGuide},
		{"help", "Keyboard shortcuts", "Help", []string{"F1"}, (*App).showHelp},
		{"check_updates", "Check for updates…", "Help", nil, func(a *App) { a.checkUpdates(true) }},
		{"about", "About TwinFM", "Help", nil, (*App).showAbout},
	}
}

func actionByID(id string) *Action {
	for i := range actions {
		if actions[i].ID == id {
			return &actions[i]
		}
	}
	return nil
}

// keysFor returns the effective keys of an action (user override or defaults).
func (a *App) keysFor(id string) []string {
	if v, ok := a.cfg.Hotkeys[id]; ok {
		return splitKeys(v)
	}
	if act := actionByID(id); act != nil {
		return act.Defaults
	}
	for _, uc := range a.cfg.UserCommands {
		if "user:"+uc.Name == id {
			return splitKeys(uc.Keys)
		}
	}
	if c := a.pluginCommand(id); c != nil {
		return splitKeys(c.Keys)
	}
	return nil
}

func splitKeys(s string) []string {
	var out []string
	for _, k := range strings.Split(s, ",") {
		if k = normalizeKey(strings.TrimSpace(k)); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// normalizeKey orders modifiers canonically: Ctrl+Alt+Shift+Super+Key.
func normalizeKey(k string) string {
	if k == "" {
		return ""
	}
	parts := strings.Split(k, "+")
	key := parts[len(parts)-1]
	if key == "" && len(parts) >= 2 { // "Ctrl++"
		key = "+"
		parts = parts[:len(parts)-1]
	}
	var m fyne.KeyModifier
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(p) {
		case "ctrl", "control":
			m |= fyne.KeyModifierControl
		case "alt":
			m |= fyne.KeyModifierAlt
		case "shift":
			m |= fyne.KeyModifierShift
		case "super", "win", "cmd":
			m |= fyne.KeyModifierSuper
		}
	}
	if len(key) == 1 {
		key = strings.ToUpper(key)
	}
	return modString(m) + key
}

// rebuildBindings computes key -> action id, including user commands.
func (a *App) rebuildBindings() {
	a.bindings = map[string]string{}
	for _, act := range actions {
		for _, k := range a.keysFor(act.ID) {
			a.bindings[k] = act.ID
		}
	}
	for _, uc := range a.cfg.UserCommands {
		for _, k := range splitKeys(uc.Keys) {
			a.bindings[k] = "user:" + uc.Name
		}
	}
	if a.plugins != nil {
		for _, c := range a.plugins.Commands() {
			for _, k := range a.keysFor(pluginPrefix + c.ID) {
				if _, taken := a.bindings[k]; !taken { // built-in keys win
					a.bindings[k] = pluginPrefix + c.ID
				}
			}
		}
	}
	a.registerCanvasShortcuts()
}

// runAction executes an action or user command by id.
func (a *App) runAction(id string) bool {
	if strings.HasPrefix(id, pluginPrefix) {
		if c := a.pluginCommand(id); c != nil {
			a.runPlugin(c)
			return true
		}
		return false
	}
	if strings.HasPrefix(id, "user:") {
		for _, uc := range a.cfg.UserCommands {
			if "user:"+uc.Name == id {
				a.runUserCommand(uc)
				return true
			}
		}
		return false
	}
	if act := actionByID(id); act != nil && act.Run != nil {
		act.Run(a)
		return true
	}
	return false
}

// dispatchKey runs the action bound to a key string like "Ctrl+T".
func (a *App) dispatchKey(k string) bool {
	if id, ok := a.bindings[normalizeKey(k)]; ok {
		return a.runAction(id)
	}
	return false
}

// parseKey converts "Ctrl+Shift+T" to a key name and modifiers.
func parseKey(k string) (fyne.KeyName, fyne.KeyModifier) {
	k = normalizeKey(k)
	parts := strings.Split(k, "+")
	key := parts[len(parts)-1]
	var m fyne.KeyModifier
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "Ctrl":
			m |= fyne.KeyModifierControl
		case "Alt":
			m |= fyne.KeyModifierAlt
		case "Shift":
			m |= fyne.KeyModifierShift
		case "Super":
			m |= fyne.KeyModifierSuper
		}
	}
	return fyne.KeyName(key), m
}

// registerCanvasShortcuts makes bound shortcuts work when no widget is focused.
func (a *App) registerCanvasShortcuts() {
	if a.win == nil {
		return
	}
	c := a.win.Canvas()
	altShortcut = func(s fyne.Shortcut) bool {
		if _, ok := a.bindings[normalizeKey(shortcutKey(s))]; !ok {
			return false
		}
		a.canvasShortcut(s)
		return true
	}
	for _, s := range []fyne.Shortcut{&fyne.ShortcutSelectAll{}, &fyne.ShortcutCopy{}, &fyne.ShortcutPaste{}, &fyne.ShortcutCut{},
		// a dialog's main action (onCtrlEnter), when no entry has the keyboard
		&desktop.CustomShortcut{KeyName: fyne.KeyReturn, Modifier: fyne.KeyModifierControl},
		&desktop.CustomShortcut{KeyName: fyne.KeyEnter, Modifier: fyne.KeyModifierControl}} {
		c.AddShortcut(s, a.canvasShortcut)
	}
	for k := range a.bindings {
		name, m := parseKey(k)
		if m&(fyne.KeyModifierControl|fyne.KeyModifierAlt|fyne.KeyModifierSuper) != 0 {
			c.AddShortcut(&desktop.CustomShortcut{KeyName: name, Modifier: m}, a.canvasShortcut)
		}
	}
}

// canvasShortcut runs a shortcut that no focused widget took. While a dialog
// or menu is on top only the operations list may open (the progress dialog
// offers it): Ctrl+W, Ctrl+U, Ctrl+D... must not act on the panels behind a
// question such as "File exists".
func (a *App) canvasShortcut(s fyne.Shortcut) {
	if a.win.Canvas().Overlays().Top() != nil && a.bindings[normalizeKey(shortcutKey(s))] != "jobs" {
		// Ctrl+Enter is the dialog's own main action, if it has one
		if isCtrlEnter(s) {
			ctrlEnterTop(a.win)
		}
		return
	}
	if isCtrlEnter(s) && !a.dispatchKey(shortcutKey(s)) {
		// not bound: the key it was before it was a shortcut, for the
		// viewer or editor shown, else the file list
		ev := &fyne.KeyEvent{Name: fyne.KeyReturn}
		if f := a.activeDoc(); f != nil {
			f.focus()
			if o := a.win.Canvas().Focused(); o != nil {
				o.TypedKey(ev)
			}
			return
		}
		a.handleKey(a.activePanel(), ev.Name, fyne.KeyModifierControl)
		return
	}
	a.handleShortcut(s)
}

// menuItem creates a menu entry for an action, showing its current keys.
func (a *App) menuItem(id string) *fyne.MenuItem {
	act := actionByID(id)
	label := act.Title
	item := fyne.NewMenuItem(label, func() { a.runAction(id) })
	if ks := a.keysFor(id); len(ks) > 0 {
		if runtime.GOOS == "darwin" {
			// a native menu would take the keys as its own
			item.Label += "  (" + strings.Join(ks, " / ") + ")"
		} else {
			item.Shortcut = menuKeys(strings.Join(ks, "  "))
		}
	}
	item.IsQuit = id == "quit" // Fyne adds its own Quit to a menu without one
	return item
}

// menuKeys shows an action's keys at the right of its menu item, dimmed,
// in a column of their own. Fyne only draws a menu item's shortcut on
// Linux and Windows (the keys stay TwinFM's own, as before).
type menuKeys string

func (k menuKeys) ShortcutName() string  { return string(k) }
func (k menuKeys) Key() fyne.KeyName     { return fyne.KeyName(k) }
func (k menuKeys) Mod() fyne.KeyModifier { return 0 }

// groupMenu lists a group's commands of the sections shown. In a menu
// that has the file manager's own commands too, each section's are a
// submenu, so a long menu stays short. The submenus come first: Fyne
// places a submenu as if its menu were not scrolled, so in a menu taller
// than the window (Files, Commands on a laptop screen) one at the bottom
// opened below the window's edge, out of sight.
func (a *App) groupMenu(group, title string, extra ...*fyne.MenuItem) *fyne.Menu {
	var items []*fyne.MenuItem
	bySection := map[string][]*fyne.MenuItem{}
	own := 0
	for _, act := range actions {
		if act.Group != group {
			continue
		}
		s := actionSection(act)
		if s == "" {
			own++
		}
		if a.sectionOn(s) {
			bySection[s] = append(bySection[s], a.menuItem(act.ID))
		}
	}
	if own == 0 { // a menu of one section (Git, AI, Admin): as it is
		for _, act := range actions {
			if act.Group == group && a.sectionOn(actionSection(act)) {
				items = append(items, a.menuItem(act.ID))
			}
		}
		return fyne.NewMenu(trGroup(title), append(items, extra...)...)
	}
	items = nil
	for _, s := range sections {
		if sub := bySection[s.id]; len(sub) > 0 {
			it := fyne.NewMenuItem(tr(s.name), nil)
			it.ChildMenu = fyne.NewMenu("", sub...)
			items = append(items, it)
		}
	}
	if len(items) > 0 {
		items = append(items, fyne.NewMenuItemSeparator())
	}
	items = append(items, bySection[""]...)
	return fyne.NewMenu(trGroup(title), append(items, extra...)...)
}

func (a *App) buildMenu() *fyne.MainMenu {
	cmds := a.groupMenu("Commands", "Commands")
	if len(a.cfg.UserCommands) > 0 {
		var ucItems []*fyne.MenuItem
		names := make([]string, 0, len(a.cfg.UserCommands))
		for _, uc := range a.cfg.UserCommands {
			names = append(names, uc.Name)
		}
		sort.Strings(names)
		for _, n := range names {
			n := n
			label := n
			for _, uc := range a.cfg.UserCommands {
				if uc.Name == n && uc.Keys != "" {
					label += "  (" + uc.Keys + ")"
				}
			}
			ucItems = append(ucItems, fyne.NewMenuItem(label, func() { a.runAction("user:" + n) }))
		}
		sub := fyne.NewMenuItem(tr("User commands"), nil)
		sub.ChildMenu = fyne.NewMenu("", ucItems...)
		// with the other submenus, at the top (see groupMenu)
		n := 0
		for n < len(cmds.Items) && cmds.Items[n].ChildMenu != nil {
			n++
		}
		head := append([]*fyne.MenuItem{}, cmds.Items[:n]...)
		head = append(head, sub)
		if n == 0 {
			head = append(head, fyne.NewMenuItemSeparator())
		}
		cmds.Items = append(head, cmds.Items[n:]...)
	}
	files := a.groupMenu("Files", "Files")
	// Quit last, under a line: Fyne adds a second one otherwise
	for i, it := range files.Items {
		if it.IsQuit {
			files.Items = append(append(files.Items[:i:i], files.Items[i+1:]...), fyne.NewMenuItemSeparator(), it)
			break
		}
	}
	var menus []*fyne.Menu
	for _, m := range []*fyne.Menu{
		files,
		a.groupMenu("Select", "Select"),
		cmds,
		a.groupMenu("Tabs", "Tabs"),
		a.groupMenu("Network", "Network"),
		a.groupMenu("Git", "Git"),
		a.groupMenu("Admin", "Admin"),
		a.groupMenu("AI", "AI"),
		a.groupMenu("View", "View"),
		a.groupMenu("Bookmarks", "Bookmarks"),
		a.pluginMenu(),
		a.groupMenu("Help", "Help"),
	} {
		if m != nil && len(m.Items) > 0 { // a menu all of hidden sections goes
			menus = append(menus, m)
		}
	}
	return fyne.NewMainMenu(menus...)
}

func isCtrlEnter(s fyne.Shortcut) bool {
	cs, ok := s.(*desktop.CustomShortcut)
	return ok && cs.Modifier == fyne.KeyModifierControl && (cs.KeyName == fyne.KeyReturn || cs.KeyName == fyne.KeyEnter)
}
