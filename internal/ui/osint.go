package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"fyne.io/fyne/v2/lang"
	"io"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"twinfm/internal/ai"
	"twinfm/internal/geo"
	"twinfm/internal/media"
	"twinfm/internal/osint"
	"twinfm/internal/pics"
	"twinfm/internal/platform"
	"twinfm/internal/vfs"
)

// osintPrompt is the one instruction every model gets for OSINT, Claude
// and local ones alike: the method, the tools and the limits. A bullet
// starting "- [kind …]" is only for those kinds of target: osintPromptFor
// keeps the ones that apply, so a small model's context holds the
// material.
const osintPrompt = `You are the OSINT assistant inside TwinFM, a file manager. The user investigates a photo or another file, a domain, an IP address, an e-mail address, a phone number, a user name, a file hash, a Bitcoin or Ethereum address, a MAC address or a place and a time with open sources, and shows you what TwinFM has already found.

Method:
- Separate facts from guesses. Facts are what the material says and where it comes from (EXIF, DNS, RDAP, certificate logs, Shodan InternetDB, RIPEstat's routing data, the Internet Archive, a visit to the site, the numbering plan of a phone number, a file's hashes, an address's own format). An IP's place from a geolocation database is a guess, often the company's seat: never where a person is. A guess says what it rests on and how sure it is (likely, possible, unlikely).
- Never invent anything. Every name, account, profile link, address, e-mail, phone, port, date and place you state must be in the material word for word, and say where it is from (which tool's output or lookup). Never write what a search "would probably" find, never give example accounts or sample profiles. If a search has not been run yet, say so plainly and name the tool and exact command that searches; if a tool found nothing, say it found nothing.
- Tools' output: report what it found exactly as it is (sites, links, user names), and what it did not find. Sherlock and Maigret only check that a site answers for the name: many sites answer for any name, so their lists hold false positives. Call each "reported by Sherlock, not checked", never an account that exists, and say to open the links to check; a real account can still belong to another person with the same name. PhoneInfoga's links are search queries, not results. holehe's [+] means a site says the address is registered there.
- [username] On the big social networks Sherlock is weak (checked in December 2026): it reports TikTok for any name, misses Instagram accounts and has no Facebook; Maigret got Instagram, Facebook, X and Snapchat right, so prefer it there. The profile links TwinFM lists are addresses, not findings. "Accounts with this name (each site's own answer)" and a program's list "against the sites' own answers" are the sites' own yes or no: such an account exists (whose it is, the name does not tell); where a site's answer disagrees with Sherlock or Maigret, the site is right.
- Commands: give only the commands listed under the tools, with their programs; never make up a program, an option or a container command. For a web site, give its link.
- [photo domain] Check one source against another: a photo's GPS position against what the picture shows (landscape, buildings, writing, which side the traffic drives on); its time against the light and shadows (SunCalc); a domain's registration against its certificates and DNS.
- [photo] For a photo without a position: read the clues (language and script of signs, architecture, vegetation, terrain, road markings, plugs, licence plates, weather) and narrow down country, region and town step by step.
- [photo] "Signs of editing" are what the file says of itself: an editor's name, an editing history, a thumbnail that differs from the picture, Content Credentials. Report them as signs, never as proof that the picture was or was not faked: none found proves nothing. TwinFM does not check Content Credentials' signature: say to check it at contentcredentials.org/verify. A mark of generative AI in the file is what its maker wrote; a picture without one may still be generated.
- [file] "Active content" is what TwinFM found in a document's bytes without opening it: macros, scripts, embedded files, DDE, things loaded from outside. Say what each can do, as the section says; having it does not make the document malicious, and "none found" does not make it safe. Never tell the user to enable macros or editing to see more.
- [domain url] The website visit's TLS, chain, HSTS, CSP, framing and cookie lines describe how the site is set up: a "WEAK" there is a weakness of its setup that the visit saw, not a sign that the site was broken into or is fraudulent; old TLS or a missing header is common on honest sites.
- [email] "Profiles the address's owner published" are what the owner wrote about themself (Gravatar) or confirmed (an OpenPGP key on keys.openpgp.org): report them as the owner's own statements, not checked facts. "Not checked" means the service did not answer, not that there is nothing. The mail provider is read from the mail servers' names.
- [phone] A phone number: its country, area, type and the carrier its range was given to come from the numbering plan, not from a lookup (the number may have moved to another carrier). Reviews, spam reports and caller-ID names are only on the sites listed: until the user opens them there are none in the material. A caller-ID name is what other users saved, not a checked owner.
- [file] A document's metadata (author, who saved it, company, programs, dates) is what the file says, and anyone can write it: a name there is not proof of who wrote the text.
- [file hash crypto mac] A file, a hash, a crypto or MAC address: the hashes, the address type and checksum, and the MAC's bits are read offline. Antivirus verdicts, sandbox reports, balances, transactions and the maker are only on the sites listed: until the user opens them there are none in the material. Who owns a crypto address is not on the network.
- [asn org] An AS: its holder and announced blocks come from RIPEstat. A company's ИНН or ОГРН: only the check digit and what the number encodes are read; its name, address and director are in the register (the ЕГРЮЛ and Прозрачный бизнес links), not in the material until the user opens them.
- [url] A link: what it shows (another site behind "@", look-alike letters, a bare address, a shortener, a new domain) is read offline; where it leads is known only after "Follow the link". Say whether it looks like phishing and why, from the warnings.
- [headers] E-mail headers: they are read offline. Only the receiving server's verdicts (SPF, DKIM, DMARC) and the Received headers it and later servers added can be trusted; the sender writes everything else, the lower Received headers too. Say whether it looks like spoofing or phishing and why, from the warnings in the material.
- [domain] A certificate's date (crt.sh, certificate logs) is when it was issued: the name existed by then, maybe long before. Write "existed by <date>" (in Russian «существовал уже к <дате>», «не позже <даты>»), never "not earlier than" («не ранее»). It is not when the domain was registered: that is in RDAP/WHOIS.
- [ip domain url] Network programs (ping, traceroute, dig, nslookup, host, whois) only read what is public. Nmap actively scans the host: suggest it only for a host the user says is theirs or that they may test.
- [domain ip email username phone hash file crypto] Search engine queries (dorks): the ready ones are listed; you may write others with Google's operators (site:, filetype:, inurl:, intitle:, ext:, intext:, OR). A query is not a result: say what it may find, never what it found.
- Suggest next steps with the tools below, the installed ones first, with the exact command or what to open; for a map search write an Overpass QL query in an "overpass" code block.

Limits: searching open sources is the job: run the tools on user names, e-mail addresses, domains, IP addresses and photos and report what they found. Help with the user's own data, security work on systems they may test, journalism and research. Do not work out a private person's home address, daily routine, movements or family, do not try to find out who owns a private person's phone number beyond what the listed sites show the user, and do not help to get into anyone's accounts: say that part briefly, and still do the search that is acceptable (the public accounts with the user name, with the tools).

Answer in the language of the user's question, in Markdown, short: findings first, then next steps.`

// osintToolsText lists the tools for a kind of target for the model.
func osintToolsText(k osint.Kind, target string) string {
	run, rest := osintToolsParts(k, target)
	return run + rest
}

// osintToolsParts is the list in two: the programs that can be run here
// (they go at the very start of the material, which a small model's
// context keeps when it cuts the middle), and the rest.
func osintToolsParts(k osint.Kind, target string) (runnable, rest string) {
	if target == "" {
		target = "TARGET"
	}
	// what can be run first, then the sites, then what is not installed:
	// a small model's context may cut the end of the list
	var run, sites, absent strings.Builder
	for _, t := range osint.For(k) {
		if !t.Covers(k, target) {
			continue
		}
		w, state := &sites, "a web site: "+t.LinkFor(k, target)
		if len(t.Bins) > 0 {
			switch {
			case t.Runnable() && t.Console():
				w, state = &run, "can be run (interactive, in the terminal): "+t.Command("")
			case t.Runnable():
				w, state = &run, "can be run by TwinFM, id "+t.ID+"; command: "+t.Command(target)
			default:
				w, state = &absent, "not installed; install: "+t.InstallHint()
			}
		}
		fmt.Fprintf(w, "- %s: %s (%s)\n", t.Name, t.What, state)
	}
	if run.Len() > 0 {
		runnable = "Tools that can be run here:\n" + run.String() + "\n"
	}
	return runnable, "Tools (installed ones can be run from TwinFM's terminal):\n" + sites.String() + absent.String()
}

// osintView is the OSINT panel: a target, what the lookups found, the
// tools, and the AI.
type osintView struct {
	a       *App
	frame   *docFrame
	input   *dlgEntry
	report  *widget.RichText
	tools   *fyne.Container
	column  *fyne.Container // the report above the tools: laid out again when the report grows
	scroll  *container.Scroll
	showing string // what the report is of (kind, target, file): another one starts at the top
	status  *widget.Label

	kind   osint.Kind
	target string
	text   string // the report, Markdown, for the AI
	// graph links what every report of the panel named: the case
	graph *osint.Graph

	// a photo
	fs      vfs.FS
	path    string
	local   string // its OS path, when it has one
	exif    *pics.Exif
	pending *dialog.ConfirmDialog // the question before running the model's choice
	ctx     context.Context
	stop    context.CancelFunc

	// the reports before a finding was clicked, for Back (Alt+Left)
	back    []osintState
	backBtn *widget.Button

	// the sources asked for the report, for Save as evidence; nil for a
	// report opened from a file
	log *osint.Log
	// a list's rows, for Save as CSV
	rows []osint.BatchRow
	// the last lookup, for Watch
	found *osint.Report
	// a video file's metadata, for its key frames and its place
	video *osint.Video
}

// osintState is a report the panel showed: what Back returns to.
type osintState struct {
	kind                osint.Kind
	target, text, input string
	fs                  vfs.FS
	path, local         string
	exif                *pics.Exif
	log                 *osint.Log
	rows                []osint.BatchRow
	video               *osint.Video
}

// maxBack is how many reports Back keeps.
const maxBack = 50

// showOSINT opens the OSINT panel: for a photo under the cursor, about
// it; otherwise with the selection's name (or nothing) as the target.
// systemRegion is the system's country code ("RU" from ru-RU), "" if
// unknown: a phone number typed without "+" is read in it.
func systemRegion() string {
	l := strings.ReplaceAll(string(lang.SystemLocale()), "_", "-")
	if t := os.Getenv("LC_TELEPHONE"); t != "" && t != "C" && t != "POSIX" { // Linux: the region for phone numbers
		l = strings.ReplaceAll(strings.SplitN(t, ".", 2)[0], "_", "-")
	}
	parts := strings.Split(l, "-")
	for _, p := range parts[1:] {
		if len(p) == 2 {
			return strings.ToUpper(p)
		}
	}
	return ""
}

