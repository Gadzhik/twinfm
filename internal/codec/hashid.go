package codec

import (
	"fmt"
	"regexp"
	"strings"
)

// HashTexts are the words of the hash report, for the translations.
var HashTexts = []string{
	"Could be:",
	"hashcat -m %s",
	"not in hashcat",
	"the usual Linux password hash today (Arch, Debian, Fedora)",
	"Windows password (NT hash): no salt, quick to crack",
	"no salt: look it up in a cracked-hash database first",
	"slow on purpose: strong if the password is",
	"Not a hash shape known here.",
	"LM (one half)", "LM (both halves)", "MySQL 4.1+ (without the *)",
	"40020 (7900 in older hashcat)", "40022 (10000 in older hashcat)",
}

type hashShape struct {
	re    *regexp.Regexp
	names []hashName
}

type hashName struct {
	name    string
	hashcat string // the -m mode in hashcat's current list; "": none
	note    string
}

var hexOnly = regexp.MustCompile(`^[0-9a-fA-F]+$`)

var shapes = []hashShape{
	{regexp.MustCompile(`^\$2[abxy]\$\d{2}\$[./A-Za-z0-9]{53}$`), []hashName{{"bcrypt", "3200", "slow on purpose: strong if the password is"}}},
	{regexp.MustCompile(`^\$y\$[./A-Za-z0-9]+\$[./A-Za-z0-9]*\$[./A-Za-z0-9]{43}$`), []hashName{{"yescrypt", "36100", "the usual Linux password hash today (Arch, Debian, Fedora)"}}},
	{regexp.MustCompile(`^\$6\$(rounds=\d+\$)?[./A-Za-z0-9]{1,16}\$[./A-Za-z0-9]{86}$`), []hashName{{"sha512crypt (Linux)", "1800", ""}}},
	{regexp.MustCompile(`^\$5\$(rounds=\d+\$)?[./A-Za-z0-9]{1,16}\$[./A-Za-z0-9]{43}$`), []hashName{{"sha256crypt (Linux)", "7400", ""}}},
	{regexp.MustCompile(`^\$1\$[./A-Za-z0-9]{1,8}\$[./A-Za-z0-9]{22}$`), []hashName{{"md5crypt", "500", ""}}},
	{regexp.MustCompile(`^\$apr1\$[./A-Za-z0-9]{1,8}\$[./A-Za-z0-9]{22}$`), []hashName{{"Apache apr1 (htpasswd)", "1600", ""}}},
	{regexp.MustCompile(`^\$argon2(id|i|d)\$v=\d+\$m=\d+,t=\d+,p=\d+\$[A-Za-z0-9+/]+\$[A-Za-z0-9+/]+$`), []hashName{{"Argon2", "34000", "slow on purpose: strong if the password is"}}},
	{regexp.MustCompile(`^\$P\$[./A-Za-z0-9]{31}$`), []hashName{{"phpass (WordPress)", "400", ""}}},
	{regexp.MustCompile(`^\$H\$[./A-Za-z0-9]{31}$`), []hashName{{"phpass (phpBB)", "400", ""}}},
	{regexp.MustCompile(`^\$S\$[./A-Za-z0-9]{52}$`), []hashName{{"Drupal 7", "40020 (7900 in older hashcat)", ""}}},
	{regexp.MustCompile(`^pbkdf2_sha256\$\d+\$[^$]+\$[A-Za-z0-9+/=]+$`), []hashName{{"Django (PBKDF2-SHA256)", "40022 (10000 in older hashcat)", ""}}},
	{regexp.MustCompile(`^\$krb5tgs\$23\$`), []hashName{{"Kerberos 5 TGS-REP (Kerberoasting)", "13100", ""}}},
	{regexp.MustCompile(`^\$krb5asrep\$23\$`), []hashName{{"Kerberos 5 AS-REP (AS-REP roasting)", "18200", ""}}},
	{regexp.MustCompile(`^\$BLAKE2\$[0-9a-f]{128}$`), []hashName{{"BLAKE2b-512", "600", ""}}},
	{regexp.MustCompile(`^\*[0-9A-Fa-f]{40}$`), []hashName{{"MySQL 4.1+", "300", ""}}},
	{regexp.MustCompile(`^[^:]+::[^:]*:[0-9A-Fa-f]{16}:[0-9A-Fa-f]{32}:[0-9A-Fa-f]+$`), []hashName{{"NetNTLMv2", "5600", ""}}},
}

var byLength = map[int][]hashName{
	8:   {{"CRC32", "11500", ""}},
	16:  {{"LM (one half)", "3000", ""}, {"MySQL 3.23", "200", ""}},
	32:  {{"MD5", "0", "no salt: look it up in a cracked-hash database first"}, {"NTLM", "1000", "Windows password (NT hash): no salt, quick to crack"}, {"MD4", "900", ""}, {"LM (both halves)", "3000", ""}},
	40:  {{"SHA-1", "100", "no salt: look it up in a cracked-hash database first"}, {"RIPEMD-160", "6000", ""}, {"MySQL 4.1+ (without the *)", "300", ""}},
	56:  {{"SHA-224", "1300", ""}},
	64:  {{"SHA-256", "1400", "no salt: look it up in a cracked-hash database first"}, {"SHA3-256", "17400", ""}, {"Keccak-256", "17800", ""}},
	96:  {{"SHA-384", "10800", ""}},
	128: {{"SHA-512", "1700", ""}, {"SHA3-512", "17600", ""}, {"Whirlpool", "6100", ""}, {"BLAKE2b-512", "600", ""}},
}

// IdentifyHash names what a hash may be, most likely first.
func IdentifyHash(s string) []hashName {
	s = strings.TrimSpace(s)
	for _, sh := range shapes {
		if sh.re.MatchString(s) {
			return sh.names
		}
	}
	if hexOnly.MatchString(s) {
		return byLength[len(s)]
	}
	return nil
}

// HashText is the report of IdentifyHash.
func HashText(in []byte, tr func(string) string) (string, error) {
	s := strings.TrimSpace(string(in))
	if s == "" {
		return "", errEmpty
	}
	ns := IdentifyHash(s)
	if len(ns) == 0 {
		return tr("Not a hash shape known here."), nil
	}
	var b strings.Builder
	b.WriteString(tr("Could be:") + "\n")
	for _, n := range ns {
		hc := tr("not in hashcat")
		if n.hashcat != "" {
			hc = fmt.Sprintf(tr("hashcat -m %s"), tr(n.hashcat))
		}
		fmt.Fprintf(&b, "• %s — %s", tr(n.name), hc)
		if n.note != "" {
			b.WriteString(" — " + tr(n.note))
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}
