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
type SelfLink struct {
	Name, What, URL string
	Social          bool // a social network's or a messenger's privacy setting
}

// SelfLinks are the pages for one's own e-mail address, number and name.
var SelfLinks = []SelfLink{
	{"Have I Been Pwned", "in which leaks your e-mail address is (and the alert when it turns up in a new one)", "https://haveibeenpwned.com", false},
	{"Google: Results about you", "find search results with your number, address or e-mail and ask Google to remove them", "https://myactivity.google.com/results-about-you", false},
	{"Truecaller: unlist", "remove your number from Truecaller's search (it cannot be undone; the name it shows can also be changed in the app)", "https://www.truecaller.com/unlisting", false},
	{"Sync.ME: opt out", "remove your number from Sync.ME's caller ID", "https://sync.me/optout", false},
	{"Getcontact: privacy profile", "Getcontact's page for managing your number's privacy profile (removing it from its search)", "https://www.getcontact.com/en/manage", false},
	{"Google account: Privacy Checkup", "what your Google account shows to others and keeps", "https://myaccount.google.com/privacycheckup", false},
	// the steps are those of each service's own help page (2026-12)
	{"Telegram", "Settings > Privacy and Security > Phone Number: who sees your number and who can find you by it; by default only your contacts see it", "https://telegram.org/faq#q-who-can-see-my-phone-number", true},
	{"WhatsApp", "Settings > Privacy: who sees your last seen and online, profile photo, About and status, and who can add you to groups (Everyone, My contacts, My contacts except…, Nobody); Privacy checkup is there too", "https://faq.whatsapp.com/3307102709559968", true},
	{"Instagram", "Settings > Account privacy > Private account: only the followers you approve see your posts and your followers (a business account cannot be private)", "https://help.instagram.com/448523408565555", true},
	{"Facebook", "Privacy Checkup > How people can find you on Facebook: who can look you up by your phone number or e-mail address, and who can send you friend requests", "https://www.facebook.com/help/443357099140264", true},
	{"VK", "Settings > Privacy > Contacting me: \"Who can find my profile when contacts are imported\" (by your number): Nobody (the page needs signing in)", "https://vk.com/settings?act=privacy", true},
	{"TikTok", "Profile > Menu > Settings and privacy > Privacy: private account; your nickname, user name and photo stay visible to anyone", "https://support.tiktok.com/en/account-and-privacy/account-privacy-settings", true},
	{"X (Twitter)", "Settings and privacy > Privacy and safety > Discoverability and contacts: two settings, for being found by e-mail and by phone", "https://help.x.com/en/safety-and-security/email-and-phone-discoverability-settings", true},
	{"Tinder", "Settings > Enable Discovery off: new people no longer see your profile; your matches and chats stay", "https://www.help.tinder.com/hc/en-us/articles/29635636556045-Hide-your-Tinder-profile", true},
	{"Snapchat", "Snap Map > settings > Ghost Mode: others no longer see your location (Snapchat itself still gets it if the phone allows it)", "https://help.snapchat.com/hc/en-us/articles/7012322854932-How-do-I-turn-on-Ghost-Mode", true},
	{"LinkedIn", "Me > Settings & Privacy > Visibility: who can find you by your e-mail address and by your phone number (Nobody), and whether you are shown off LinkedIn", "https://www.linkedin.com/help/linkedin/answer/a548106", true},
	{"Viber", "More > Settings > Privacy: your online status and \"seen\" (off for you means you do not see others' either)", "https://help.viber.com/hc/en-us/articles/9046626798237-Protecting-your-privacy-on-Viber", true},
}