func (a *App) showOSINT() {
	if osint.DefaultRegion == "" {
		osint.DefaultRegion = systemRegion()
	}
	v := &osintView{a: a, graph: osint.NewGraph()}
	v.ctx, v.stop = context.WithCancel(context.Background())
	f := newDocFrame(a)
	f.owner = v
	v.frame = f
	f.onClosed = v.stop
	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, fn)
		b.Importance = widget.LowImportance
		return b
	}
	aiBtn := low("", theme.ComputerIcon(), a.toggleAIProvider)
	reasonBtn := low("", theme.MediaReplayIcon(), a.cycleReasoning)
	showAI := func() {
		if a.aiLocal() {
			aiBtn.SetText(tr("Local model"))
			reasonBtn.SetText(tr("Reasoning: ") + map[string]string{"": tr("auto"), "on": tr("on"), "off": tr("off")}[a.reasoning()])
			reasonBtn.Show()
		} else {
			aiBtn.SetText("Claude")
			reasonBtn.Hide()
		}
	}
	showAI()
	stopWatch := a.watchAI(showAI)
	f.onClosed = func() { stopWatch(); v.stop() }
	v.backBtn = low(tr("Back"), theme.NavigateBackIcon(), v.goBack)
	v.backBtn.Disable()
	header, _ := docHeader(tr("OSINT: open sources"),
		v.backBtn,
		low(tr("Save"), theme.DocumentSaveIcon(), v.saveReport),
		low(tr("Save as evidence"), theme.DocumentPrintIcon(), v.saveEvidence),
		low(tr("Graph"), theme.GridIcon(), v.showGraph),
		low(tr("E-mail headers"), theme.MailComposeIcon(), v.askHeaders),
		low(tr("My data"), theme.AccountIcon(), a.showMyData),
		low(tr("AI: next step"), theme.MediaSkipNextIcon(), v.nextStep),
		low(tr("Ask the AI"), theme.QuestionIcon(), v.askAI),
		low("", theme.ViewFullScreenIcon(), func() { f.toggleMaximize() }),
		low("", theme.CancelIcon(), f.Close))
	v.input = newDlgEntry()
	v.input.SetPlaceHolder(tr("domain, link, IP, AS, e-mail, phone, @user name, ИНН/ОГРН, hash, crypto or MAC address — Enter looks it up"))
	v.input.onEnter = v.lookup
	v.input.onEsc = f.Close
	v.input.keys = map[fyne.KeyName]func(){fyne.KeyF10: f.Close} // as in the other views: F10 closes the view first
	v.input.altKeys = map[fyne.KeyName]func(){fyne.KeyLeft: v.goBack}
	v.input.ctrlKeys = map[fyne.KeyName]func(){fyne.KeyI: v.askAI, fyne.KeyN: v.nextStep, fyne.KeyH: v.askHeaders, fyne.KeyS: v.saveReport}
	look := widget.NewButtonWithIcon(tr("Look up"), theme.SearchIcon(), v.lookup)
	look.Importance = widget.HighImportance
	note := widget.NewLabel(tr("Looking up sends only the name or the address (not your files) to rdap.org, crt.sh, Shodan InternetDB, RIPEstat, the Internet Archive and, for a Bitcoin address, blockstream.info, never to the target itself; files, phone numbers and other crypto addresses are read on this computer. Ctrl+I asks the AI about what was found; Ctrl+N lets it choose the next tool to run. Click a domain, an address or a link in the report to look it up in turn; Alt+Left goes back."))
	note.Wrapping = fyne.TextWrapWord
	note.Importance = widget.LowImportance
	v.report = widget.NewRichTextFromMarkdown("")
	v.report.Wrapping = fyne.TextWrapWord
	v.tools = container.NewVBox()
	v.status = widget.NewLabel("")
	v.status.Truncation = fyne.TextTruncateEllipsis
	top := container.NewVBox(header, container.NewBorder(nil, nil, nil, container.NewHBox(look, aiBtn, reasonBtn), v.input), note)
	v.column = container.NewVBox(v.report, widget.NewSeparator(), v.tools)
	body := container.NewVScroll(v.column)
	v.scroll = body
	f.SetContent(container.NewBorder(top, v.status, nil, nil, body))
	f.focusObj = v.input
	p := a.activePanel()
	items := p.selectedItems()
	t := p.tab()
	p.other().openDoc(f)
	f.focus()
	if len(items) == 1 && !items[0].Entry.IsDir && pics.IsPicture(items[0].Entry.Name) {
		v.openPhoto(t.fs, items[0].Path)
		return
	}
	if len(items) == 1 && items[0].Entry.Name != ".." {
		name := items[0].Entry.Name
		if !items[0].Entry.IsDir && (strings.HasSuffix(strings.ToLower(name), ".eml") || strings.HasPrefix(name, "osint-") && strings.HasSuffix(name, ".md")) {
			v.openEML(t.fs, items[0].Path) // a saved report too: openEML tells them apart
			return
		}
		if !items[0].Entry.IsDir && listFile(name) && items[0].Entry.Size <= maxList {
			v.openListOr(t.fs, items[0].Path)
		} else if !items[0].Entry.IsDir {
			v.openFile(t.fs, items[0].Path)
		}
		if k, _ := osint.Detect(name); (k == osint.KindDomain || k == osint.KindIP) && !fileExt(name) {
			v.input.SetText(name) // named after a host: offer it, do not send
		}
		if !items[0].Entry.IsDir {
			return
		}
	}
	if md := osint.WatchedMarkdown(v.watches().All()); md != "" {
		v.setReport(md) // each a link: a click looks it up and shows what changed
	}
	v.showTools()
}

// openFile hashes a file here (nothing is sent): the malware databases
// are searched by the hash, and ExifTool reads a document's metadata.
func (v *osintView) openFile(f vfs.FS, p string) {
	v.kind, v.target, v.fs, v.path, v.local, v.video = osint.KindFile, "", f, p, "", nil
	if lp, ok := f.(vfs.LocalPather); ok {
		v.local = lp.LocalPath(p)
	}
	local := v.local
	v.input.SetText("")
	v.setReport(fmt.Sprintf("# %s\n\n%s", vfs.Base(p), tr("Reading…")))
	v.log = osint.NewLog()
	noteLocalFile(v.log, f, p)
	ctx := v.ctx
	go func() {
		var r *osint.Report
		var sum string
		rc, err := f.Open(p)
		if err == nil {
			r, sum, err = osint.HashFile(vfs.Base(p), rc)
			rc.Close()
		}
		if err == nil && osint.IsRiskDoc(vfs.Base(p)) {
			if rc, err := f.Open(p); err == nil {
				data, rerr := io.ReadAll(io.LimitReader(rc, myDataMaxDoc))
				rc.Close()
				if rerr == nil {
					if osint.IsDocument(vfs.Base(p)) {
						r.Sections = append(r.Sections, osint.DocSection(vfs.Base(p), data))
					}
					r.Sections = append(r.Sections, osint.DocRiskSection(vfs.Base(p), data))
				}
			}
		}
		var video *osint.Video
		if err == nil && media.Kind(vfs.Base(p)) == "video" {
			switch {
			case local == "":
				r.Sections = append(r.Sections, osint.Section{Title: osint.VideoTitle, Err: "the video is not on this computer: copy it here to read its metadata"})
			case !osint.HaveFFmpeg():
				r.Sections = append(r.Sections, osint.Section{Title: osint.VideoTitle, Err: "FFmpeg is not installed: it reads a video's metadata and saves its key frames (Windows: winget install Gyan.FFmpeg; Linux: the ffmpeg package)"})
			default:
				vi, _ := osint.VideoInfo(ctx, local)
				r.Sections = append(r.Sections, vi.Section)
				if vi.Err == "" {
					video = &vi
				}
			}
		}
		uiDo(func() {
			if ctx.Err() != nil || v.path != p {
				return
			}
			if err != nil {
				v.setReport(fmt.Sprintf("# %s\n\n- %s", vfs.Base(p), err))
				return
			}
			v.target, v.video = sum, video
			v.setReport(r.Markdown())
			v.showTools()
		})
	}()
	v.showTools()
}

// local tells a target that is a file on this computer (a photo or
// another file): the tools get its path.
func (v *osintView) localFile() bool {
	return (v.kind == osint.KindPhoto || v.kind == osint.KindFile) && v.local != ""
}

// shown is the target as the user knows it: a file's name, not its hash.
func (v *osintView) shown() string {
	if v.kind == osint.KindPhoto || v.kind == osint.KindFile {
		return vfs.Base(v.path)
	}
	return v.target
}

// openPhoto reads a photo's EXIF here, names its place from the built-in
// list, and offers the photo tools.
func (v *osintView) openPhoto(f vfs.FS, p string) {
	v.kind, v.target, v.fs, v.path = osint.KindPhoto, vfs.Base(p), f, p
	if lp, ok := f.(vfs.LocalPather); ok {
		v.local = lp.LocalPath(p)
	}
	v.input.SetText("")
	v.log = osint.NewLog()
	noteLocalFile(v.log, f, p)
	md, e := photoReport(f, p)
	v.exif = e
	v.setReport(md)
	v.showTools()
}

// noPictures puts a report's pictures as their address in text: a report
// shows none, and one from a page or a record would be fetched from that
// site, telling it who is looking (the text is escaped against it too).
func noPictures(segs []widget.RichTextSegment) []widget.RichTextSegment {
	out := make([]widget.RichTextSegment, 0, len(segs))
	for _, s := range segs {
		switch t := s.(type) {
		case *widget.ImageSegment:
			src := ""
			if t.Source != nil {
				src = t.Source.String()
			}
			out = append(out, &widget.TextSegment{Text: "[picture: " + src + "]", Style: widget.RichTextStyleInline})
			continue
		case *widget.ParagraphSegment:
			t.Texts = noPictures(t.Texts)
		case *widget.ListSegment:
			for i, it := range t.Items {
				if p, ok := it.(*widget.ParagraphSegment); ok {
					p.Texts = noPictures(p.Texts)
				} else if l, ok := it.(*widget.ListSegment); ok {
					t.Items[i] = noPictures([]widget.RichTextSegment{l})[0]
				}
			}
		}
		out = append(out, s)
	}
	return out
}

func (v *osintView) setReport(md string) {
	md = osint.WithTimeline(md, time.Now()) // all its dates in one list, put again as sections come
	v.text = md
	if v.graph != nil && v.target != "" {
		v.graph.AddReport(md, v.kind, v.target)
	}
	// the findings can be clicked; the explanations of the fields are
	// not findings
	// parsed apart, not in the shown widget: a picture in it would be
	// fetched as soon as it is drawn
	segs := linkPivots(noPictures(widget.NewRichTextFromMarkdown(md).Segments), v.target, v.pivot)
	if g := glossaryMarkdown(md); g != "" {
		segs = append(segs, widget.NewRichTextFromMarkdown(g).Segments...)
	}
	v.report.Segments = segs
	v.report.Refresh()
	if v.column != nil {
		v.column.Refresh()
	}
	// a report of something else is read from its top: kept where a long
	// one was left, a short one shows as an empty panel
	if k := string(v.kind) + "\x00" + v.target + "\x00" + v.path; k != v.showing {
		v.showing = k
		if v.scroll != nil {
			v.scroll.ScrollToTop()
		}
	}
}

