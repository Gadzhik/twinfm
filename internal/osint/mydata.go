package osint

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// PwnedBase is Have I Been Pwned's password range service (no key);
// tests replace it.
var PwnedBase = "https://api.pwnedpasswords.com"

// PwnedCount says how many times a password is in the known leaks. Only
// the first 5 of the 40 hex digits of its SHA-1 leave this computer (the
// service's "k-anonymity" range search): the service answers with every
// hash that starts so, and the match is made here. The password itself
// is never sent, and the answer is padded so its size tells nothing.
func PwnedCount(ctx context.Context, password string) (int, error) {
	sum := sha1.Sum([]byte(password))
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	req, err := http.NewRequestWithContext(ctx, "GET", PwnedBase+"/range/"+h[:5], nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Add-Padding", "true")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("api.pwnedpasswords.com: %s", resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		suffix, count, ok := strings.Cut(strings.TrimSpace(sc.Text()), ":")
		if ok && strings.EqualFold(suffix, h[5:]) {
			n, _ := strconv.Atoi(count)
			return n, nil // a padding line has the count 0
		}
	}
	return 0, sc.Err()
}

// SelfLink is a page where a person checks or removes their own data.
type SelfLink struct{ Name, What, URL string }

// SelfLinks are the pages for one's own e-mail address, number and name.
var SelfLinks = []SelfLink{
	{"Have I Been Pwned", "in which leaks your e-mail address is (and the alert when it turns up in a new one)", "https://haveibeenpwned.com"},
	{"Google: Results about you", "find search results with your number, address or e-mail and ask Google to remove them", "https://myactivity.google.com/results-about-you"},
	{"Truecaller: unlist", "remove your number from Truecaller's search (it cannot be undone; the name it shows can also be changed in the app)", "https://www.truecaller.com/unlisting"},
	{"Sync.ME: opt out", "remove your number from Sync.ME's caller ID", "https://sync.me/optout"},
	{"Getcontact: privacy profile", "Getcontact's page for managing your number's privacy profile (removing it from its search)", "https://www.getcontact.com/en/manage"},
	{"Telegram: who sees your number", "in the app: Settings > Privacy and Security > Phone Number; by default only your contacts see it", "https://telegram.org/faq#q-who-can-see-my-phone-number"},
}
