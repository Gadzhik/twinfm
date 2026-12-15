package osint

import (
	"regexp"
	"strings"
)

// Term is a field or a section of a report and what it means.
type Term struct{ Name, Meaning string }

// glossary explains the fields and sections the reports show, by their
// label in lower case. Each says what the field is and, where it is
// often misread, what it does not prove.
var glossary = map[string]string{}

func explain(meaning string, keys ...string) {
	for _, k := range keys {
		glossary[k] = meaning
	}
}

func init() {
	// sections
	explain("Records of the domain name system, asked of this computer's resolver: what the name points to (addresses, aliases), which servers answer for it (name servers) and its text records.", "dns")
	explain("The name the address's owner set for it (a PTR record). It is chosen by whoever holds the address block: it names a host, not a person, and may be missing or made up.", "reverse dns")
	explain("RDAP is the registries' public record of a domain or an address block (it replaces whois): who registered it through which registrar, the dates and the status. Private persons' details are usually hidden.", "registration (rdap)", "network owner (rdap)")
	explain("Who may receive and send mail for the domain: its mail servers (MX) and its SPF and DMARC policies, from DNS.", "mail")
	explain("Every TLS certificate is logged publicly (Certificate Transparency); crt.sh searches the logs. The names in them show subdomains, including ones that no longer exist or were never public.", "subdomains from certificate logs")
	explain("The address the domain points to: the network it belongs to, the company that announces it, and where a geolocation database places it.", "hosting")
	explain("Routing data: which block (prefix) the address is in, which autonomous system announces it to the internet, the abuse contact and the regional registry. It names the network operator, not the user of the address.", "network (ripestat)")
	explain("What Shodan's scanners saw at the address when they last passed (it may be weeks old): open ports, the software answering and known vulnerabilities (CVE) of that software's version. A CVE listed is possible, not confirmed.", "open ports and vulnerabilities")
	explain("The Internet Archive's copies of the site: the first and the last date it was saved. The first copy roughly dates the site; old copies show what it was before.", "internet archive")
	explain("The site as a browser sees it: where it redirects, the server's answer, the page title, the software it names, its security headers and its TLS certificate. The site sees this computer's address.", "website")
	explain("An autonomous system is one network on the internet's routing map (a provider, a hosting company, a big organisation) with its number (ASN). Its holder and the address blocks it announces come from the registries and the routing tables.", "autonomous system (ripestat)")
	explain("What the message says about itself: sender, subject, date, where replies and bounces go. The sender writes all of it, so it can be false; the receiving server's checks below are what can be trusted.", "sender and replies")
	explain("The verdicts the receiving server wrote when the message arrived: SPF (was the sending server allowed to send for the domain), DKIM (is the domain's signature valid), DMARC (do they match the domain shown in From).", "checks by the receiving server")
	explain("The servers the message passed through, read from the Received headers (each server adds one on top). The ones added by the receiving service are reliable; the lower ones can be written by the sender.", "route (oldest first)")
	explain("All the dates of the report in one list, oldest first, with the field and the section each comes from. A date that does not fit with the others is in bold with the reason: a domain registered after the site was already archived (registered again, perhaps by someone else), a document modified before it was created, a message whose Date is days away from its route, a date in the future. Each date is only as good as its source.", "timeline")
	explain("Analytics and advertising ids in the page's code (Google Analytics UA- and G-, Tag Manager GTM-, AdSense ca-pub-, Yandex.Metrika). One owner's sites often share them: PublicWWW finds other pages whose code has the same id. A shared id points to one owner or one web studio; an id can also be copied.", "tracking ids")
	explain("The site's icon and its fingerprints: Shodan's hash (MurmurHash3, the number http.favicon.hash searches) and SHA-256 (Censys). Servers with the same icon are often the same product or one owner's: a login page of the same software, a copy of the site, a phishing clone. A common icon (a CMS's default) matches thousands of unrelated sites.", "favicon")
	explain("Names made from the domain the way squatters and phishers make them (a letter left out, doubled or swapped, a key's neighbour, look-alike letters such as 0 for o or rn for m, a hyphen, other endings) that exist in DNS, with the registration date where RDAP gives it. A new one is worth a look: it may be a phishing site or a domain parked to sell. An old one may simply be another company's.", "look-alike domains")
	explain("One line per domain or IP address of the list file: its address (a domain's first one), when and with whom the domain was registered (RDAP), the network (AS) the address is in, the open ports Shodan saw and its name in reverse DNS. A domain registered in the last 90 days is marked NEW. Click a target to look it up in full; Save as CSV gives the table to a spreadsheet.", "the list")
	explain("Lines of the list that are not a domain or an IP address (a header, a file name, a phone number): they were not looked up.", "not looked up")
	explain("What differs from the last look-up of this watched target: a line new in a section, or gone from it. A new address or name server can be a move to another host or a hijack; a new MX, someone else's mail; a new subdomain in certificate logs, a new service; a new open port, something left open. A section that did not answer this time is not compared.", "changes")
	explain("The targets watched for changes: TwinFM looks each up again once a day while it runs. Click one to look it up now and see what changed.", "watched targets")
	explain("What the video file says about itself, read here by ffprobe: length, picture and sound, when it was created (by the camera's clock, or a converter's), the camera and its software, the program that wrote the file, and the position a phone writes. Messengers and social networks re-encode videos and drop all of it; \"written by\" then names their encoder.", "video")
	explain("Pictures from the video, the middle of six equal parts, saved as JPEG: search engines do not search by video, so a frame goes to Google Lens, Yandex, Bing or TinEye instead. A frame with a sign, a landmark or a face of a public person finds the most.", "key frames")
	explain("A Bitcoin address as the public blockchain has it (blockstream.info): the balance, what it received in all and in how many payments, the number of transactions, the ones not yet confirmed, and the date of the last. Amounts are exact; who owns the address is not on the network, and one person often has many addresses.", "on the network")
	explain("What the sky was like at the place and the photo's time, worked out here (no internet): the light by the sun's height (day, golden hour, civil, nautical and astronomical twilight, night), the season for the hemisphere, the sun's and the moon's rising and setting, the moon's phase and which side of it was lit as seen from the place, the planets to Saturn and the 58 brightest named stars above the horizon, Polaris (its height is about the latitude) and the Milky Way's centre. Positions agree with NASA JPL Horizons to about a tenth of a degree. Compare with the photo: a moon or a star in it that was below the horizon, a wrong phase or lit side, or light that does not fit the twilight means the date, the time or the place is wrong.", "the sky")
	explain("What OpenStreetMap has at the position, from a Nominatim server (asked only on the button, at most once a second, the answers kept on this computer): the nearest mapped address and object. It is the nearest address, not proof of where the camera stood. The data is \u00a9 OpenStreetMap contributors under the ODbL.", "address (openstreetmap)")
	explain("Where the sun was, worked out here from the place and the date: its height and direction at the photo's time and the shadow a 1 m post cast. The EXIF time has no zone, so it is taken in the nearest town's zone, summer time included (at sea, guessed from the longitude); a sun below the horizon in a daylight photo means another zone or a wrong clock. From a shadow measured in the photo: the two times of that day when the sun gave such a shadow, and which way it pointed.", "sun and shadow")
	explain("Sentinel-2 satellite pictures of the place within ten days of the photo's date (one about every two to five days, 10 m a pixel), with their cloud cover: a clear one shows what was there then — buildings, fields, water, snow. They open in the Copernicus Browser (a free account).", "satellite images")
	explain("What the link shows without being opened: the real host, the registered domain and the tricks phishing links use.", "the link")
	explain("The link opened step by step: each redirect and the page it ends on. Scripts are not run, so a page that moves on by script stops the chain.", "where the link leads")
	explain("Metadata the file carries besides its text: who made and saved it, with what program, when. It is written by programs and can be changed by anyone, so it is a clue, not proof.", "document metadata")
	explain("The file's size, its type by its first bytes and its hashes: fingerprints that are the same for every copy of the file. The malware databases are searched by them; the file itself is not sent.", "the file")
	explain("A hash identifies one exact file; its length tells the algorithm. Search it in the malware databases below.", "the hash")
	explain("Read from the address itself: which network it belongs to, its type and whether its checksum is right. Balances and transactions are public on the network, the owner is not.", "the address")
	explain("Read from the MAC address itself: the maker's prefix and the two flag bits.", "the mac address")
	explain("Read from the numbering plan: the country, the area and the kind of line the number range was given for, and to which carrier. The number may have moved to another carrier since.", "the number")

	// DNS and mail
	explain("An IP address the name points to (A record for IPv4, AAAA for IPv6). A big site may show several, or different ones in different places.", "address")
	explain("The name is an alias (CNAME) of this other name, often a hosting or CDN service.", "alias of")
	explain("The servers that hold the domain's DNS records (NS). They often show the DNS provider or the registrar.", "name server")
	explain("Free text records: SPF policies and site-ownership proofs (google-site-verification, MS=…, and the like), which show the services the domain uses.", "txt")
	explain("A server that receives mail for the domain (MX); the lower priority number is tried first. It often shows the mail provider.", "mail server")
	explain("The domain declares that it receives no mail at all.", "null mx")
	explain("Sender Policy Framework: which servers may send mail for the domain (ip4:, include: …); \"-all\" rejects all others, \"~all\" marks them suspicious. In a message: whether the sending server was allowed.", "spf")
	explain("DMARC: the domain's policy for mail that fails SPF and DKIM: p=none (only report), p=quarantine (to spam), p=reject (refuse); rua/ruf are where reports go. In a message: the receiving server's verdict.", "dmarc")
	explain("DomainKeys Identified Mail: the sending domain's cryptographic signature over the message. \"pass\" means the message was not changed and was signed by that domain.", "dkim")

	// RDAP
	explain("When the domain or the block was first registered. A domain registered days ago is a common sign of phishing.", "registration")
	explain("When the registration runs out unless it is renewed.", "expiration", "registrar expiration")
	explain("When the record was last changed (a renewal, a new owner, new name servers).", "last changed", "reregistration", "transfer")
	explain("The company through which the domain was registered (it sells and manages it); its abuse contact takes complaints.", "registrar")
	explain("Who holds the domain or the address block. For people it is usually hidden (\"REDACTED\", a privacy service).", "registrant")
	explain("Contacts for the record: administrative (business), technical (operation), abuse (complaints about spam and attacks).", "administrative", "technical", "abuse", "sponsor", "reseller")
	explain("Registry locks and states (client transfer prohibited and the like): normal protections against theft of the domain, not signs of a problem.", "status")
	explain("The name the regional registry gives the address block.", "network name")
	explain("The first and the last address of the block the address belongs to.", "range")
	explain("The country the holder of the block or the domain registered with, or the country of a phone number's code. Not where a device or a person is.", "country")
	explain("A domain's age by its registration date.", "registered")

	// routing and place
	explain("The address block, as announced on the internet (address/length: /24 is 256 addresses).", "prefix")
	explain("The autonomous system (network) that announces the block, and its holder.", "as")
	explain("Where to report attacks, spam or abuse coming from these addresses.", "abuse contact (for reports of attacks, spam)")
	explain("The regional internet registry that gave out the block: RIPE NCC (Europe, Middle East, Russia), ARIN (North America), APNIC (Asia-Pacific), LACNIC (Latin America), AFRINIC (Africa).", "registry")
	explain("Where MaxMind's GeoLite database places the address. A guess from the holder's records: often the company's seat, not where the server or the person is.", "place", "place by the geolocation database")
	explain("The company that holds the autonomous system.", "holder")
	explain("The address blocks the network announced over the last two weeks.", "ipv4", "ipv6", "announces")

	// Shodan
	explain("Ports that answered Shodan's scan: 22 SSH, 25 mail, 53 DNS, 80 HTTP, 443 HTTPS, 3389 Windows remote desktop, and so on.", "open ports")
	explain("Host names Shodan saw for the address (from certificates and DNS).", "names")
	explain("Software identified on the ports, as CPE names (cpe:/a:maker:product:version).", "software on the ports")
	explain("Shodan's labels for the host: cloud, cdn, vpn, self-signed, honeypot and the like.", "tags")
	explain("Known vulnerabilities (CVE numbers) of the software versions seen. Shodan infers them from the version: they are possible, not proven.", "known vulnerabilities", "vulns")

	// archive and website
	explain("The date of the Internet Archive's first copy of the site.", "first saved")
	explain("The date of its latest copy.", "last saved")
	explain("The site sends the visitor on to this address (an HTTP redirect).", "redirect")
	explain("The server's answer code: 200 OK, 301/302 moved, 403 forbidden, 404 not found, 5xx a server error.", "answer")
	explain("The title the page or the document gives itself (a page's shows in the browser tab).", "title")
	explain("The web server or the platform the site names itself (nginx, Apache, cloudflare …). It can be hidden or false.", "server", "x-powered-by", "x-generator", "via")
	explain("The site builder or CMS named in the page (WordPress 6.x and the like).", "made with (meta generator)")
	explain("Headers that make a browser safer on the site: HSTS (only HTTPS), CSP (which scripts may run), X-Frame-Options (no framing by other sites), X-Content-Type-Options, Referrer-Policy. Missing ones are weaknesses of the site, not of the visitor.", "protective headers sent", "protective headers missing")
	explain("The site's TLS certificate: whom it was issued for, by which authority, how long it is valid, and whether it checks out for this name.", "certificate")
	explain("All the names one certificate covers: they often show other domains of the same owner.", "certificate names")
	explain("The site's rules for crawlers: the paths it lists are often the ones it would rather not have indexed.", "robots.txt")
	explain("Where the site wants vulnerabilities reported (RFC 9116).", "security.txt", "security.txt (where to report a vulnerability)")
	explain("The site could not be reached over HTTPS; the reason follows.", "https")

	// e-mail headers
	explain("The sender as shown. Anyone can write it; the checks say whether the domain really sent it.", "from")
	explain("The message's subject.", "subject")
	explain("The date the sender's program wrote; the times in the route are the servers'.", "date")
	explain("Where replies go if it differs from From. A reply address on another domain is a common trick.", "reply-to")
	explain("Where bounces go (the envelope sender, checked by SPF). Mailing services use their own domain here: normal.", "return-path")
	explain("A unique id the sending system gave the message; its domain usually shows which system sent it.", "message-id")
	explain("One server passing the message to the next, with the time it took.", "hop")
	explain("The first address on the route outside private networks: usually the sending server, sometimes the sender's own computer.", "the first public address on the route")
	explain("The key the message was signed with: the domain (d=) and the selector (s=) of the key in DNS.", "signed by")

	// phone
	explain("The number in the international format, and in E.164 (+ and digits only).", "international")
	explain("The number as it is dialled inside its country.", "national")
	explain("The kind of line its range was given for: mobile, fixed line, toll free, premium rate, VoIP and the like.", "type")
	explain("The time zone of the number's area: when it is a decent hour to call.", "time zone")
	explain("The operator the range was originally given to. With number portability the number may now be with another.", "carrier the range was given to")

	// file, hash, crypto, MAC
	explain("The file's name here.", "name")
	explain("The file's size in bytes.", "size")
	explain("The file's real type, by its first bytes, whatever its name says.", "type by its first bytes")
	explain("Hashes: fingerprints of the file's content. SHA-256 is the one to search by; MD5 and SHA-1 are older but still used by the databases.", "sha-256", "sha-1", "md5", "md5, 32 hex digits", "sha-1, 40 hex digits", "sha-256, 64 hex digits")
	explain("Which blockchain the address belongs to and its type (legacy, script, SegWit, Taproot for Bitcoin).", "network")
	explain("Addresses carry a checksum, so a typo is caught; a wrong one means the address is mistyped or invented.", "checksum", "checksum (eip-55)")
	explain("The first half of a MAC address (OUI) names the maker of the network card, from IEEE's register.", "maker's prefix (oui)")
	explain("Set by the maker: the prefix names the maker.", "universally administered")
	explain("Set by software: phones and laptops make up random addresses per Wi-Fi network, so it names no maker and may change.", "locally administered")
	explain("Addressed to a group of devices, not one.", "group (multicast) address")

	// link
	explain("The server the link really goes to.", "host")
	explain("The domain someone registered (the part before the public suffix such as .com or .co.uk): this is the site, whatever the subdomains say.", "registered domain")

	// companies
	explain("The tax office that gave the company its ИНН: the first two digits are the region.", "tax office that registered it")
	explain("ОГРН: the first digit 1 or 5 is a company's own registration record; digits 2-3 are the year; 4-5 the region.", "registration record", "year the record was made")

	explain("A place and a time typed by hand, for a photo without them in its EXIF (from a messenger, a screenshot): the sun, the sky, satellite images and the address work from them as from a photo's GPS. A place by name is looked up in the list built into TwinFM, in English, the biggest of that name first.", "the place and the time")
	explain("Other places with the same name in the list; the biggest was taken. Type the country's code after a comma (Paris, US) or the coordinates for another.", "other places of that name")
	explain("The days of the year when the moon was in that phase at some hour, counted in the place's zone (UTC without a place). The phase is the same all over the Earth at one moment; a full or a new moon spans 3-5 days here, as the moon looks nearly the same then.", "when the moon was like that")
	explain("A date and time in the file's name, for a photo whose EXIF has none or another. Who named the file decides what it means; checked on Wikimedia Commons against the EXIF of the same files: phone cameras' IMG_20170609_161849 names were the local time taken (396 of 483 to 2 s, 47 more within 10 minutes), Samsung's 20200304_170158 too (429 of 447), Pixel's PXL_ names UTC (386 of 391); WhatsApp's IMG-20190102-WA0006 and Signal's names say when the app saved the file. A name can be changed by anyone: not proof.", "time in the file's name")
	explain("The program that wrote the file: in a photo the camera's or phone's firmware, or the editor that last saved it (Photoshop, GIMP, a phone's editing: then the picture was changed after it was taken); in a video the phone's system version.", "software")
	// documents
	explain("The author the program wrote in: its user's name when the file was created.", "author")
	explain("The user name of the program that last saved the file.", "last saved by")
	explain("The company or the manager from the program's settings or the template.", "company", "manager")
	explain("The template the document was made from; its path can show a user name or a company's server.", "template")
	explain("The time zone the camera or phone wrote for the time taken (OffsetTimeOriginal). Phones write it; most older cameras do not, and then the zone is only guessed from the place.", "time zone")
	explain("How far off the phone thought its position could be (GPSHPositioningError): \u00b15 m is a fix from satellites, hundreds of metres or more a guess from Wi-Fi or cell towers.", "gps accuracy")
	explain("Height from the GPS. EXIF means height above the sea, but many phones (Android ones among them) write the height above the GPS's ellipsoid, which is up to 100 m from sea level (in New York the sea is about 30 m above it, so a street there shows about -28 m); it is also often 10-50 m off, worse indoors. Below zero far from a sea is usually that, not a place below the sea.", "altitude")
	explain("Which way the camera pointed, from the phone's compass (GPSImgDirection), in degrees from north clockwise: 0 north, 90 east, 180 south, 270 west. Magnetic north can be several degrees from true north; a compass near metal or a magnet in a case can be far off.", "camera facing", "camera facing (from true north)", "camera facing (from magnetic north)")
	explain("How fast the phone moved when the photo was taken, from the GPS: a photo from a car, a train or a plane.", "speed")
	explain("The time of the GPS fix, in UTC, from the satellites: it does not depend on the camera's clock. Compared with Taken it shows the camera's time zone, or that its clock was wrong.", "gps time (utc)", "clock")
	explain("A place a program or a person wrote by name (XMP: Lightroom, Photoshop, photo libraries; IPTC: news agencies, older programs): typed or picked, not measured like the GPS, so it can be wrong or belong to another photo.", "place written", "place written (xmp)", "place written (iptc)", "place written (xmp, iptc)")
	explain("The place written by name compared with the GPS position, by the list of towns built into TwinFM (English names only). A city written in another language is not found there; then compare it yourself.", "written and gps")
	explain("When a program (a photo editor, a converter, the phone's own editing) last saved the picture: not when it was taken. Later than Taken means the picture was edited or re-saved.", "saved by a program")
	explain("Dates kept by the program: they can show a document's history (an old file re-dated, or edited after the date it claims).", "created", "modified", "last printed", "metadata changed")
	explain("How many times it was saved, and the total editing time the program counted.", "revision", "editing time, minutes", "editing time")
	explain("The program that made the file and the one that wrote the PDF: they show the user's system and software.", "program", "program version", "program that made it", "program that wrote the pdf")
	explain("Who made tracked changes and comments: names that stay in the file even after the text is accepted.", "authors of changes and comments")
	explain("Properties a company's systems add (client, project, classification): often the most telling.", "custom property")
	explain("The document's own fields for subject, keywords and comments.", "keywords", "comments")
	explain("Ids XMP gives a document and each saved version; the same id in two files means they come from one original.", "document id", "version id")
	explain("A PDF edited by appending: each save adds a part, and the earlier versions, deleted text too, may still be inside.", "saved")
	explain("The PDF is encrypted; its metadata strings may be unreadable.", "encrypted")
	explain("Who printed the document last.", "last printed by")
}