// pivot looks a finding of the report up, keeping the report for Back.
func (v *osintView) pivot(value string) {
	v.back = append(v.back, osintState{v.kind, v.target, v.text, v.input.Text, v.fs, v.path, v.local, v.exif, v.log, v.rows, v.video})
	if len(v.back) > maxBack {
		v.back = v.back[len(v.back)-maxBack:]
	}
	v.backBtn.Enable()
	v.input.SetText(value)
	v.lookup()
	v.frame.focus() // the input again, not the link: Escape, F10 and Alt+Left work
}

// goBack shows the report before the last finding clicked.
func (v *osintView) goBack() {
	if len(v.back) == 0 {
		return
	}
	s := v.back[len(v.back)-1]
	v.back = v.back[:len(v.back)-1]
	if len(v.back) == 0 {
		v.backBtn.Disable()
	}
	v.kind, v.target, v.fs, v.path, v.local, v.exif, v.log, v.rows, v.video = s.kind, s.target, s.fs, s.path, s.local, s.exif, s.log, s.rows, s.video
	v.input.SetText(s.input)
	v.status.SetText("")
	v.setReport(s.text)
	v.showTools()
}

// linkPivots makes the findings in a report's text links that look them
// up (see osint.Pivots); the target itself, headings, sources (in
// italics) and code are left as they are.
func linkPivots(segs []widget.RichTextSegment, self string, tap func(string)) []widget.RichTextSegment {
	var out []widget.RichTextSegment
	for _, s := range joinTexts(segs) {
		switch s := s.(type) {
		case *widget.TextSegment:
			out = append(out, splitPivots(s, self, tap)...)
			continue
		case *widget.ParagraphSegment:
			s.Texts = linkPivots(s.Texts, self, tap)
		case *widget.ListSegment:
			s.Items = linkPivots(s.Items, self, tap)
		case *widget.TableSegment:
			// a new segment: the rich text keeps a table's visual for the
			// same one, and a table's Update does nothing
			t := &widget.TableSegment{Headers: s.Headers, Alignments: s.Alignments}
			for _, row := range s.Rows {
				r := make([][]widget.RichTextSegment, len(row))
				for i := range row {
					r[i] = linkPivots(row[i], self, tap)
				}
				t.Rows = append(t.Rows, r)
			}
			out = append(out, t)
			continue
		}
		out = append(out, s)
	}
	return out
}

