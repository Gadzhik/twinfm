package osint

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/crypto/sha3"
)

var (
	hashRe   = regexp.MustCompile(`^(?i)[0-9a-f]{32}$|^(?i)[0-9a-f]{40}$|^(?i)[0-9a-f]{64}$`)
	macRe    = regexp.MustCompile(`^(?i)[0-9a-f]{2}([:-])[0-9a-f]{2}(?:[:-][0-9a-f]{2}){4}$`)
	ethRe    = regexp.MustCompile(`^0[xX][0-9a-fA-F]{40}$`)
	bech32Re = regexp.MustCompile(`^(bc1|tb1)[02-9ac-hj-np-z]{11,71}$`)
	b58Re    = regexp.MustCompile(`^[13mn2][1-9A-HJ-NP-Za-km-z]{25,34}$`)
)

// detectMore finds the kinds that look like nothing else: a file hash, a
// crypto address, a MAC address.
func detectMore(s string) (Kind, string, bool) {
	switch {
	case macRe.MatchString(s):
		return KindMAC, strings.ToUpper(strings.ReplaceAll(s, "-", ":")), true
	case hashRe.MatchString(s):
		return KindHash, strings.ToLower(s), true
	case ethRe.MatchString(s):
		return KindCrypto, "0x" + s[2:], true
	case bech32Re.MatchString(strings.ToLower(s)) && (s == strings.ToLower(s) || s == strings.ToUpper(s)):
		return KindCrypto, strings.ToLower(s), true
	case b58Re.MatchString(s) && base58Check(s):
		return KindCrypto, s, true
	}
	return KindUnknown, "", false
}

const b58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// base58Check decodes a Bitcoin address and checks its checksum, so a
// user name that only looks like one is not taken for one.
func base58Check(s string) bool {
	n := new(big.Int)
	for _, c := range s {
		i := strings.IndexRune(b58, c)
		if i < 0 {
			return false
		}
		n.Mul(n, big.NewInt(58))
		n.Add(n, big.NewInt(int64(i)))
	}
	b := n.Bytes()
	for _, c := range s { // leading '1's are zero bytes
		if c != '1' {
			break
		}
		b = append([]byte{0}, b...)
	}
	if len(b) != 25 {
		return false
	}
	h := sha256.Sum256(b[:21])
	h = sha256.Sum256(h[:])
	return string(h[:4]) == string(b[21:])
}

// cryptoSection says what an address is, offline.
func cryptoSection(a string) Section {
	sec := Section{Title: "The address", Source: "offline, from the address's own format (no lookup on the internet)"}
	add := func(f string, x ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, x...)) }
	switch {
	case strings.HasPrefix(a, "0x"):
		add("Network: Ethereum (or another network with the same addresses: BNB Smart Chain, Polygon, Arbitrum…)")
		switch body := a[2:]; {
		case body == strings.ToLower(body) || body == strings.ToUpper(body):
			add("Checksum: none (all one case), so a typo cannot be told")
		case eip55(body) == body:
			add("Checksum (EIP-55): right")
		default:
			add("Checksum (EIP-55): WRONG: a typo, or not a real address")
		}
	case strings.HasPrefix(a, "bc1p"):
		add("Network: Bitcoin; type: Taproot (bc1p…)")
	case strings.HasPrefix(a, "bc1"):
		add("Network: Bitcoin; type: SegWit (bc1q…)")
	case strings.HasPrefix(a, "tb1"):
		add("Network: Bitcoin testnet (test coins, no value)")
	case a[0] == '1':
		add("Network: Bitcoin; type: legacy (P2PKH); checksum right")
	case a[0] == '3':
		add("Network: Bitcoin; type: script (P2SH, often a multi-signature or SegWit wallet); checksum right")
	default:
		add("Network: Bitcoin testnet (test coins, no value); checksum right")
	}
	add("The balance and transactions are public on the network (for Bitcoin they are below; for others open an explorer). Who owns an address is not on the network")
	return sec
}

// eip55 is the address with Ethereum's mixed-case checksum.
func eip55(body string) string {
	low := strings.ToLower(body)
	h := sha3.NewLegacyKeccak256()
	h.Write([]byte(low))
	sum := hex.EncodeToString(h.Sum(nil))
	out := []byte(low)
	for i, c := range out {
		if c >= 'a' && c <= 'f' && sum[i] >= '8' {
			out[i] = c - 32
		}
	}
	return string(out)
}

// macSection says what a MAC address itself tells, offline.
func macSection(m string) Section {
	sec := Section{Title: "The MAC address", Source: "offline, from the address's bits (the maker is looked up on the site below)"}
	b, err := hex.DecodeString(strings.ReplaceAll(m, ":", ""))
	if err != nil || len(b) != 6 {
		sec.Err = "not a MAC address"
		return sec
	}
	add := func(f string, x ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, x...)) }
	add("Maker's prefix (OUI): %s", m[:8])
	if b[0]&1 == 1 {
		add("Group (multicast) address: it is not one device's")
	}
	if b[0]&2 == 2 {
		add("Locally administered: set by software, not by the maker; phones and laptops make up such random addresses for each Wi-Fi network, so it names no maker and may change")
	} else {
		add("Universally administered: given by the maker of the network card")
	}
	return sec
}

