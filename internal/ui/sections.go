package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// Sections of the menu: groups of commands beyond the file manager's own
// that can be hidden from the menus (View → Menu sections). A hidden
// command keeps its keys and is still found by Ctrl+Shift+P; nothing is
// taken out of the program.

type section struct {
	id, name, desc string
	on             bool // shown on a first start
}

var sections = []section{
	{"git", "Git", "status in the panels, commit, history, branches, conflicts", true},
	{"ai", "AI", "Claude or a local model: questions, summaries, scripts, search by meaning, pictures by what they show", true},
	{"media", "Pictures, video and documents", "convert pictures, read text (OCR), sort photos, video, to PDF, PDF tools, watermark, music tags", true},
	{"organize", "Tags, smart folders and scenarios", "colour tags, saved searches, chains of steps, folder rules", true},
	{"history", "Versions and history", "versions of files, chronicle of changes, system snapshots, timeline, backups", true},
	{"share", "Sharing and sync", "clouds, other computers, phones, LocalSend, Syncthing", true},
	{"admin", "System administration", "containers, virtual machines, services, processes, devices, ports, journal, firewall", false},
	{"security", "Security", "secrets, malware, integrity, hardening, network capture, quarantine, encryption", false},
	{"osint", "OSINT", "what open sources say, my data in leaks, checking an e-mail", false},
}

// sectionOf names the section of a command; one of no section is always
// shown. The Git menu is all "git", the AI menu "ai" unless named here.
var sectionOf = map[string]string{
	"search_pictures": "ai",

	"pictures": "media", "ocr": "media", "photo_sort": "media", "video_tools": "media", "to_pdf": "media",
	"md_html": "media", "watermark": "media", "music_tags": "media", "pdf": "media", "similar": "media", "places": "media",

	"tags": "organize", "tag_red": "organize", "tag_orange": "organize", "tag_yellow": "organize", "tag_green": "organize",
	"tag_blue": "organize", "tag_purple": "organize", "tag_gray": "organize", "smart_folders": "organize", "smart_new": "organize",
	"scenarios": "organize", "scenario_1": "organize", "scenario_2": "organize", "scenario_3": "organize", "scenario_4": "organize",
	"scenario_5": "organize", "scenario_6": "organize", "scenario_7": "organize", "scenario_8": "organize", "scenario_9": "organize",
	"rules": "organize",

	"versions": "history", "chronicle": "history", "snapshots": "history", "timeline": "history", "backups": "history",

	"cloud": "share", "peers": "share", "localsend": "share", "web_access": "share", "phone": "share", "syncthing": "share",

	"containers": "admin", "vms": "admin", "services": "admin", "journal": "admin", "devices": "admin", "processes": "admin",
	"ports": "admin", "smart": "admin", "tunnels": "admin", "lan": "admin", "logins": "admin", "autostart": "admin", "firewall": "admin",

	"carve": "security", "virustotal": "security", "vt_key": "security", "quarantine": "security", "quarantine_add": "security",
	"iocs": "security", "binfo": "security", "verify": "security", "vault": "security", "age": "security", "decoys": "security",
	"memdump": "security", "progcap": "security", "maldoc": "security", "malscan": "security", "sandbox": "security",
	"sbom": "security", "prochunt": "security", "harden": "security", "netcap": "security", "osv": "security", "certs": "security",
	"permaudit": "security", "integrity": "security", "secrets": "security", "codec": "security", "dockeraudit": "security",
	"sitecheck": "security",

	"osint": "osint", "mydata": "osint", "mailcheck": "osint",
}

func actionSection(act Action) string {
	if s, ok := sectionOf[act.ID]; ok {
		return s
	}
	switch act.Group {
	case "Git":
		return "git"
	case "AI":
		return "ai"
	}
	return ""
}

// sectionOn says whether a section's commands are in the menus.
func (a *App) sectionOn(id string) bool {
	if id == "" || a.cfg.Sections == nil {
		return true
	}
	if on, ok := a.cfg.Sections[id]; ok {
		return on
	}
	for _, s := range sections { // one added later: as on a first start
		if s.id == id {
			return s.on
		}
	}
	return true
}

// firstSections sets the sections of a first start: the file manager
// with what most people use; administration, security and OSINT hidden.
func (a *App) firstSections() {
	if !a.cfg.Fresh || a.cfg.Sections != nil {
		return
	}
	a.cfg.Sections = map[string]bool{}
	for _, s := range sections {
		a.cfg.Sections[s.id] = s.on
	}
}

func (a *App) showSections() {
	counts := map[string]int{}
	for _, act := range actions {
		counts[actionSection(act)]++
	}
	var rows []fyne.CanvasObject
	for _, s := range sections {
		s := s
		c := widget.NewCheck(fmt.Sprintf("%s (%d)", tr(s.name), counts[s.id]), func(on bool) {
			if a.cfg.Sections == nil {
				a.cfg.Sections = map[string]bool{}
				for _, o := range sections {
					a.cfg.Sections[o.id] = true
				}
			}
			a.cfg.Sections[s.id] = on
			_ = a.cfg.Save()
			if a.reading == nil {
				a.win.SetMainMenu(a.buildMenu())
			}
		})
		c.Checked = a.sectionOn(s.id)
		d := widget.NewLabel(tr(s.desc))
		d.Wrapping = fyne.TextWrapWord
		d.Importance = widget.LowImportance
		rows = append(rows, c, container.NewPadded(d))
	}
	note := widget.NewLabel(fmt.Sprintf(tr("The file manager's own %d commands are always there. A hidden section only leaves the menus: its commands keep their keys and Ctrl+Shift+P still finds them."), counts[""]))
	note.Wrapping = fyne.TextWrapWord
	body := container.NewBorder(note, nil, nil, nil, container.NewVScroll(container.NewVBox(rows...)))
	var d *dialog.CustomDialog
	content, k := withKeys(body, func() { d.Hide() }, func() { d.Hide() })
	d = dialog.NewCustom(tr("Menu sections"), tr("Close"), content, a.win)
	d.SetOnClosed(a.focusActive)
	d.Resize(fyne.NewSize(640, 620))
	showDialog(a.win, d)
	a.win.Canvas().Focus(k)
}