// joinTexts puts back together the pieces of text the Markdown reader
// cut at an "_" or a "*" that marks nothing: "abuse_team@example.com"
// comes as "abuse" and "_team@example.com", and only whole it is the
// address.
func joinTexts(segs []widget.RichTextSegment) []widget.RichTextSegment {
	var out []widget.RichTextSegment
	for _, s := range segs {
		if t, ok := s.(*widget.TextSegment); ok && len(out) > 0 {
			if prev, ok := out[len(out)-1].(*widget.TextSegment); ok && prev.Style == t.Style && t.Style.Inline {
				out[len(out)-1] = &widget.TextSegment{Style: prev.Style, Text: prev.Text + t.Text}
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

func splitPivots(t *widget.TextSegment, self string, tap func(string)) []widget.RichTextSegment {
	st := t.Style
	ps := osint.Pivots(t.Text, self)
	if !st.Inline || st.TextStyle.Italic || st.TextStyle.Monospace || len(ps) == 0 {
		return []widget.RichTextSegment{t}
	}
	var out []widget.RichTextSegment
	at := 0
	for _, p := range ps {
		if p.Start > at {
			out = append(out, &widget.TextSegment{Style: st, Text: t.Text[at:p.Start]})
		}
		value := p.Value
		out = append(out, &widget.HyperlinkSegment{Text: t.Text[p.Start:p.End], TextStyle: st.TextStyle, OnTapped: func() { tap(value) }})
		at = p.End
	}
	if at < len(t.Text) {
		out = append(out, &widget.TextSegment{Style: st, Text: t.Text[at:]})
	}
	return out
}

// lookup runs the built-in lookups for the typed target.
func (v *osintView) lookup() {
	k, t := osint.Detect(v.input.Text)
	switch k {
	case osint.KindUnknown:
		v.status.SetText(tr("Type a domain (example.com), an IP address, an e-mail address, a phone number (+7 916 123-45-67), a user name (@name), a file hash, a Bitcoin or Ethereum address, a MAC address, or a place and a time for the sun and the sky (43.5855, 39.7231 2025-07-14 18:05, or Sochi 2025-07-14 18:05); for a file, open the panel with the cursor on it."))
		return
	}
	v.kind, v.target, v.exif, v.path, v.log = k, t, nil, "", osint.NewLog()
	v.status.SetText(tr("Looking up…"))
	v.setReport(fmt.Sprintf("# %s\n\n…", t))
	v.showTools() // the target's tools at once, not the last one's
	ctx := v.logCtx()
	ws := v.watches()
	go func() {
		r := osint.LookupEach(ctx, k, t, func(part *osint.Report) {
			md := part.Markdown()
			uiDo(func() {
				if ctx.Err() == nil && v.target == t && v.status.Text != "" {
					v.setReport(md + "\n…")
				}
			})
		})
		md := r.Markdown()
		if ctx.Err() == nil {
			if prev, cs, ok, _ := ws.Update(r, time.Now()); ok {
				md += osint.ChangesMarkdown(prev, cs)
			}
		}
		uiDo(func() {
			if ctx.Err() != nil || v.target != t {
				return
			}
			v.found = r
			v.setReport(md)
			v.status.SetText("")
			v.showTools()
		})
	}()
}

// showTools lists the tools for the target: run, open, or how to install.
func (v *osintView) showTools() {
	v.tools.RemoveAll()
	kinds := []osint.Kind{v.kind}
	if v.kind == osint.KindUnknown {
		kinds = []osint.Kind{osint.KindPhoto, osint.KindDomain, osint.KindIP, osint.KindEmail, osint.KindUsername, osint.KindPhone, osint.KindFile, osint.KindHash, osint.KindCrypto, osint.KindMAC}
	}
	title := widget.NewLabel(tr("Tools"))
	title.TextStyle.Bold = true
	refresh := widget.NewButtonWithIcon("", theme.ViewRefreshIcon(), func() { osint.ForgetBox(); v.showTools() })
	refresh.Importance = widget.LowImportance
	v.tools.Add(container.NewBorder(nil, nil, nil, refresh, title))
	if osint.HaveEngine() && !osint.BoxReady() {
		what := widget.NewLabel(tr("The OSINT toolbox: ExifTool, theHarvester, SpiderFoot, Recon-ng, Sherlock, Maigret, holehe, PhoneInfoga, subfinder, gau and httpx in one container image (Docker or Podman), nothing else to install. The build takes a few minutes, in the terminal; then press ⟳."))
		what.Wrapping = fyne.TextWrapWord
		build := widget.NewButtonWithIcon(tr("Build the toolbox"), theme.DownloadIcon(), func() {
			dir, err := os.UserCacheDir()
			if err == nil {
				var c string
				c, err = osint.BuildCommand(filepath.Join(dir, "twinfm", "osint-toolbox"))
				if err == nil {
					home, _ := os.UserHomeDir()
					v.a.runInTerminal(home, c)
				}
			}
			if err != nil {
				v.a.showError(err)
			}
		})
		v.tools.Add(container.NewBorder(nil, nil, nil, build, what))
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		for _, t := range osint.For(k) {
			if seen[t.ID] || !t.Covers(v.kind, v.target) {
				continue
			}
			seen[t.ID] = true
			v.tools.Add(v.toolRow(t))
		}
	}
	v.addDorks()
	if v.kind == osint.KindDomain && v.target != "" {
		what := widget.NewLabel(tr("Visit the site, as a browser would: redirects, title, software, protective headers, certificate, robots.txt, security.txt. The site sees this computer's address; the other lookups do not touch it."))
		what.Wrapping = fyne.TextWrapWord
		visit := widget.NewButtonWithIcon(tr("Visit the site"), theme.SearchIcon(), v.visitSite)
		alike := widget.NewLabel(tr("Look-alike domains: names made from this one as squatters and phishers do (typos, swapped and look-alike letters, other endings), which of them exist and since when. For your own domain or brand; each name is asked of your DNS resolver, the ones that exist of rdap.org."))
		alike.Wrapping = fyne.TextWrapWord
		check := widget.NewButtonWithIcon(tr("Look-alike domains"), theme.ContentCopyIcon(), v.lookAlikes)
		v.tools.Objects = append([]fyne.CanvasObject{container.NewBorder(nil, nil, nil, visit, what), container.NewBorder(nil, nil, nil, check, alike)}, v.tools.Objects...)
	}
	if osint.Watchable(v.kind) && v.found != nil && v.found.Target == v.target {
		v.tools.Objects = append([]fyne.CanvasObject{v.watchRow()}, v.tools.Objects...)
	}
	if v.kind == osint.KindList && len(v.rows) > 0 {
		what := widget.NewLabel(tr("The table as CSV, for a spreadsheet: one line per target, beside."))
		what.Wrapping = fyne.TextWrapWord
		save := widget.NewButtonWithIcon(tr("Save as CSV"), theme.DocumentSaveIcon(), v.saveCSV)
		v.tools.Objects = append([]fyne.CanvasObject{container.NewBorder(nil, nil, nil, save, what)}, v.tools.Objects...)
	}
	if v.kind == osint.KindURL && v.target != "" {
		what := widget.NewLabel(tr("Follow the link: each redirect, one by one, to the page it ends on and that page's title. The sites see this computer's address; nothing on the pages is run."))
		what.Wrapping = fyne.TextWrapWord
		follow := widget.NewButtonWithIcon(tr("Follow the link"), theme.NavigateNextIcon(), v.followLink)
		v.tools.Objects = append([]fyne.CanvasObject{container.NewBorder(nil, nil, nil, follow, what)}, v.tools.Objects...)
	}
	if v.kind == osint.KindFile && v.video != nil {
		what := widget.NewLabel(tr("Key frames: six pictures spread over the video, saved beside as JPEG. Search engines do not take videos: open a frame in the OSINT panel and search for it by image (Google Lens, Yandex, Bing, TinEye)."))
		what.Wrapping = fyne.TextWrapWord
		save := widget.NewButtonWithIcon(tr("Save key frames"), theme.MediaPhotoIcon(), v.keyFrames)
		v.tools.Objects = append([]fyne.CanvasObject{container.NewBorder(nil, nil, nil, save, what)}, v.tools.Objects...)
		if v.video.HasGPS {
			row := container.NewHBox(widget.NewLabel(tr("The position:")), v.linkButton(tr("Map"), osint.MapURL(v.video.Lat, v.video.Lon)))
			v.tools.Objects = append([]fyne.CanvasObject{row}, v.tools.Objects...)
		}
	}
	if v.kind == osint.KindPhoto && v.exif != nil && v.exif.HasGPS {
		lat, lon := v.exif.Lat, v.exif.Lon
		row := container.NewHBox(widget.NewLabel(tr("The position:")),
			v.linkButton(tr("Map"), osint.MapURL(lat, lon)),
			v.linkButton(tr("What is here"), osint.AddressURL(lat, lon)),
			v.linkButton("SunCalc", osint.SunCalcURL(lat, lon, v.exif.Taken)),
			v.linkButton("PeakVisor", osint.PeakVisorURL(lat, lon)),
			v.linkButton("Mapillary", osint.MapillaryURL(lat, lon)),
			v.linkButton("KartaView", osint.KartaViewURL(lat, lon)),
			v.linkButton("Copernicus", osint.CopernicusURL(lat, lon)))
		var facing *float64
		if v.exif.HasFacing {
			f := v.exif.Facing
			facing = &f
		}
		v.tools.Objects = append([]fyne.CanvasObject{row, v.sunRow(lat, lon, v.exif.Taken, v.exif.Zone(), facing)}, v.tools.Objects...)
	}
	if sp, ok := osint.ParsePlace(v.target); ok && v.kind == osint.KindPlace {
		at := time.Time{}
		if sp.Timed {
			at = sp.At
		}
		row := container.NewHBox(widget.NewLabel(tr("The position:")),
			v.linkButton(tr("Map"), osint.MapURL(sp.Lat, sp.Lon)),
			v.linkButton(tr("What is here"), osint.AddressURL(sp.Lat, sp.Lon)),
			v.linkButton("SunCalc", osint.SunCalcURL(sp.Lat, sp.Lon, at)),
			v.linkButton("PeakVisor", osint.PeakVisorURL(sp.Lat, sp.Lon)),
			v.linkButton("Mapillary", osint.MapillaryURL(sp.Lat, sp.Lon)))
		v.tools.Objects = append([]fyne.CanvasObject{row, v.sunRow(sp.Lat, sp.Lon, at, sp.Zone, nil), v.moonRow(&sp)}, v.tools.Objects...)
	} else if v.kind == osint.KindPhoto {
		v.tools.Objects = append([]fyne.CanvasObject{v.moonRow(nil)}, v.tools.Objects...)
	}
	v.tools.Refresh()
}

func (v *osintView) linkButton(label, url string) *widget.Button {
	b := widget.NewButtonWithIcon(label, theme.ComputerIcon(), func() {
		if err := platform.OpenDefault(url); err != nil {
			v.a.showError(err)
		}
	})
	b.Importance = widget.LowImportance
	return b
}

// toolRow is one tool: what it does and what can be done with it here.
func (v *osintView) toolRow(t osint.Tool) fyne.CanvasObject {
	name := widget.NewLabel(tr(t.Name))
	name.TextStyle.Bold = true
	what := widget.NewLabel(tr(t.What))
	what.Wrapping = fyne.TextWrapWord
	var acts []fyne.CanvasObject
	target := v.target
	if v.localFile() {
		target = v.local
	}
	switch {
	case t.Runnable():
		if t.Bin() == "" {
			what.SetText(tr(t.What) + "\n" + tr("From the OSINT toolbox."))
		}
		if !t.Console() && target != "" && v.kindFits(t) {
			b := widget.NewButtonWithIcon(tr("Run"), theme.MediaPlayIcon(), func() { v.runTool(t, target) })
			b.Importance = widget.HighImportance
			acts = append(acts, b)
		}
		if t.Console() || target != "" && v.kindFits(t) {
			cmd := t.CommandIn(target, v.dir())
			if t.Console() {
				cmd = t.Command("")
			}
			acts = append(acts, widget.NewButtonWithIcon(tr("In the terminal"), theme.ComputerIcon(), func() {
				dir := v.dir()
				if dir == "" {
					dir, _ = os.UserHomeDir()
				}
				v.a.runInTerminal(dir, cmd)
			}))
		}
	case len(t.Bins) > 0 && t.InstallHint() == "":
		what.SetText(tr(t.What) + "\n" + tr("Not installed on this system."))
	case len(t.Bins) > 0:
		hint := t.InstallHint()
		b := widget.NewButtonWithIcon(tr("Copy the install command"), theme.ContentCopyIcon(), func() {
			v.a.win.Clipboard().SetContent(strings.SplitN(hint, "   (", 2)[0])
			v.status.SetText(tr("Copied: ") + hint)
		})
		b.Importance = widget.LowImportance
		what.SetText(tr(t.What) + "\n" + tr("Not installed: ") + hint)
		acts = append(acts, b)
	}
	if t.URL != "" {
		u := t.LinkFor(v.kind, v.target)
		label := tr("Open")
		if v.kind == osint.KindPhoto && v.local != "" && (t.ID == "lens" || t.ID == "yandex" || t.ID == "bing" || t.ID == "tineye") {
			label = tr("Open; drop the photo there")
		}
		acts = append(acts, v.linkButton(label, u))
	}
	return container.NewBorder(nil, nil, nil, container.NewHBox(acts...), container.NewVBox(name, what))
}

// askAI opens a conversation about what was found, with the OSINT
// instruction and the tools; a photo goes along as a picture.
func (v *osintView) askAI() {
	if v.text == "" {
		v.status.SetText(tr("Look something up first, or open the panel on a photo."))
		return
	}
	if t, ok := v.searchFirst(); ok {
		v.pending = confirm(v.a.win, tr("Search first?"),
			fmt.Sprintf(tr("Nothing has been searched for %s yet, so the AI has no results to read. Run %s first? Its output goes into the report, and then the AI reads it.\n\n%s"), v.target, t.Name, t.Command(v.toolTarget())),
			tr("Search"), func(yes bool) {
				v.pending = nil
				if yes {
					v.runToolThen(t, v.toolTarget(), v.askAINow)
				} else {
					v.askAINow()
				}
			})
		return
	}
	v.askAINow()
}

// searchFirst is the tool to run before asking about a user name nothing
// has been searched for: without results the model has nothing true to say.
func (v *osintView) searchFirst() (osint.Tool, bool) {
	if v.kind != osint.KindUsername || strings.Contains(v.text, "\n## Output: ") {
		return osint.Tool{}, false
	}
	for _, id := range []string{"sherlock", "maigret"} {
		if t, ok := osint.ByID(id); ok && t.Runnable() {
			return t, true
		}
	}
	return osint.Tool{}, false
}

func (v *osintView) askAINow() {
	material := osintMaterialFor(v.text, v.kind, v.toolTarget(), v.exif != nil && !v.exif.Taken.IsZero())
	what := tr("what was found about ") + v.shown()
	var images [][]byte
	if v.kind == osint.KindPhoto && v.path != "" {
		if img, err := askPicture(v.fs, v.path); err == nil {
			images = append(images, img)
			material = "(the photo is attached)\n" + material
			if v.exif != nil && v.exif.HasGPS {
				what += tr(", with the place where the photo was taken")
			}
		}
	}
	ask := v.a.showAsk("OSINT — "+v.target, material, what)
	ask.system = osintPromptFor(v.kind)
	ask.kind = "osint" // the best model for OSINT, see bestOSINT
	ask.topics = []string{"osint", string(v.kind)}
	ask.onAnswer = func(reply string) {
		// what the user's own notes say is not flagged: the answer names them as knowledge
		if missing := notInMaterial(reply, material+"\n"+ask.knowledge.Text(), v.target); len(missing) > 0 {
			l := widget.NewLabel(tr("Not in the data found, check it before trusting it: ") + strings.Join(missing, ", "))
			l.Wrapping = fyne.TextWrapWord
			l.Importance = widget.DangerImportance
			ask.log.Add(l)
		}
		for _, l := range osint.ApartSentences(reply, material+"\n"+ask.knowledge.Text(), v.target) {
			w := widget.NewLabel(fmt.Sprintf(tr("In the data %s belongs to something else: %s"), strings.Join(l.Apart, ", "), l.Text))
			w.Wrapping = fyne.TextWrapWord
			w.Importance = widget.DangerImportance
			ask.log.Add(w)
		}
		ask.log.Add(ask.claimsButton(reply, material, ask.knowledge.Text(), v.target))
		if q := overpassQuery(reply); q != "" {
			b := widget.NewButtonWithIcon(tr("Open the query in Overpass Turbo"), theme.ComputerIcon(), func() {
				if err := platform.OpenDefault(osint.OverpassTurboURL(q)); err != nil {
					v.a.showError(err)
				}
			})
			b.Importance = widget.HighImportance
			ask.log.Add(b)
		}
	}
	switch v.kind {
	case osint.KindPhoto:
		ask.images, ask.kind = images, "osint-vision"
		for _, im := range images {
			ask.size += len(im)
		}
		ask.setQuick(tr("Where and when was it taken? Check it against the picture"), tr("Write an Overpass query for what the photo shows"), tr("What to check next?"))
	case osint.KindPhone:
		ask.setQuick(tr("What does the number itself say?"), tr("Which sites to open to check it for spam?"), tr("What to check next?"))
	case osint.KindUsername:
		ask.setQuick(tr("What stands out?"), tr("What to check next?"), tr("Which of the found accounts to check first?"))
	default:
		ask.setQuick(tr("What stands out?"), tr("What to check next?"), tr("Is anything exposed or misconfigured?"))
	}
	ask.setStatus("")
}

func todayISO() string { return time.Now().Format("2006-01-02") }

// photoReport is what TwinFM itself knows about a photo, in Markdown: its
// EXIF lines and the place named from the built-in list.
func photoReport(f vfs.FS, p string) (string, *pics.Exif) {
	var data []byte
	if r, err := f.Open(p); err == nil {
		data, _ = io.ReadAll(io.LimitReader(r, 64<<20)) // a HEIC may keep its EXIF at its end
		r.Close()
	}
	md, e := photoExifReport(data, vfs.Base(p))
	return md + editSignsMarkdown(data), e
}

// photoExifReport is the photo report's EXIF part.
func photoExifReport(data []byte, name string) (string, *pics.Exif) {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (photo)\n\n", name)
	var exif *pics.Exif
	if e, err := pics.ReadExif(bytes.NewReader(data)); err == nil {
		exif = e
	}
	if exif == nil {
		b.WriteString("- " + tr("No EXIF data: no date, camera or position in the file (often removed by messengers and social networks). The place can only be guessed from the picture: ask the AI, or search for the picture by image.") + "\n")
		if l := nameTimeLine(name, nil, false); l != "" {
			b.WriteString("- " + l + "\n")
		}
		return b.String(), nil
	}
	for _, l := range exif.Lines() {
		b.WriteString("- " + l + "\n")
	}
	if c := exif.ClockCheck(); c != "" {
		b.WriteString("- Clock: " + c + "\n")
	}
	if exif.HasGPS && !exif.Place.Empty() {
		if f, args := geo.CheckWritten(exif.Lat, exif.Lon, exif.Place.City, exif.Place.Country, exif.Place.CountryCode); f != "" {
			b.WriteString("- Written and GPS: " + fmt.Sprintf(f, args...) + "\n")
		}
	}
	if exif.HasGPS {
		if n, ok := geo.Nearest(exif.Lat, exif.Lon); ok {
			b.WriteString("- Place (nearest town, from the list built into TwinFM): " + n.String() + "\n")
		}
	} else {
		b.WriteString("- " + tr("No GPS position in the file.") + "\n")
	}
	if l := nameTimeLine(name, exif, false); l != "" {
		b.WriteString("- " + l + "\n")
	}
	return b.String(), exif
}

// editSignsMarkdown is the photo report's part on signs of editing.
func editSignsMarkdown(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Signs of editing (the file's own data)\n\n")
	signs := pics.EditSigns(data)
	for _, s := range signs {
		b.WriteString("- " + osint.EscapeMarkdown(s) + "\n")
	}
	if len(signs) == 0 {
		b.WriteString("- None found: no editor's name, no editing history, no Content Credentials, and no thumbnail that differs from the picture.\n")
	}
	b.WriteString("- TwinFM: these are signs, not proof: an editor may have changed only the size or the colours, and a careful forger, or a messenger that strips the data, leaves none.\n")
	return b.String()
}

// nameTimeLine is the date and time in a picture's file name, when its
// EXIF has none or another (pics.TimeInName says what such names mean):
// "Time in the file's name: 2025-12-02 06:50:23 (local time, as phone
// cameras name photos; …)"; "" when there is none worth saying. ui
// translates it for the user; the model gets it in English.
func nameTimeLine(name string, e *pics.Exif, ui bool) string {
	n, ok := pics.TimeInName(name)
	if !ok || !n.Differs(e) {
		return ""
	}
	label, note := "Time in the file's name", n.Note
	if ui {
		label, note = tr(label), tr(note)
	}
	return label + ": " + n.String() + " (" + note + ")"
}

// osintMaterial is what the model gets: the report, the tools, and
// today's date when a photo has one (a model's "now" is its training).
func osintMaterial(report string, k osint.Kind, dated bool) string {
	return osintMaterialFor(report, k, "", dated)
}

// osintMaterialFor names the target in the tools' commands (the user name
// without "@", the photo's path), so that the model copies them right.
func osintMaterialFor(report string, k osint.Kind, target string, dated bool) string {
	run, rest := osintToolsParts(k, target)
	m := run + report + "\n" + rest + osintDorksText(k, target) + osintNote(report, k)
	if dated {
		m += "\nToday's date: " + todayISO() + "\n"
	}
	return m
}

// osintStepMaterial is the material for choosing the next tool: the
// programs that can be run and the report, without the sites and the
// search queries, which the choice does not use and a small context
// cannot hold.
func osintStepMaterial(report string, k osint.Kind, target string) string {
	run, _ := osintToolsParts(k, target)
	return run + report + "\n" + osintNote(report, k)
}

// osintNote says what has not been looked at yet.
func osintNote(report string, k osint.Kind) string {
	m := ""
	switch {
	case k == osint.KindFile || k == osint.KindHash || k == osint.KindCrypto || k == osint.KindMAC:
		m += "\nOnly what can be read offline is above; none of the web sites has been opened: there are no antivirus verdicts, sandbox reports, balances, transactions or makers in the material. Say which sites to open (and for a file which program to run).\n"
	case k == osint.KindPlace:
		m += "\nOnly what was worked out here from the typed place and time is above (the sun, the sky, the moon if asked); no photo has been looked at and no site opened.\n"
	case k == osint.KindPhone:
		m += "\nOnly the number itself has been read (offline); none of the sites above has been opened: there are no reviews, spam reports, names or owners in the material. Say which sites to open.\n"
	case !strings.Contains(report, "\n## Output: ") && k != osint.KindPhoto:
		m += "\nNo tool has been run on this target yet: there are no search results, so there are no accounts, profiles or people to report. Say which tool to run.\n"
	}
	return m
}

// dir is the folder of the photo, mounted in the toolbox; "" otherwise.
func (v *osintView) dir() string {
	if v.localFile() {
		return filepath.Dir(v.local)
	}
	return ""
}

// kindFits tells whether t takes the current target.
func (v *osintView) kindFits(t osint.Tool) bool { return toolTakes(t, v.kind) }

func toolTakes(t osint.Tool, k osint.Kind) bool {
	for _, tk := range t.Kinds {
		if tk == k {
			return true
		}
	}
	return false
}

// runTool runs t and adds what it printed to the report, where the AI
// reads it too.
func (v *osintView) runTool(t osint.Tool, target string) { v.runToolThen(t, target, nil) }

// runToolThen runs a tool and, when it is done, then.
func (v *osintView) runToolThen(t osint.Tool, target string, then func()) {
	v.status.SetText(fmt.Sprintf(tr("%s is running… (closing the panel stops it)"), t.Name))
	ctx, dir, shown := v.logCtx(), v.dir(), target
	if v.localFile() {
		shown = v.shown()
	}
	go func() {
		at := time.Now()
		out, err := osint.Run(ctx, t, target, dir)
		osint.Note(ctx, "program "+t.ID+" "+target, at, []byte(out), err)
		var compared string
		if (t.ID == "sherlock" || t.ID == "maigret") && out != "" && ctx.Err() == nil {
			compared = osint.CompareFound(out, osint.CheckAccounts(ctx, target))
		}
		uiDo(func() {
			if ctx.Err() != nil {
				return
			}
			var b strings.Builder
			fmt.Fprintf(&b, "\n## Output: %s (%s)\n", t.Name, shown)
			if err != nil {
				fmt.Fprintf(&b, "- (%s)\n", err)
			}
			if out != "" {
				b.WriteString("\n```\n" + strings.ReplaceAll(out, "```", "` ` `") + "\n```\n")
				if t.ID == "sherlock" || t.ID == "maigret" {
					b.WriteString("\n- TwinFM: this list is not checked. These programs only see that a site answers for the name, and many sites answer for any name: open a link to see whether the profile is real.\n")
					if compared != "" {
						fmt.Fprintf(&b, "\n## %s's list against the sites' own answers\n_%s_\n\n%s", t.Name, "each site's API, asked by TwinFM: where they disagree, the site is right", compared)
					}
				}
				if t.ID == "phoneinfoga" {
					b.WriteString("\n- TwinFM: the links above are search queries PhoneInfoga prepared, not pages where the number was found: nothing has been searched until they are opened.\n")
				}
				if t.ID == "holehe" {
					b.WriteString("\n- TwinFM: holehe asks each site's sign-up or recovery form whether the address is taken; a site may answer wrongly or limit it, so a [+] is likely, not certain. The Twitter, Github and \"For BTC Donations\" lines at the end are holehe's own credits, not findings.\n")
				}
			}
			v.setReport(v.text + b.String())
			v.status.SetText(fmt.Sprintf(tr("%s is done: its output is in the report."), t.Name))
			if then != nil {
				then()
			}
		})
	}()
}

// osintStep is the model's choice of the next tool.
type osintStep struct {
	Tool   string `json:"tool"`
	Target string `json:"target"`
	Why    string `json:"why"`
}

const osintStepPrompt = `Choose the one next step: which of the runnable tools (by its id) to run on which target, to learn the most from what is still unknown. Do not choose a tool whose output is already in the material for the same target. The target must be the investigated one or one found in the material (a subdomain, an address, a user name); never a private person's details. Answer "none" as the tool when no runnable tool would add anything, and say in why what to do instead. Write why in %s.`

// osintStepSchema allows only the tools that can run now, or "none".
func osintStepSchema(k osint.Kind) map[string]any {
	ids := []string{"none"}
	for _, t := range osint.For(k) {
		if t.Runnable() && !t.Console() {
			ids = append(ids, t.ID)
		}
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"tool":   map[string]any{"type": "string", "enum": ids},
			"target": map[string]any{"type": "string"},
			"why":    map[string]any{"type": "string"},
		},
		"required":             []string{"tool", "target", "why"},
		"additionalProperties": false,
	}
}

// nextStep lets the model choose a tool; TwinFM runs it only when the user
// agrees.
func (v *osintView) nextStep() {
	if v.text == "" {
		v.status.SetText(tr("Look something up first, or open the panel on a photo."))
		return
	}
	material := osintStepMaterial(v.text, v.kind, v.toolTarget())
	v.a.withAIFor("osint", tr("what was found about ")+v.target, len(material), func(c *ai.Client) {
		v.status.SetText(fmt.Sprintf(tr("%s is choosing the next step…"), c.Name()))
		ctx := v.ctx
		go func() {
			var st osintStep
			kn := v.a.pickKnowledge(ctx, []string{"osint", string(v.kind)}, "What to run next? "+v.target+"\n"+headRunes(material, 2000))
			err := c.AskJSON(ctx, withKnowledge(osintPromptFor(v.kind), kn)+"\n\n"+fmt.Sprintf(osintStepPrompt, langName()),
				[]ai.Turn{{User: true, Text: "<material>\n" + material + "</material>\n\nWhat to run next?"}}, "medium", osintStepSchema(v.kind), &st)
			uiDo(func() {
				if ctx.Err() != nil {
					return
				}
				v.status.SetText("")
				if err != nil {
					v.a.aiError(err)
					return
				}
				v.offerStep(st)
			})
		}()
	}, nil)
}

// stepTarget is what a chosen tool gets: the photo itself, whatever the
// model wrote; or the model's target when the tool takes that kind of
// target, else the investigated one. ok is false when the tool cannot run.
func stepTarget(t osint.Tool, k osint.Kind, investigated, photo, model string) (string, bool) {
	if !toolTakes(t, k) {
		return "", false
	}
	if k == osint.KindPhoto || k == osint.KindFile {
		return photo, photo != ""
	}
	if mk, tg := osint.Detect(model); mk != osint.KindUnknown && toolTakes(t, mk) {
		return tg, true
	}
	return investigated, investigated != ""
}

// offerStep asks before running what the model chose.
func (v *osintView) offerStep(st osintStep) {
	t, ok := osint.ByID(st.Tool)
	target := ""
	if ok && t.Runnable() && !t.Console() {
		target, ok = stepTarget(t, v.kind, v.target, v.local, st.Target)
	} else {
		ok = false
	}
	if !ok {
		v.a.info(tr("AI: next step"), strings.TrimSpace(tr("The model has no tool to run now.")+"\n\n"+st.Why))
		return
	}
	shown := target
	if v.localFile() {
		shown = v.shown()
	}
	v.pending = confirm(v.a.win, tr("AI: next step"), fmt.Sprintf(tr("Run %s on %s?"), t.Name, shown)+"\n\n"+st.Why+"\n\n"+t.CommandIn(target, v.dir()),
		tr("Run"), func(yes bool) {
			if yes {
				v.runTool(t, target)
			}
		})
}

// toolTarget is the target as the tools get it.
func (v *osintView) toolTarget() string {
	if v.kind == osint.KindPhoto || v.kind == osint.KindFile {
		return v.local
	}
	return v.target
}

var (
	codeBlockRe = regexp.MustCompile("(?s)```([a-zA-Z]*)[ \t]*\n(.*?)```")
	overpassRe  = regexp.MustCompile(`\b(node|way|relation|nwr|area)\b.*[(\[]`)
)

// overpassQuery is the first Overpass QL query in a model's answer: a code
// block marked overpass, or one that reads like a query.
func overpassQuery(answer string) string {
	for _, m := range codeBlockRe.FindAllStringSubmatch(answer, -1) {
		q := strings.TrimSpace(m[2])
		lang := strings.ToLower(m[1])
		if lang == "overpass" || lang == "overpassql" || (lang == "" || lang == "sql" || lang == "text") && overpassRe.MatchString(q) && strings.Contains(q, "out") {
			return fixAround(q)
		}
	}
	return ""
}

// aroundRe is an around filter with the point first and the radius last.
var aroundRe = regexp.MustCompile(`around:\s*(-?\d{1,3}\.\d+)\s*,\s*(-?\d{1,3}\.\d+)\s*,\s*(\d+)\s*\)`)

// fixAround puts the radius of an around filter first, where Overpass
// wants it (around:500,43.58,39.72): models often write it last, and the
// server then refuses the whole query. Coordinates have decimals, a
// radius in metres does not, so the order is plain.
func fixAround(q string) string {
	return aroundRe.ReplaceAllString(q, "around:$3,$1,$2)")
}

var (
	factURLRe     = regexp.MustCompile(`https?://[^\s)\]>"'` + "`" + `]+`)
	factEmailRe   = regexp.MustCompile(`[\w.+-]+@[\w-]+(?:\.[\w-]+)+`)
	factIPRe      = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	profilePathRe = regexp.MustCompile(`^/(@|u/|user/|users/|profile|people/|id\d)`)
	factHandle    = regexp.MustCompile(`(?:^|[\s(])@([A-Za-z0-9_.]{3,})`)
)

// notInMaterial lists the profile links, e-mail addresses, IP addresses
// and @user names of an answer that are nowhere in the material: what the
// model may have made up. A link counts when it reads like a profile (the
// target's name or a part of it in its path, /user/, /@…); a link to a
// site as advice does not.
func notInMaterial(answer, material, target string) []string {
	var parts []string
	for _, p := range regexp.MustCompile(`[^a-z0-9]+`).Split(strings.ToLower(strings.TrimPrefix(target, "@")), -1) {
		if len(p) >= 4 {
			parts = append(parts, p)
		}
	}
	profile := func(u string) bool {
		i := strings.Index(u, "://")
		path := ""
		if j := strings.Index(u[i+3:], "/"); j >= 0 {
			path = strings.ToLower(u[i+3+j:])
		}
		if profilePathRe.MatchString(path) {
			return true
		}
		for _, p := range parts {
			if strings.Contains(path, p) {
				return true
			}
		}
		return false
	}
	low := strings.ToLower(material)
	seen := map[string]bool{}
	var out []string
	add := func(s, key string) {
		key = strings.ToLower(strings.TrimRight(key, ".,;:!?"))
		if key == "" || seen[key] || strings.Contains(low, key) {
			return
		}
		seen[key] = true
		out = append(out, strings.TrimRight(s, ".,;:!?"))
	}
	for _, u := range factURLRe.FindAllString(answer, -1) {
		host := u
		if i := strings.Index(host, "://"); i >= 0 {
			host = host[i+3:]
		}
		host = strings.TrimPrefix(strings.SplitN(host, "/", 2)[0], "www.")
		if !profile(u) || strings.Contains(low, strings.ToLower(host)) && osintToolSite(host) {
			continue // advice: a site to look at, or a tool's own site
		}
		add(u, strings.TrimSuffix(u, "/"))
	}
	answerNoURL := factURLRe.ReplaceAllString(answer, " ")
	for _, e := range factEmailRe.FindAllString(answerNoURL, -1) {
		add(e, e)
	}
	for _, ip := range factIPRe.FindAllString(answerNoURL, -1) {
		add(ip, ip)
	}
	for _, d := range osint.DatesNotIn(answerNoURL, material) {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	for _, m := range factHandle.FindAllStringSubmatch(factEmailRe.ReplaceAllString(answerNoURL, " "), -1) {
		add("@"+m[1], m[1])
	}
	// a program run from the toolbox that the toolbox does not have
	for _, m := range boxProgRe.FindAllStringSubmatch(answer, -1) {
		if !boxProgram(m[1]) && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, fmt.Sprintf(tr("%s (no such program in the toolbox)"), osint.BoxImage+" "+m[1]))
		}
	}
	return out
}

var boxProgRe = regexp.MustCompile(regexp.QuoteMeta(osint.BoxImage) + `\s+([A-Za-z][\w.-]*)`)

// boxProgram tells a program of the OSINT toolbox.
func boxProgram(name string) bool {
	for _, t := range osint.Tools {
		for _, b := range t.Bins {
			if strings.EqualFold(b, name) {
				return true
			}
		}
	}
	return false
}

// osintToolSite tells a tool's web site (a link to it is advice, not a
// finding).
func osintToolSite(host string) bool {
	host = strings.ToLower(host)
	for _, t := range osint.Tools {
		if t.URL != "" && strings.Contains(strings.ToLower(t.URL), host) {
			return true
		}
	}
	return false
}

// fileExt tells a name that ends like a file ("readme.txt"), not like a
// host ("example.com").
func fileExt(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case "", ".com", ".net", ".org", ".ru", ".io", ".de", ".uk", ".info", ".app", ".dev", ".me":
		return false
	}
	return mime.TypeByExtension(ext) != "" || len(ext) <= 4
}

// addDorks lists the search-engine queries for the target: Google takes
// every operator, the other engines get the plain ones.
func (v *osintView) addDorks() {
	ds := osint.Dorks(v.kind, v.target)
	if len(ds) == 0 {
		return
	}
	title := widget.NewLabel(tr("Search engine queries (dorks)"))
	title.TextStyle.Bold = true
	v.tools.Add(widget.NewSeparator())
	v.tools.Add(title)
	for _, d := range ds {
		name := widget.NewLabel(tr(d.Label))
		name.TextStyle.Bold = true
		query := widget.NewLabel(d.Query)
		query.Wrapping = fyne.TextWrapBreak
		query.Importance = widget.LowImportance
		var acts []fyne.CanvasObject
		for i, e := range osint.Engines {
			if i > 0 && !d.Simple {
				break
			}
			acts = append(acts, v.linkButton(e.Name, osint.SearchURL(e.Base, d.Query)))
		}
		q := d.Query
		cp := widget.NewButtonWithIcon("", theme.ContentCopyIcon(), func() {
			v.a.win.Clipboard().SetContent(q)
			v.status.SetText(tr("Copied: ") + q)
		})
		cp.Importance = widget.LowImportance
		acts = append(acts, cp)
		v.tools.Add(container.NewBorder(nil, nil, nil, container.NewHBox(acts...), container.NewVBox(name, query)))
	}
}

// osintDorksText lists the queries for the model.
func osintDorksText(k osint.Kind, target string) string {
	ds := osint.Dorks(k, target)
	if len(ds) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Search engine queries TwinFM offers (not run; Google reads all operators):\n")
	for _, d := range ds {
		fmt.Fprintf(&b, "- %s: %s\n", d.Label, d.Query)
	}
	return b.String()
}

// visitSite adds what the domain's site itself shows to the report.
func (v *osintView) visitSite() {
	d, ctx := v.target, v.logCtx()
	if d == "" || strings.Contains(v.text, "\n## Website\n") {
		return
	}
	v.status.SetText(tr("Visiting the site…"))
	go func() {
		r := &osint.Report{Kind: osint.KindDomain, Target: d, Sections: []osint.Section{osint.Website(ctx, d)}}
		md := r.Markdown()
		if i := strings.Index(md, "\n## "); i >= 0 {
			md = md[i:]
		}
		uiDo(func() {
			if ctx.Err() != nil || v.target != d {
				return
			}
			v.setReport(v.text + md)
			v.status.SetText("")
		})
	}()
}

// lookAlikes adds which look-alikes of the domain exist to the report.
func (v *osintView) lookAlikes() {
	d, ctx := v.target, v.logCtx()
	if d == "" || strings.Contains(v.text, "\n## Look-alike domains\n") {
		return
	}
	v.status.SetText(fmt.Sprintf(tr("Checking %d look-alike names…"), len(osint.LookAlikes(d))))
	go func() {
		r := &osint.Report{Kind: osint.KindDomain, Target: d, Sections: []osint.Section{osint.LookAlikeSection(ctx, d, time.Now())}}
		md := r.Markdown()
		if i := strings.Index(md, "\n## "); i >= 0 {
			md = md[i:]
		}
		uiDo(func() {
			if ctx.Err() != nil || v.target != d {
				return
			}
			v.setReport(v.text + md)
			v.status.SetText("")
		})
	}()
}

// askHeaders asks for an e-mail's headers, pasted.
func (v *osintView) askHeaders() {
	e := newDlgEntry()
	e.MultiLine = true
	e.Wrapping = fyne.TextWrapOff
	e.SetMinRowsVisible(12)
	e.SetPlaceHolder(tr("Paste the message's headers (in Gmail: ⋮ > Show original; in Outlook: File > Properties; in Thunderbird: Ctrl+U). Ctrl+Enter reads them."))
	note := widget.NewLabel(tr("They are read on this computer; nothing is sent."))
	note.Importance = widget.LowImportance
	var d *dialog.ConfirmDialog
	read := func() {
		if raw := e.Text; strings.TrimSpace(raw) != "" {
			d.Hide()
			v.openHeaders(raw, "")
		}
	}
	e.ctrlEnter = read
	d = dialog.NewCustomConfirm(tr("E-mail headers"), tr("Read"), tr("Cancel"), container.NewBorder(nil, note, nil, nil, e), func(ok bool) {
		if ok {
			read()
		}
	}, v.a.win)
	d.Resize(fyne.NewSize(760, 460))
	showDialog(v.a.win, d)
	v.a.win.Canvas().Focus(e)
}

// openHeaders shows what an e-mail's headers say; name is the .eml file's.
func (v *osintView) openHeaders(raw, name string) {
	r, err := osint.HeadersReport(raw)
	if err != nil {
		v.status.SetText(err.Error())
		return
	}
	v.kind, v.target, v.fs, v.path, v.local, v.exif = osint.KindHeaders, r.Target, nil, "", "", nil
	v.log = osint.NewLog()
	src := "e-mail headers, pasted"
	if name != "" {
		src = "e-mail file " + name
	}
	osint.Note(v.logCtx(), src, time.Now(), []byte(raw), nil)
	v.input.SetText("")
	md := r.Markdown()
	if name != "" {
		md = strings.Replace(md, "\n", "\n\n"+tr("File: ")+name+"\n", 1)
	}
	v.setReport(md)
	v.status.SetText("")
	v.showTools()
}

// openEML reads a saved message's headers.
func (v *osintView) openEML(f vfs.FS, p string) {
	ctx := v.ctx
	go func() {
		var raw []byte
		rc, err := f.Open(p)
		if err == nil {
			raw, err = io.ReadAll(io.LimitReader(rc, 1<<20)) // the headers are at the start
			rc.Close()
		}
		uiDo(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				v.status.SetText(err.Error())
				return
			}
			if v.openSaved(string(raw)) {
				return
			}
			v.openHeaders(string(raw), vfs.Base(p))
		})
	}()
}