// HashFile reads r and gives the report of a file: size, type and its
// hashes, which the malware databases are searched by (the file itself is
// sent nowhere).
func HashFile(name string, r io.Reader) (*Report, string, error) {
	s256, s1, m5 := sha256.New(), sha1.New(), md5.New()
	head := make([]byte, 512)
	n, _ := io.ReadFull(r, head)
	head = head[:n]
	w := io.MultiWriter(s256, s1, m5)
	w.Write(head)
	size, err := io.Copy(w, r)
	if err != nil {
		return nil, "", err
	}
	size += int64(n)
	sum := hex.EncodeToString(s256.Sum(nil))
	sec := Section{Title: "The file", Source: "read on this computer; only the hash goes into the links below"}
	sec.Lines = []string{
		fmt.Sprintf("Name: %s", name),
		fmt.Sprintf("Size: %d bytes", size),
		fmt.Sprintf("Type by its first bytes: %s", http.DetectContentType(head)),
		"SHA-256: " + sum,
		"SHA-1: " + hex.EncodeToString(s1.Sum(nil)),
		"MD5: " + hex.EncodeToString(m5.Sum(nil)),
	}
	return &Report{Kind: KindFile, Target: name, Sections: []Section{sec}}, sum, nil
}

// site is a web site with a page per target of some kinds; link may be
// nil (only its home page is known for sure).
func site(id, name, what, home string, kinds []Kind, link func(string) string) Tool {
	t := Tool{ID: id, Name: name, Kinds: kinds, What: what, URL: home}
	if link != nil {
		t.link = func(k Kind, s string) string {
			for _, tk := range kinds {
				if tk == k {
					return link(s)
				}
			}
			return ""
		}
	}
	return t
}

func esc(s string) string { return url.PathEscape(s) }

