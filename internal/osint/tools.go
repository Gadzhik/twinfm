// Package osint gathers open-source information about a photo, a domain,
// an IP address or a user name: lookups TwinFM does itself (DNS, RDAP,
// certificate logs, Shodan's free InternetDB), links to web tools (reverse
// image search, SunCalc, Overpass Turbo, maps) and the command lines of
// the well-known programs when they are installed (ExifTool, theHarvester,
// SpiderFoot, Recon-ng, Sherlock, Maigret).
//
// Nothing here runs by itself: every lookup and every program is started
// by the user, and the programs run in TwinFM's terminal where their
// output can be seen.
package osint

import (
	"net"
	"net/netip"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Kind is what a target is.
type Kind string

const (
	KindPhoto    Kind = "photo"
	KindDomain   Kind = "domain"
	KindIP       Kind = "ip"
	KindUsername Kind = "username"
	KindEmail    Kind = "email"
	KindPhone    Kind = "phone"
	KindFile     Kind = "file"   // a file (not a photo): its hashes
	KindHash     Kind = "hash"   // MD5, SHA-1 or SHA-256 of a file
	KindCrypto   Kind = "crypto" // a Bitcoin or Ethereum address
	KindMAC      Kind = "mac"
	KindUnknown  Kind = ""
)

var (
	domainRe = regexp.MustCompile(`^(?i)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	// a name or an address does not start with "-": a program given it
	// would read it as an option ("-oX": write to the file X)
	usernameRe = regexp.MustCompile(`^@?[A-Za-z0-9_.][A-Za-z0-9_.-]{1,39}$`)
	emailRe    = regexp.MustCompile(`^[^@\s-][^@\s]*@([^@\s]+)$`)
	plainRe    = regexp.MustCompile(`^[A-Za-z0-9_./:@-]+$`)
)

// Detect says what a typed target is: "1.2.3.4", "example.com",
// "https://example.com/x", "user@example.com", "+7 916 123-45-67",
// "@name" or "name".
func Detect(s string) (Kind, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return KindUnknown, ""
	}
	if strings.HasPrefix(s, "@") && usernameRe.MatchString(s) { // "@john.doe" is a name, not a domain
		return KindUsername, s[1:]
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return KindIP, a.String()
	}
	if k, v, ok := detectPlace(s); ok { // before the phone: "43.5855, 39.7231" is digits too
		return k, v
	}
	if k, v, ok := detectOrg(s); ok {
		return k, v
	}
	if u, ok := detectURL(s); ok { // before the domain: the link, not only its host
		return KindURL, u
	}
	if k, v, ok := detectMore(s); ok { // before the phone: a hash may be all digits
		return k, v
	}
	if p, ok := isPhone(s); ok { // digits only: "89161234567" is a number, not a user name
		return KindPhone, p
	}
	if m := emailRe.FindStringSubmatch(s); m != nil && domainRe.MatchString(m[1]) {
		return KindEmail, strings.ToLower(s)
	}
	h := s
	if i := strings.Index(h, "://"); i >= 0 {
		h = h[i+3:]
	}
	h = strings.SplitN(h, "/", 2)[0]
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	if a, err := netip.ParseAddr(strings.Trim(h, "[]")); err == nil && h != s {
		return KindIP, a.String()
	}
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	if domainRe.MatchString(h) {
		return KindDomain, strings.TrimPrefix(h, "www.")
	}
	if usernameRe.MatchString(s) {
		return KindUsername, strings.TrimPrefix(s, "@")
	}
	return KindUnknown, s
}

// OptionLike tells a target a program would take for one of its options
// (it starts with "-"): it is never given to one, whatever chose it (a
// list file, the model's next step).
func OptionLike(target string) bool { return strings.HasPrefix(target, "-") }

// Tool is a program or a site.
type Tool struct {
	ID    string
	Name  string
	Kinds []Kind
	What  string   // one line, for the user and the model
	Bins  []string // the program's names; none for a site
	// Install is how to get it: per GOOS, "" key for any
	Install map[string]string
	URL     string // the project's or the site's page
	// args are the program's arguments, "%s" standing for the target
	args []string
	// inBox: the TwinFM OSINT container image has it
	inBox bool
	// console: an interactive program, started without a target, only in
	// the terminal
	console bool
	// argsFor, when set, gives the arguments by the program found (its
	// name without .exe) and the target's kind
	argsFor func(bin string, k Kind) []string
	// link is the site's page about a target ("" when it has none for it)
	link func(k Kind, target string) string
}

// LinkFor is the page to open for a target of kind k: the site's page
// about it when it has one, else its home page.
func (t Tool) LinkFor(k Kind, target string) string {
	if t.link != nil && target != "" {
		if u := t.link(k, target); u != "" {
			return u
		}
	}
	return t.URL
}

// Covers tells whether t is of use for this target: a phone site that
// knows only some countries is not, for a number of another.
func (t Tool) Covers(k Kind, target string) bool {
	if (k == KindPhone || k == KindCrypto || k == KindUsername) && t.link != nil && target != "" {
		return t.link(k, target) != ""
	}
	return true
}

// phoneSite is a site with a page per number.
func phoneSite(id, name, what, home string) Tool {
	return Tool{ID: id, Name: name, Kinds: []Kind{KindPhone}, What: what, URL: home,
		link: func(k Kind, s string) string {
			if k != KindPhone {
				return ""
			}
			return PhoneLink(id, s)
		}}
}

// Tools is the catalogue, in the order they are offered.
var Tools = []Tool{
	{ID: "exiftool", Name: "ExifTool", Kinds: []Kind{KindPhoto, KindFile}, Bins: []string{"exiftool"},
		What: "all metadata of a photo or a document: EXIF, XMP, IPTC, maker notes, HEIC and video",
		Install: map[string]string{"linux": "sudo pacman -S perl-image-exiftool   (Debian/Ubuntu: sudo apt install libimage-exiftool-perl)",
			"windows": "winget install OliverBetz.ExifTool", "darwin": "brew install exiftool"},
		URL: "https://exiftool.org", args: []string{"-a", "-G1", "-s", "%s"}, inBox: true},
	{ID: "theharvester", Name: "theHarvester", Kinds: []Kind{KindDomain}, Bins: []string{"theHarvester", "theharvester"},
		What:    "subdomains, hosts and public e-mail addresses of a domain from search engines and certificate logs",
		Install: map[string]string{"": "pipx install git+https://github.com/laramies/theHarvester"},
		URL:     "https://github.com/laramies/theHarvester", args: []string{"-d", "%s", "-b", "crtsh,duckduckgo,hackertarget,rapiddns", "-l", "200"}, inBox: true},
	{ID: "spiderfoot", Name: "SpiderFoot", Kinds: []Kind{KindDomain, KindIP, KindEmail, KindUsername}, Bins: []string{"spiderfoot", "sf.py"},
		What:    "automatic collection from 200+ sources about a domain, IP, e-mail or name; a web interface on http://127.0.0.1:5001",
		Install: map[string]string{"": "pipx install git+https://github.com/smicallef/spiderfoot   (then: spiderfoot -l 127.0.0.1:5001)"},
		URL:     "https://github.com/smicallef/spiderfoot", args: []string{"-s", "%s", "-u", "passive", "-q"}, inBox: true},
	{ID: "recon-ng", Name: "Recon-ng", Kinds: []Kind{KindDomain}, Bins: []string{"recon-ng"},
		What:    "a console for reconnaissance modules (whois, DNS, hosts, contacts), with a workspace per investigation",
		Install: map[string]string{"linux": "pipx install git+https://github.com/lanmaster53/recon-ng   (or the distribution's recon-ng package)", "": "pipx install git+https://github.com/lanmaster53/recon-ng"},
		URL:     "https://github.com/lanmaster53/recon-ng", args: []string{}, inBox: true, console: true},
	{ID: "subfinder", Name: "subfinder", Kinds: []Kind{KindDomain}, Bins: []string{"subfinder"},
		What:    "subdomains of a domain from passive sources (certificate logs, DNS datasets, archives); it does not touch the domain's servers",
		Install: map[string]string{"": "go install github.com/projectdiscovery/subfinder/v2/cmd/subfinder@latest   (or a release from https://github.com/projectdiscovery/subfinder/releases)"},
		URL:     "https://github.com/projectdiscovery/subfinder", args: []string{"-d", "%s", "-silent", "-nc", "-duc", "-max-time", "5"}, inBox: true},
	{ID: "gau", Name: "gau", Kinds: []Kind{KindDomain}, Bins: []string{"gau"},
		What:    "the domain's old URLs known to Common Crawl, AlienVault OTX and urlscan: forgotten pages, files, parameters; passive (the Wayback Machine has its own link below)",
		Install: map[string]string{"": "go install github.com/lc/gau/v2/cmd/gau@latest   (or a release from https://github.com/lc/gau/releases)"},
		URL:     "https://github.com/lc/gau", args: []string{"--providers", "commoncrawl,otx,urlscan", "--blacklist", "png,jpg,jpeg,gif,svg,ico,css,woff,woff2,ttf,eot", "--timeout", "30", "%s"}, inBox: true},
	{ID: "httpx", Name: "httpx", Kinds: []Kind{KindDomain, KindIP}, Bins: []string{"httpx-toolkit", "httpx-pd"},
		What:    "what answers on the host over HTTP and HTTPS: status, title, server, technologies, redirect, address. Active: the host sees this computer's address, as when visiting the site",
		Install: map[string]string{"linux": "sudo apt install httpx-toolkit (Kali), or a release from https://github.com/projectdiscovery/httpx/releases renamed httpx-pd (the name httpx is also a Python program's)", "": "a release from https://github.com/projectdiscovery/httpx/releases, renamed httpx-pd (the name httpx is also a Python program's)"},
		URL:     "https://github.com/projectdiscovery/httpx", args: []string{"-u", "%s", "-sc", "-title", "-server", "-td", "-ip", "-location", "-silent", "-nc", "-duc"}, inBox: true},
	{ID: "sherlock", Name: "Sherlock", Kinds: []Kind{KindUsername}, Bins: []string{"sherlock"},
		What:    "which of 400+ sites have an account with this user name",
		Install: map[string]string{"": "pipx install sherlock-project"},
		URL:     "https://github.com/sherlock-project/sherlock", args: []string{"--print-found", "--no-color", "%s"}, inBox: true},
	{ID: "maigret", Name: "Maigret", Kinds: []Kind{KindUsername}, Bins: []string{"maigret"},
		What:    "accounts by user name on 3000+ sites, Russian-language ones too, with what the profiles say",
		Install: map[string]string{"": "pipx install maigret"},
		URL:     "https://github.com/soxoj/maigret", args: []string{"%s", "--no-color", "--no-progressbar"}, inBox: true},
	{ID: "holehe", Name: "holehe", Kinds: []Kind{KindEmail}, Bins: []string{"holehe"},
		What:    "on which of 120 sites an e-mail address is registered (it writes nothing to the address)",
		Install: map[string]string{"": "pipx install holehe"},
		URL:     "https://github.com/megadose/holehe", args: []string{"--no-color", "--no-clear", "-NP", "%s"}, inBox: true},
	{ID: "phoneinfoga", Name: "PhoneInfoga", Kinds: []Kind{KindPhone}, Bins: []string{"phoneinfoga"},
		What:    "a phone number's country and carrier, and ready search-engine queries for where it is published",
		Install: map[string]string{"": "download from https://github.com/sundowndev/phoneinfoga/releases"},
		URL:     "https://github.com/sundowndev/phoneinfoga", args: []string{"scan", "-n", "%s"}, inBox: true},
	{ID: "shodan", Name: "Shodan", Kinds: []Kind{KindIP, KindDomain}, What: "open ports, services and known vulnerabilities of servers on the internet",
		URL: "https://www.shodan.io", link: func(k Kind, s string) string {
			if k == KindIP {
				return ShodanURL(s)
			}
			return ""
		}},
	{ID: "censys", Name: "Censys", Kinds: []Kind{KindIP, KindDomain}, What: "hosts and certificates seen on the internet",
		URL: "https://search.censys.io", link: func(k Kind, s string) string {
			if k == KindIP {
				return CensysURL(s)
			}
			return ""
		}},
	phoneSite("phonesearch", "Web search for the number", "where the number is published: companies, ads, forums (DuckDuckGo, in all its formats)", "https://duckduckgo.com"),
	phoneSite("zvonili", "Zvonili", "reviews of numbers that called (spam, debt collectors, sales): Russia, Belarus, Ukraine", "https://zvonili.com"),
	phoneSite("ktozvonil", "KtoZvonil", "reviews of Russian numbers that called: spam, scams, companies", "https://ktozvonil.net"),
	phoneSite("spamcalls", "SpamCalls", "spam reports for numbers of many countries", "https://spamcalls.net"),
	phoneSite("whocallsme", "WhoCallsMe", "reports of numbers that called, USA and Canada", "https://whocallsme.com"),
	phoneSite("syncme", "Sync.ME", "caller ID: the name and spam reports its users saw for the number", "https://sync.me"),
	phoneSite("truecaller", "Truecaller", "caller ID and spam reports (signing in is needed for the result)", "https://www.truecaller.com"),
	{ID: "lens", Name: "Google Lens", Kinds: []Kind{KindPhoto}, What: "reverse image search: where else the picture is and what is in it",
		URL: "https://lens.google.com"},
	{ID: "yandex", Name: "Yandex Images", Kinds: []Kind{KindPhoto}, What: "reverse image search, often the best at buildings, places and faces of public people",
		URL: "https://yandex.com/images/"},
	{ID: "bing", Name: "Bing Visual Search", Kinds: []Kind{KindPhoto}, What: "reverse image search", URL: "https://www.bing.com/visualsearch"},
	{ID: "tineye", Name: "TinEye", Kinds: []Kind{KindPhoto}, What: "where the exact picture was published first (finds edited copies)",
		URL: "https://tineye.com"},
	{ID: "suncalc", Name: "SunCalc", Kinds: []Kind{KindPhoto}, What: "the sun's direction and shadows at a place and time: checks a photo's time and place",
		URL: "https://www.suncalc.org"},
	{ID: "overpass", Name: "Overpass Turbo", Kinds: []Kind{KindPhoto}, What: "searches OpenStreetMap for places with what a photo shows (a church next to a river, a bridge with towers)",
		URL: "https://overpass-turbo.eu"},
	{ID: "peakvisor", Name: "PeakVisor", Kinds: []Kind{KindPhoto}, What: "names mountains from their outline on the horizon",
		URL: "https://peakvisor.com"},
	{ID: "maltego", Name: "Maltego", Kinds: []Kind{KindDomain, KindIP, KindEmail, KindUsername}, Bins: []string{"maltego"},
		What:    "a graph of the links between people, domains, companies and addresses (a desktop program; the free edition is limited)",
		Install: map[string]string{"": "download from https://www.maltego.com/downloads/"}, URL: "https://www.maltego.com"},
	{ID: "osintframework", Name: "OSINT Framework", Kinds: []Kind{KindPhoto, KindDomain, KindIP, KindEmail, KindUsername, KindPhone, KindFile, KindHash, KindCrypto, KindMAC},
		What: "a catalogue of OSINT tools by task", URL: "https://osintframework.com"},
}

func init() {
	for _, t := range moreSites {
		if t.ID == "virustotal" {
			t.link = virusTotalLink
		}
		Tools = append(Tools, t)
	}
	// the catalogue last: it lists the rest
	for i, t := range Tools {
		if t.ID == "osintframework" {
			Tools = append(append(Tools[:i:i], Tools[i+1:]...), t)
			break
		}
	}
}

// lookPath is exec.LookPath; tests replace it.
var lookPath = exec.LookPath

// Bin is the installed program of t, "" when there is none (or t is a
// site).
func (t Tool) Bin() string {
	for _, b := range t.Bins {
		if p, err := lookPath(b); err == nil {
			return p
		}
	}
	return ""
}

// InstallHint is how to install t on this system.
func (t Tool) InstallHint() string {
	if h, ok := t.Install[runtime.GOOS]; ok {
		return h
	}
	return t.Install[""]
}

// Runnable tells whether t is a program that can be started here: it is
// installed, or the OSINT container image has it.
func (t Tool) Runnable() bool { return t.args != nil && (t.Bin() != "" || t.inBox && BoxReady()) }

// Console tells whether t is an interactive program (no target).
func (t Tool) Console() bool { return t.console }

// Argv is the program and its arguments for target. A local path as the
// target (a photo) is given as it is; in the container the folder dir is
// mounted on /data and the path is made relative to it. ok is false when t
// cannot be run here.
func (t Tool) Argv(target, dir string) (argv []string, ok bool) {
	if t.args == nil || OptionLike(target) {
		return nil, false
	}
	fill := func(tg string) []string {
		var a []string
		for _, x := range t.argsOf(t.Bin(), tg) {
			if x == "%s" {
				a = append(a, tg)
			} else {
				a = append(a, x)
			}
		}
		return a
	}
	if bin := t.Bin(); bin != "" {
		return append([]string{bin}, fill(target)...), true
	}
	if !t.inBox || !BoxReady() {
		return nil, false
	}
	eng := boxEngine()
	run := []string{eng.Path, "run", "--rm"}
	if t.console {
		run = append(run, "-it")
	}
	if dir != "" {
		run = append(run, "-v", dir+":/data", "-w", "/data")
		if rel, err := filepath.Rel(dir, target); err == nil && filepath.IsAbs(target) && !strings.HasPrefix(rel, "..") {
			target = "/data/" + filepath.ToSlash(rel)
		}
	}
	run = append(run, BoxImage, t.Bins[0])
	return append(run, fill(target)...), true
}

// Command is t's command line for target, quoted for the shell, for the
// terminal and to be shown; "" when t cannot be run here.
func (t Tool) Command(target string) string {
	return t.CommandIn(target, "")
}

// CommandIn is Command with the folder of a local target.
func (t Tool) CommandIn(target, dir string) string {
	argv, ok := t.Argv(target, dir)
	if !ok {
		return ""
	}
	q := make([]string, len(argv))
	for i, a := range argv {
		q[i] = Quote(a)
	}
	if i := strings.LastIndexAny(argv[0], `/\`); i >= 0 {
		q[0] = Quote(strings.TrimSuffix(argv[0][i+1:], ".exe")) // the program's name reads better than its path
	}
	return strings.Join(q, " ")
}

// Quote puts s in single quotes, read literally by a POSIX shell, or on
// Windows by PowerShell.
func Quote(s string) string {
	if s != "" && plainRe.MatchString(s) {
		return s
	}
	if runtime.GOOS == "windows" { // PowerShell doubles a quote inside quotes
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// For lists the tools for a kind of target.
func For(k Kind) []Tool {
	var out []Tool
	for _, t := range Tools {
		for _, tk := range t.Kinds {
			if tk == k {
				out = append(out, t)
				break
			}
		}
	}
	return out
}

// ByID finds a tool.
func ByID(id string) (Tool, bool) {
	for _, t := range Tools {
		if t.ID == id {
			return t, true
		}
	}
	return Tool{}, false
}