// followLink adds where the link leads to the report.
func (v *osintView) followLink() {
	u, ctx := v.target, v.logCtx()
	if u == "" || strings.Contains(v.text, "\n## Where the link leads\n") {
		return
	}
	v.status.SetText(tr("Following the link…"))
	go func() {
		r := &osint.Report{Kind: osint.KindURL, Target: u, Sections: []osint.Section{osint.FollowURL(ctx, u)}}
		md := r.Markdown()
		if i := strings.Index(md, "\n## "); i >= 0 {
			md = md[i:]
		}
		uiDo(func() {
			if ctx.Err() != nil || v.target != u {
				return
			}
			v.setReport(v.text + md)
			v.status.SetText("")
		})
	}()
}

// osintMark opens a saved report: TwinFM finds the target again from it.
const osintMark = "<!-- twinfm-osint "

// saveReport writes the report as Markdown into the folder of the panel
// beside, as osint-<target>-<date>.md; opening that file in the OSINT
// panel takes the investigation up again.
func (v *osintView) saveReport() {
	if v.text == "" {
		v.status.SetText(tr("Look something up first, or open the panel on a photo."))
		return
	}
	name := fmt.Sprintf("osint-%s-%s.md", fileSafe(v.shown()), time.Now().Format("2006-01-02-1504"))
	head := fmt.Sprintf("%skind=%s target=%s saved=%s -->\n", osintMark, v.kind, url.QueryEscape(v.target), time.Now().Format(time.RFC3339))
	v.writeBeside(name, []byte(head+v.text+"\n"))
}