var asLabelRe = regexp.MustCompile(`^as\d+$`)

// Glossary explains the fields and sections that appear in a report in
// Markdown, each once, in the order they appear.
func Glossary(md string) []Term {
	seen := map[string]bool{}
	var out []Term
	try := func(label string) bool {
		k := strings.ToLower(strings.TrimSpace(label))
		k = strings.TrimSuffix(k, " (xmp)")
		if asLabelRe.MatchString(k) {
			k = "as"
		}
		m, ok := glossary[k]
		if !ok {
			return false
		}
		if !seen[m] {
			seen[m] = true
			out = append(out, Term{label, m})
		}
		return true
	}
	section := ""
	for _, l := range strings.Split(md, "\n") {
		switch {
		case strings.HasPrefix(l, "## "):
			t := strings.TrimPrefix(l, "## ")
			section = t
			if strings.HasPrefix(t, HostingPrefix) {
				t = HostingTitle
			} else if strings.HasPrefix(t, "Registration of ") {
				t = "Registration (RDAP)"
			}
			try(t)
		case strings.HasPrefix(l, "- "):
			t := strings.TrimPrefix(l, "- ")
			if strings.HasPrefix(t, "Hop ") {
				try("Hop")
				continue
			}
			label, _, ok := strings.Cut(t, ": ")
			if ok && strings.EqualFold(label, "software") && section == PortsTitle {
				label = "software on the ports" // a photo's or a video's "Software" is the program that wrote it
			}
			if !ok || len(label) > 60 {
				if f := strings.Fields(t); len(f) > 0 && (f[0] == "registered" || f[0] == "signed") {
					try(strings.Join(f[:min(2, len(f))], " "))
					try(f[0])
				}
				continue
			}
			if !try(label) && strings.Contains(label, ", ") {
				for _, p := range strings.Split(label, ", ") {
					try(p)
				}
			}
		}
	}
	return out
}

// Meanings are all the glossary's explanations, for translating them.
func Meanings() []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range glossary {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}
