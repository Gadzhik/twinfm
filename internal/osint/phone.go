package osint

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/nyaruka/phonenumbers"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// DefaultRegion is the country a number without "+" is read in (ISO code,
// "RU", "US"); the interface sets it from the system's region.
var DefaultRegion = ""

var phoneRe = regexp.MustCompile(`^\+?[0-9][0-9 ()./-]*[0-9]$`)

// isPhone tells a typed phone number: "+7 916 123-45-67", "89161234567",
// "(202) 555-0123". Seven to fifteen digits; "@1234567" stays a user name.
func isPhone(s string) (string, bool) {
	if !phoneRe.MatchString(s) && !(strings.HasPrefix(s, "(") && phoneRe.MatchString(strings.TrimPrefix(s, "("))) {
		return "", false
	}
	var b strings.Builder
	if strings.HasPrefix(s, "+") {
		b.WriteByte('+')
	}
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
			n++
		}
	}
	if n < 7 || n > 15 {
		return "", false
	}
	return b.String(), true
}

// parsePhone reads a number in DefaultRegion unless it starts with "+".
func parsePhone(s string) (*phonenumbers.PhoneNumber, error) {
	region := strings.ToUpper(DefaultRegion)
	if strings.HasPrefix(s, "+") {
		region = ""
	}
	n, err := phonenumbers.Parse(s, region)
	if err != nil {
		if region == "" {
			return nil, fmt.Errorf("the country is not known: type the number with its country code (+7…, +1…)")
		}
		return nil, err
	}
	return n, nil
}

// E164 is a number as +79161234567, "" if it cannot be read.
func E164(s string) string {
	n, err := parsePhone(s)
	if err != nil {
		return ""
	}
	return phonenumbers.Format(n, phonenumbers.E164)
}

var phoneTypes = map[phonenumbers.PhoneNumberType]string{
	phonenumbers.FIXED_LINE:           "landline",
	phonenumbers.MOBILE:               "mobile",
	phonenumbers.FIXED_LINE_OR_MOBILE: "landline or mobile",
	phonenumbers.TOLL_FREE:            "toll-free",
	phonenumbers.PREMIUM_RATE:         "premium rate (paid calls)",
	phonenumbers.SHARED_COST:          "shared cost",
	phonenumbers.VOIP:                 "internet telephony (VoIP)",
	phonenumbers.PERSONAL_NUMBER:      "personal number (forwarded)",
	phonenumbers.PAGER:                "pager",
	phonenumbers.UAN:                  "company number (UAN)",
	phonenumbers.VOICEMAIL:            "voicemail",
}

// phoneSection is what the number itself says, read offline from
// Google's libphonenumber data: nothing is sent anywhere.
func phoneSection(s string) Section {
	sec := Section{Title: "The number", Source: "offline, from the numbering plans in Google's libphonenumber (no lookup on the internet)"}
	n, err := parsePhone(s)
	if err != nil {
		sec.Err = err.Error()
		return sec
	}
	add := func(f string, a ...any) { sec.Lines = append(sec.Lines, fmt.Sprintf(f, a...)) }
	if !strings.HasPrefix(s, "+") {
		add("Typed without a country code, so read as a number of %s (the system's region); if it is from another country, type it with + and its code", strings.ToUpper(DefaultRegion))
	}
	add("International: %s (E.164: %s)", phonenumbers.Format(n, phonenumbers.INTERNATIONAL), phonenumbers.Format(n, phonenumbers.E164))
	add("National: %s", phonenumbers.Format(n, phonenumbers.NATIONAL))
	if !phonenumbers.IsValidNumber(n) {
		add("Not a valid number in its country's numbering plan (unassigned range, wrong length or a typo)")
		return sec
	}
	region := phonenumbers.GetRegionCodeForNumber(n)
	where, _ := phonenumbers.GetGeocodingForNumber(n, "en")
	if region != "" {
		if r, err := language.ParseRegion(region); err == nil && display.English.Regions().Name(r) == where {
			where = "" // a mobile range has the country, not an area
		}
	}
	switch {
	case where != "" && region != "":
		add("Country: %s; area: %s", region, where)
	case region != "":
		add("Country: %s", region)
	}
	t := phoneTypes[phonenumbers.GetNumberType(n)]
	if t == "" {
		t = "unknown"
	}
	add("Type: %s", t)
	if c, _ := phonenumbers.GetCarrierForNumber(n, "en"); c != "" {
		add("Carrier the range was given to: %s (the number may have moved to another carrier since)", c)
	}
	if tz, _ := phonenumbers.GetTimezonesForNumber(n); len(tz) > 0 && len(tz) <= 4 {
		add("Time zone: %s", strings.Join(tz, ", "))
	}
	return sec
}

// PhoneLink is a site's page about the number, "" when the site does not
// cover its country.
func PhoneLink(id, s string) string {
	n, err := parsePhone(s)
	if err != nil {
		return ""
	}
	e := phonenumbers.Format(n, phonenumbers.E164)
	digits := strings.TrimPrefix(e, "+")
	national := phonenumbers.GetNationalSignificantNumber(n)
	region := phonenumbers.GetRegionCodeForNumber(n)
	cc := n.GetCountryCode()
	switch id {
	case "zvonili":
		if cc == 7 || cc == 375 || cc == 380 {
			return "https://zvonili.com/phone/" + e
		}
	case "ktozvonil":
		if cc == 7 {
			return "https://ktozvonil.net/nomer/" + digits
		}
	case "whocallsme":
		if cc == 1 {
			return "https://whocallsme.com/Phone-Number.aspx/" + national
		}
	case "syncme":
		return "https://sync.me/search/?number=" + digits
	case "truecaller":
		if region != "" {
			return "https://www.truecaller.com/search/" + strings.ToLower(region) + "/" + national
		}
	case "spamcalls":
		return "https://spamcalls.net/en/num/" + digits
	case "phonesearch":
		q := fmt.Sprintf(`"%s" OR "%s" OR "%s"`, e, phonenumbers.Format(n, phonenumbers.INTERNATIONAL), phonenumbers.Format(n, phonenumbers.NATIONAL))
		return "https://duckduckgo.com/?q=" + url.QueryEscape(q)
	}
	return ""
}