// saveEvidence writes the report as one HTML page with each source asked,
// when, and the SHA-256 of its answer (see osint.EvidenceHTML), beside
// as osint-<target>-<date>-evidence.html.
func (v *osintView) saveEvidence() {
	if v.text == "" {
		v.status.SetText(tr("Look something up first, or open the panel on a photo."))
		return
	}
	now := time.Now()
	page := osint.EvidenceHTML(osint.Evidence{
		Kind: v.kind, Target: v.shown(), Report: v.text, Saved: now,
		Records: v.log.Records(), App: "TwinFM " + Version, Graph: v.graph.PNG(),
	})
	name := fmt.Sprintf("osint-%s-%s-evidence.html", fileSafe(v.shown()), now.Format("2006-01-02-1504"))
	if v.writeBeside(name, page) {
		v.status.SetText(fmt.Sprintf(tr("Saved: %s, with %d sources asked, each with its time and the SHA-256 of its answer. Open it in a browser; Print saves it as PDF."), name, len(v.log.Records())))
	}
}

// showGraph shows the case's links as a picture, with saving it and the
// graph for Gephi and Maltego.
func (v *osintView) showGraph() {
	if len(v.graph.Edges()) == 0 {
		v.status.SetText(tr("Nothing to draw yet: look a domain, an address or an e-mail up; each report adds what it names to the graph."))
		return
	}
	pic := v.graph.PNG()
	img := canvas.NewImageFromResource(fyne.NewStaticResource("graph.png", pic))
	img.FillMode = canvas.ImageFillContain
	img.SetMinSize(fyne.NewSize(900, 600))
	base := fmt.Sprintf("osint-graph-%s-%s", fileSafe(v.shown()), time.Now().Format("2006-01-02-1504"))
	var d dialog.Dialog
	saveAs := func(ext string, data []byte, note string) func() {
		return func() {
			if v.writeBeside(base+ext, data) && note != "" {
				v.status.SetText(tr("Saved: ") + base + ext + ". " + note)
			}
			d.Hide()
		}
	}
	buttons := container.NewHBox(
		widget.NewButtonWithIcon(tr("Save the picture"), theme.DocumentSaveIcon(), saveAs(".png", pic, "")),
		widget.NewButton(tr("For Gephi (GEXF)"), saveAs(".gexf", v.graph.GEXF(), tr("Gephi: File, Open."))),
		widget.NewButton("GraphML", saveAs(".graphml", v.graph.GraphML(), tr("Gephi, yEd, Cytoscape: open the file."))),
		widget.NewButton(tr("For Maltego (CSV)"), saveAs("-maltego.csv", v.graph.MaltegoCSV(), tr("Maltego: Import, Import Graph from Table; the type columns name the entities."))),
	)
	n := len(v.graph.Nodes())
	note := widget.NewLabel(fmt.Sprintf(tr("%d things found and %d links, from every report of this panel; each colour is a kind: domain blue, IP address orange, AS violet, e-mail green."), n, len(v.graph.Edges())))
	note.Wrapping = fyne.TextWrapWord
	d = dialog.NewCustom(tr("Links of the case"), tr("Close"), container.NewBorder(note, buttons, nil, nil, container.NewScroll(img)), v.a.win)
	d.Resize(fyne.NewSize(1000, 760))
	d.Show()
}