// moreSites are the sites added for IPs, domains, e-mail, user names,
// files and hashes, crypto and MAC addresses. A page per target only where
// its address form was checked (2026-12-13); else the home page.
var moreSites = []Tool{
	site("virustotal", "VirusTotal", "what 70 antivirus engines and URL scanners say about a domain, an IP or a file (by its hash: the file is not uploaded)", "https://www.virustotal.com",
		[]Kind{KindDomain, KindIP, KindHash, KindFile, KindURL}, nil),
	site("greynoise", "GreyNoise", "whether an IP scans the internet (background noise) or is a known service", "https://viz.greynoise.io",
		[]Kind{KindIP}, func(s string) string { return "https://viz.greynoise.io/ips/" + esc(s) }),
	site("ipinfo", "IPinfo", "where an IP is, its network (ASN) and company, and whether it is a VPN, proxy or hosting", "https://ipinfo.io",
		[]Kind{KindIP}, func(s string) string { return "https://ipinfo.io/" + esc(s) }),
	site("abuseipdb", "AbuseIPDB", "reports of attacks and spam from an IP (type it there)", "https://www.abuseipdb.com", []Kind{KindIP}, nil),
	site("urlscan", "urlscan.io", "scans of the domain's pages: what they load, where they send data, screenshots; a link can be submitted for a scan there (check the scan's visibility first: others can see public scans)", "https://urlscan.io",
		[]Kind{KindDomain, KindURL}, func(s string) string {
			if strings.Contains(s, "://") {
				return "" // a link is submitted on the home page
			}
			return "https://urlscan.io/domain/" + esc(s)
		}),
	site("wayback", "Wayback Machine", "the domain's pages as they were in the past (Internet Archive)", "https://web.archive.org",
		[]Kind{KindDomain, KindURL}, func(s string) string {
			if strings.Contains(s, "://") {
				return "https://web.archive.org/web/*/" + s
			}
			return "https://web.archive.org/web/*/" + s + "*"
		}),
	site("crtsh", "crt.sh", "all certificates issued for the domain and its subdomains", "https://crt.sh",
		[]Kind{KindDomain}, CrtShURL),
	site("safebrowsing", "Google Safe Browsing", "whether Google marks the site as dangerous (phishing, malware)", "https://transparencyreport.google.com/safe-browsing/search",
		[]Kind{KindDomain, KindURL}, func(s string) string {
			return "https://transparencyreport.google.com/safe-browsing/search?url=" + url.QueryEscape(s)
		}),
	site("securitytrails", "SecurityTrails", "the history of the domain's DNS records (type it there)", "https://securitytrails.com", []Kind{KindDomain}, nil),
	site("hibp", "Have I Been Pwned", "in which known data breaches an e-mail address was (type it there)", "https://haveibeenpwned.com", []Kind{KindEmail}, nil),
	site("telegram", "Telegram (t.me)", "the public page of a Telegram user, channel or group with this name: its title, description and, for a channel, the latest posts; a name nobody has gets a plain \"Contact\" page", "https://t.me",
		[]Kind{KindUsername}, func(s string) string {
			if !telegramRe.MatchString(s) {
				return "" // Telegram's names: 5-32 letters, digits and _
			}
			return "https://t.me/" + s
		}),
	profile("instagram", "Instagram", `^[A-Za-z0-9._]{1,30}$`, "https://www.instagram.com/%s/"),
	profile("facebook", "Facebook", `^[A-Za-z0-9.]{5,50}$`, "https://www.facebook.com/%s"),
	profile("vk", "VK", `^[A-Za-z0-9_.]{2,32}$`, "https://vk.com/%s"),
	profile("tiktok", "TikTok", `^[A-Za-z0-9_.]{2,24}$`, "https://www.tiktok.com/@%s"),
	profile("x", "X (Twitter)", `^[A-Za-z0-9_]{1,15}$`, "https://x.com/%s"),
	profile("linkedin", "LinkedIn", `^[A-Za-z0-9-]{3,100}$`, "https://www.linkedin.com/in/%s"),
	profile("snapchat", "Snapchat", `^[A-Za-z][A-Za-z0-9._-]{1,13}[A-Za-z0-9]$`, "https://www.snapchat.com/add/%s"),
	site("ripestat", "RIPEstat", "the AS's routing history, neighbours, address blocks and registry records", "https://stat.ripe.net",
		[]Kind{KindASN}, func(s string) string { return "https://stat.ripe.net/resource/" + esc(s) }),
	site("bgptools", "bgp.tools", "the AS's peers, upstreams and the blocks it announces, live", "https://bgp.tools",
		[]Kind{KindASN}, func(s string) string { return "https://bgp.tools/as/" + esc(strings.TrimPrefix(s, "AS")) }),
	site("peeringdb", "PeeringDB", "where the network connects (exchanges, data centres) and how to reach its operators", "https://www.peeringdb.com",
		[]Kind{KindASN}, func(s string) string { return "https://www.peeringdb.com/asn/" + esc(strings.TrimPrefix(s, "AS")) }),
	site("egrul", "ЕГРЮЛ (ФНС)", "the official extract of the company register by ИНН or ОГРН: name, address, director, founders, status (type the number on the page)", "https://egrul.nalog.ru", []Kind{KindOrg}, nil),
	site("pbnalog", "Прозрачный бизнес (ФНС)", "the tax service's summary of a company: register data, tax debts, staff count, links to other companies (type the number on the page)", "https://pb.nalog.ru", []Kind{KindOrg}, nil),
	site("whatsmyname", "WhatsMyName", "accounts with a user name on 600+ sites, in the browser", "https://whatsmyname.app",
		[]Kind{KindUsername}, func(s string) string { return "https://whatsmyname.app/?q=" + url.QueryEscape(s) }),
	site("hybrid", "Hybrid Analysis", "reports of a file run in a sandbox, by its hash", "https://www.hybrid-analysis.com",
		[]Kind{KindHash, KindFile}, func(s string) string { return "https://www.hybrid-analysis.com/search?query=" + url.QueryEscape(s) }),
	site("malwarebazaar", "MalwareBazaar", "known malware samples (search by the hash there)", "https://bazaar.abuse.ch", []Kind{KindHash, KindFile}, nil),
	site("btcexplorer", "Blockchain.com Explorer", "a Bitcoin address's balance and transactions", "https://www.blockchain.com/explorer",
		[]Kind{KindCrypto}, func(s string) string {
			if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "tb1") {
				return ""
			}
			return "https://www.blockchain.com/explorer/addresses/btc/" + esc(s)
		}),
	site("etherscan", "Etherscan", "an Ethereum address's balance, transactions and tokens", "https://etherscan.io",
		[]Kind{KindCrypto}, func(s string) string {
			if !strings.HasPrefix(s, "0x") {
				return ""
			}
			return "https://etherscan.io/address/" + esc(s)
		}),
	site("maclookup", "MAC Lookup", "the maker of the network card by the address's first half", "https://maclookup.app",
		[]Kind{KindMAC}, func(s string) string { return "https://maclookup.app/search/result?mac=" + url.QueryEscape(s) }),
}

// virusTotalLink is VirusTotal's page for a target (its address forms
// are documented: /gui/domain, /gui/ip-address, /gui/file).
func virusTotalLink(k Kind, s string) string {
	switch k {
	case KindDomain:
		return "https://www.virustotal.com/gui/domain/" + esc(s)
	case KindIP:
		return "https://www.virustotal.com/gui/ip-address/" + esc(s)
	case KindHash, KindFile:
		return "https://www.virustotal.com/gui/file/" + esc(s)
	}
	return ""
}

var telegramRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,30}[A-Za-z0-9]$`)

// profile is a social network's public profile page by user name, offered
// only when the name fits the network's rules. A page that opens proves
// little: many networks show a sign-in page or "not found" in the same
// place.
func profile(id, name, rule, page string) Tool {
	re := regexp.MustCompile(rule)
	return site(id, name, "the public profile with this user name, if there is one (the network may ask to sign in first)", "https://"+strings.SplitN(strings.TrimPrefix(page, "https://"), "/", 2)[0],
		[]Kind{KindUsername}, func(s string) string {
			if !re.MatchString(s) {
				return ""
			}
			return fmt.Sprintf(page, s)
		})
}