// writeBeside writes a new file into the folder of the panel beside.
func (v *osintView) writeBeside(name string, data []byte) bool {
	p := v.frame.panel
	if p == nil {
		p = v.a.activePanel()
	}
	t := p.other().tab()
	if t.fs.ReadOnly() {
		v.status.SetText(tr("This place cannot be written to: ") + locDisplay(t.fs, t.path))
		return false
	}
	dst := t.fs.Join(t.path, name)
	if _, err := t.fs.Stat(dst); err == nil {
		v.status.SetText(tr("Already saved: ") + name)
		return false
	}
	w, err := t.fs.Create(dst)
	if err == nil {
		_, err = w.Write(data)
		if cerr := w.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		v.status.SetText(tr("Not saved: ") + err.Error())
		return false
	}
	v.status.SetText(tr("Saved: ") + name)
	v.a.refreshBoth()
	return true
}

// fileSafe makes a target fit a file name.
func fileSafe(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' || r < ' ':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
		if b.Len() > 60 {
			break
		}
	}
	if b.Len() == 0 {
		return "report"
	}
	return b.String()
}

// openSaved takes a saved report up again.
func (v *osintView) openSaved(raw string) bool {
	if !strings.HasPrefix(raw, osintMark) {
		return false
	}
	head, body, ok := strings.Cut(raw, "\n")
	if !ok {
		return false
	}
	var kind, target string
	for _, f := range strings.Fields(strings.TrimSuffix(strings.TrimPrefix(head, osintMark), "-->")) {
		k, val, _ := strings.Cut(f, "=")
		switch k {
		case "kind":
			kind = val
		case "target":
			target, _ = url.QueryUnescape(val)
		}
	}
	v.kind, v.target, v.fs, v.path, v.local, v.exif, v.log = osint.Kind(kind), target, nil, "", "", nil, nil
	if v.kind != osint.KindPhoto && v.kind != osint.KindFile && v.kind != osint.KindHeaders {
		v.input.SetText(target)
	}
	v.setReport(strings.TrimRight(body, "\n"))
	v.showTools()
	return true
}

// osintPromptFor is osintPrompt for one kind of target ("" for all), its
// kind marks taken out.
func osintPromptFor(k osint.Kind) string {
	var out []string
	for _, l := range strings.Split(osintPrompt, "\n") {
		if rest, ok := strings.CutPrefix(l, "- ["); ok {
			tags, text, _ := strings.Cut(rest, "] ")
			if k != "" && !slices.Contains(strings.Fields(tags), string(k)) {
				continue
			}
			l = "- " + text
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// glossaryMarkdown explains the fields of a report, shown under it; it
// is not part of the report that is saved or given to the AI.
func glossaryMarkdown(md string) string {
	terms := osint.Glossary(md)
	if len(terms) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n## " + tr("What the fields mean") + "\n\n")
	for _, t := range terms {
		b.WriteString("- **" + t.Name + "**: " + tr(t.Meaning) + "\n")
	}
	return b.String()
}

// logCtx is the panel's context with the report's log: the lookups made
// with it are kept for Save as evidence.
func (v *osintView) logCtx() context.Context { return osint.WithLog(v.ctx, v.log) }

// noteLocalFile keeps a file's SHA-256 in the log, read in the background.
func noteLocalFile(l *osint.Log, f vfs.FS, p string) {
	go func() {
		at := time.Now()
		rc, err := f.Open(p)
		h := sha256.New()
		var n int64
		if err == nil {
			n, err = io.Copy(h, rc)
			rc.Close()
		}
		r := osint.Record{At: at, Took: time.Since(at), Source: "file " + locDisplay(f, p), Bytes: n}
		if err != nil {
			r.Status = err.Error()
		} else {
			r.Status = "read"
			r.SHA256 = hex.EncodeToString(h.Sum(nil))
		}
		l.Add(r)
	}()
}

// maxList is the largest file read as a list of targets.
const maxList = 1 << 20

// listFile tells a name a list of targets may have.
func listFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".csv", ".tsv", ".lst", ".list":
		return true
	}
	return false
}

// openListOr looks up each domain and IP address of a list file and shows
// one table; a text file that is not such a list is opened as a file.
func (v *osintView) openListOr(f vfs.FS, p string) {
	ctx := v.ctx
	go func() {
		var raw []byte
		rc, err := f.Open(p)
		if err == nil {
			raw, err = io.ReadAll(io.LimitReader(rc, maxList))
			rc.Close()
		}
		uiDo(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil || !osint.LooksLikeList(string(raw)) {
				v.openFile(f, p)
				return
			}
			v.runBatch(f, p, string(raw))
		})
	}()
}

// runBatch looks the list's targets up, four at a time.
func (v *osintView) runBatch(f vfs.FS, p, text string) {
	targets, skipped := osint.BatchTargets(text)
	name := vfs.Base(p)
	v.kind, v.target, v.fs, v.path, v.local, v.exif, v.rows = osint.KindList, name, nil, p, "", nil, nil
	v.log = osint.NewLog()
	noteLocalFile(v.log, f, p)
	v.input.SetText("")
	v.setReport(fmt.Sprintf("# %s (%s, %d targets)\n\n…", name, osint.KindList, len(targets)))
	v.showTools()
	v.status.SetText(fmt.Sprintf(tr("Looking up %d of %d…"), 0, len(targets)))
	ctx := v.logCtx()
	go func() {
		rows := osint.Batch(ctx, targets, time.Now(), func(done int) {
			uiDo(func() {
				if ctx.Err() == nil && v.path == p && v.kind == osint.KindList && v.status.Text != "" {
					v.status.SetText(fmt.Sprintf(tr("Looking up %d of %d…"), done, len(targets)))
				}
			})
		})
		uiDo(func() {
			if ctx.Err() != nil || v.path != p || v.kind != osint.KindList {
				return
			}
			v.rows = rows
			v.setReport(osint.BatchMarkdown(name, rows, skipped))
			v.status.SetText("")
			v.showTools()
		})
	}()
}

// saveCSV writes a list's table beside as CSV.
func (v *osintView) saveCSV() {
	if len(v.rows) == 0 {
		return
	}
	name := fmt.Sprintf("osint-%s-%s.csv", fileSafe(strings.TrimSuffix(v.target, filepath.Ext(v.target))), time.Now().Format("2006-01-02-1504"))
	v.writeBeside(name, osint.BatchCSV(v.rows))
}

// watches are the watched targets, beside the config.
func (v *osintView) watches() osint.WatchList {
	return osint.WatchList{Dir: v.a.cfg.OSINTWatchDir()}
}

// watchRow starts or stops watching the target.
func (v *osintView) watchRow() fyne.CanvasObject {
	ws := v.watches()
	_, on := ws.Get(v.kind, v.target)
	what := widget.NewLabel(tr("Watch for changes: TwinFM looks the target up again once a day while it runs and says what changed (addresses, name servers, mail, registration, certificates, open ports); looking it up here shows the changes too."))
	what.Wrapping = fyne.TextWrapWord
	label, icon := tr("Watch"), theme.VisibilityIcon()
	if on {
		label, icon = tr("Stop watching"), theme.VisibilityOffIcon()
	}
	b := widget.NewButtonWithIcon(label, icon, func() {
		var err error
		if on {
			err = ws.Remove(v.kind, v.target)
		} else {
			now := time.Now()
			err = ws.Put(osint.Watch{Snapshot: osint.SnapshotOf(v.found, now), Since: now})
		}
		if err != nil {
			v.a.showError(err)
			return
		}
		if on {
			v.status.SetText(tr("Not watched any more: ") + v.target)
		} else {
			v.status.SetText(tr("Watched: ") + v.target)
		}
		v.showTools()
	})
	return container.NewBorder(nil, nil, nil, b, what)
}

// watchOSINT looks the watched targets up again, each once a day, while
// TwinFM runs, and sends a notification when one has changed.
func (a *App) watchOSINT() {
	time.Sleep(2 * time.Minute) // not while TwinFM is starting
	for {
		ws := osint.WatchList{Dir: a.cfg.OSINTWatchDir()}
		for _, x := range ws.All() {
			if time.Since(x.Taken) < 24*time.Hour {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			r := osint.Lookup(ctx, x.Kind, x.Target)
			cancel()
			if _, cs, ok, err := ws.Update(r, time.Now()); ok && err == nil && len(cs) > 0 {
				msg := fmt.Sprintf(tr("%s has changed (%s): open it in the OSINT panel to see what."), x.Target, plural(osint.ChangedLines(cs), "line"))
				uiDo(func() { a.fa.SendNotification(fyne.NewNotification("TwinFM OSINT", msg)) })
			}
			time.Sleep(10 * time.Second) // gently, one after another
		}
		time.Sleep(time.Hour)
	}
}

// keyFrames saves a video's key frames into a folder beside and lists
// them in the report.
func (v *osintView) keyFrames() {
	if v.video == nil || v.local == "" || strings.Contains(v.text, "\n## Key frames\n") {
		return
	}
	p := v.frame.panel
	if p == nil {
		p = v.a.activePanel()
	}
	t := p.other().tab()
	lp, ok := t.fs.(vfs.LocalPather)
	if !ok || t.fs.ReadOnly() {
		v.status.SetText(tr("This place cannot be written to: ") + locDisplay(t.fs, t.path))
		return
	}
	name := "osint-" + fileSafe(strings.TrimSuffix(vfs.Base(v.path), filepath.Ext(v.path))) + "-frames"
	dir := filepath.Join(lp.LocalPath(t.path), name)
	src, dur, path, ctx := v.local, v.video.Duration, v.path, v.ctx
	v.status.SetText(tr("Saving key frames…"))
	go func() {
		names, err := osint.KeyFrames(ctx, src, dur, 6, dir)
		uiDo(func() {
			if ctx.Err() != nil || v.path != path {
				return
			}
			var b strings.Builder
			fmt.Fprintf(&b, "\n## Key frames\n_saved into %s, beside_\n\n", name)
			for _, n := range names {
				b.WriteString("- " + n + "\n")
			}
			if err != nil {
				b.WriteString("- (" + err.Error() + ")\n")
			}
			v.setReport(v.text + b.String())
			v.status.SetText(tr("Key frames saved beside: open one in the OSINT panel (Alt+Shift+N on it) to search for it by image."))
			v.a.refreshBoth()
		})
	}()
}

// sunRow works out the sun at the photo's place and time and, from a
// shadow measured in the photo, when it was taken; and lists the
// satellite images of the place near the date.
func (v *osintView) sunRow(lat, lon float64, taken time.Time, camera *time.Location, facing *float64) fyne.CanvasObject {
	what := widget.NewLabel(tr("Sun and shadow: where the sun was at the photo's time and, from an object's height and its shadow's length measured in the photo (any units, the same for both), at what times that day it gave such a shadow. Satellite images: the Sentinel-2 pictures of the place within ten days of the date, with their clouds. Sky: the light (day, twilight, night), the season, sunrise and sunset, the moon's phase, place and lit side, the planets and the brightest stars, and, when the phone wrote which way the camera faced, where the sun and the moon were from it. Address: what OpenStreetMap has at the position (sends the position to nominatim.openstreetmap.org, or the server named in the settings' address_service; \"off\" turns it off)."))
	what.Wrapping = fyne.TextWrapWord
	height, shadow := widget.NewEntry(), widget.NewEntry()
	height.SetPlaceHolder(tr("height"))
	shadow.SetPlaceHolder(tr("shadow"))
	sun := widget.NewButtonWithIcon(tr("Sun and shadow"), theme.ColorPaletteIcon(), func() {
		h, _ := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(height.Text), ",", "."), 64)
		sh, _ := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(shadow.Text), ",", "."), 64)
		ratio := 0.0
		if h > 0 && sh > 0 {
			ratio = sh / h
		}
		r := &osint.Report{Sections: []osint.Section{osint.SunSection(lat, lon, taken, camera, ratio)}}
		v.setReport(withoutSection(v.text, osint.SunTitle) + sectionsOnly(r.Markdown()))
	})
	addr := widget.NewButtonWithIcon(tr("Address"), theme.HomeIcon(), func() {
		if strings.Contains(v.text, "\n## "+osint.AddressTitle+"\n") {
			return
		}
		base := v.a.cfg.AddressService
		cache := ""
		if d, err := os.UserCacheDir(); err == nil {
			cache = filepath.Join(d, "twinfm", "nominatim")
		}
		ctx, path := v.logCtx(), v.path
		v.status.SetText(tr("Asking OpenStreetMap for the address…"))
		go func() {
			r := &osint.Report{Sections: []osint.Section{osint.AddressSection(ctx, base, lat, lon, curLang, cache)}}
			md := sectionsOnly(r.Markdown())
			uiDo(func() {
				if ctx.Err() != nil || v.path != path {
					return
				}
				v.setReport(v.text + md)
				v.status.SetText("")
			})
		}()
	})
	if v.a.cfg.AddressService == "off" {
		addr.Disable()
	}
	sky := widget.NewButtonWithIcon(tr("Sky"), theme.VisibilityIcon(), func() {
		r := &osint.Report{Sections: []osint.Section{osint.SkySection(lat, lon, taken, camera, facing)}}
		v.setReport(withoutSection(v.text, osint.SkyTitle) + sectionsOnly(r.Markdown()))
	})
	sat := widget.NewButtonWithIcon(tr("Satellite images"), theme.SearchIcon(), func() {
		if strings.Contains(v.text, "\n## "+osint.SatelliteTitle+"\n") {
			return
		}
		day := taken
		if day.IsZero() {
			day = time.Now()
		}
		ctx, path := v.logCtx(), v.path
		v.status.SetText(tr("Asking for satellite images…"))
		go func() {
			r := &osint.Report{Sections: []osint.Section{osint.SatelliteSection(ctx, lat, lon, day, 10)}}
			md := sectionsOnly(r.Markdown())
			uiDo(func() {
				if ctx.Err() != nil || v.path != path {
					return
				}
				v.setReport(v.text + md)
				v.status.SetText("")
			})
		}()
	})
	inputs := container.NewHBox(widget.NewLabel(tr("Object:")), container.NewGridWrap(fyne.NewSize(90, height.MinSize().Height), height), widget.NewLabel(tr("shadow:")), container.NewGridWrap(fyne.NewSize(90, shadow.MinSize().Height), shadow), sun, sky, sat, addr)
	return container.NewVBox(what, inputs)
}

// sectionsOnly is a report's Markdown without its title line.
func sectionsOnly(md string) string {
	if i := strings.Index(md, "\n## "); i >= 0 {
		return md[i:]
	}
	return md
}

// withoutSection is a report without one "## title" section.
func withoutSection(md, title string) string {
	i := strings.Index(md, "\n## "+title+"\n")
	if i < 0 {
		return md
	}
	j := strings.Index(md[i+1:], "\n## ")
	if j < 0 {
		return md[:i]
	}
	return md[:i] + md[i+1+j:]
}

// moonRow finds the days of a year when the moon had the phase seen in a
// photo: for a photo without a date (from a messenger), or a place typed
// without one. The days are counted in the place's zone when there is a
// place, else in UTC.
func (v *osintView) moonRow(sp *osint.Spot) fyne.CanvasObject {
	what := widget.NewLabel(tr("The moon in a photo: choose its phase and a year for the days the moon was like that (the phase is the same everywhere on the Earth at one moment)."))
	what.Wrapping = fyne.TextWrapWord
	names := make([]string, len(osint.MoonPhases))
	for i, p := range osint.MoonPhases {
		names[i] = tr(p)
	}
	phase := widget.NewSelect(names, nil)
	phase.PlaceHolder = tr("the phase")
	year := widget.NewEntry()
	y := time.Now().Year()
	if sp != nil && !sp.At.IsZero() {
		y = sp.At.Year()
	} else if v.exif != nil && !v.exif.Taken.IsZero() {
		y = v.exif.Taken.Year()
	} else if n, ok := pics.TimeInName(vfs.Base(v.path)); ok && v.kind == osint.KindPhoto {
		y = n.At.Year()
	}
	year.SetText(strconv.Itoa(y))
	find := widget.NewButtonWithIcon(tr("When?"), theme.SearchIcon(), func() {
		yi, err := strconv.Atoi(strings.TrimSpace(year.Text))
		if err != nil || yi < 1800 || yi > 2200 || phase.SelectedIndex() < 0 {
			v.status.SetText(tr("Choose the phase and type a year from 1800 to 2200."))
			return
		}
		var zone *time.Location
		if sp != nil {
			zone = sp.Zone
			if zone == nil {
				zone = osint.PlaceZone(sp.Lat, sp.Lon)
			}
		}
		r := &osint.Report{Sections: []osint.Section{osint.MoonSection(yi, osint.MoonPhases[phase.SelectedIndex()], zone)}}
		v.status.SetText("")
		v.setReport(withoutSection(v.text, osint.MoonTitle) + sectionsOnly(r.Markdown()))
	})
	inputs := container.NewHBox(widget.NewLabel(tr("The moon:")), phase, widget.NewLabel(tr("year:")), container.NewGridWrap(fyne.NewSize(80, year.MinSize().Height), year), find)
	return container.NewVBox(what, inputs)
}
