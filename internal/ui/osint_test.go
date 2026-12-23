package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"twinfm/internal/pics"

	"twinfm/internal/ai"
	"twinfm/internal/ai/aitest"
	"twinfm/internal/config"
	"twinfm/internal/osint"
	"twinfm/internal/pics/picstest"
	"twinfm/internal/vfs"
)

func osintOf(a *App) *osintView {
	for _, p := range a.panels {
		if p.doc != nil {
			if v, ok := p.doc.owner.(*osintView); ok {
				return v
			}
		}
	}
	return nil
}

func askOf(a *App) *askView {
	for _, p := range a.panels {
		if p.doc != nil {
			if v, ok := p.doc.owner.(*askView); ok {
				return v
			}
		}
	}
	return nil
}

// Alt+Shift+N on a photo: its date, camera and place, read here; the
// position's links; the AI gets the OSINT instruction, the tools and the
// picture.
func TestOSINTPhoto(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "trip.jpg"), picstest.JPEG(nil, picstest.Photo{Make: "Apple", Model: "iPhone 15",
		Taken: time.Date(2025, 7, 14, 18, 5, 0, 0, time.Local), Lat: 43.5855, Lon: 39.7231, GPS: true}))
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "trip.jpg")
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		for _, want := range []string{"Camera: Apple iPhone 15", "Taken: 2025-07-14 18:05:00", "Sochi"} {
			if !strings.Contains(v.text, want) {
				t.Errorf("lacks %q:\n%s", want, v.text)
			}
		}
		if v.kind != osint.KindPhoto || len(v.tools.Objects) < 6 {
			t.Errorf("kind %s, %d tool rows", v.kind, len(v.tools.Objects))
		}
		v.askAI()
	})
	var ask *askView
	waitFor(t, func() bool { ask = askOf(a); return ask != nil })
	uiDoWait(func() {
		if ask.system != osintPromptFor(osint.KindPhoto) || len(ask.images) != 1 || ask.kind != "osint-vision" {
			t.Errorf("system set %v, %d images, %s", ask.system == osintPromptFor(osint.KindPhoto), len(ask.images), ask.kind)
		}
		for _, want := range []string{"Sochi", "ExifTool", "SunCalc", "Overpass", "Today's date: "} {
			if !strings.Contains(ask.context, want) {
				t.Errorf("material lacks %q", want)
			}
		}
		if !strings.Contains(ask.what, tr(", with the place where the photo was taken")) {
			t.Errorf("consent: %q", ask.what)
		}
		ask.frame.Close()
	})
}

// A typed IP address is looked up; a failing service says so and the
// others are shown.
func TestOSINTLookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ip/") {
			w.Write([]byte(`{"name":"TEST-NET","country":"NL"}`))
			return
		}
		http.Error(w, "down", 503)
	}))
	defer srv.Close()
	oldR, oldI, oldS := osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase
	defer func() { osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = oldR, oldI, oldS }()
	osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = srv.URL, srv.URL, srv.URL
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.input.SetText("192.0.2.7")
		v.lookup()
	})
	// the services answer one by one: the failing one may come last
	waitFor(t, func() bool {
		var done bool
		uiDoWait(func() { done = strings.Contains(v.text, "TEST-NET") && strings.Contains(v.text, "no answer: ") })
		return done
	})
	uiDoWait(func() {
		if v.kind != osint.KindIP {
			t.Errorf("%s\n%s", v.kind, v.text)
		}
		v.input.SetText("two words")
		v.lookup()
		if v.status.Text == "" {
			t.Error("no word for a target that is none")
		}
		v.frame.Close()
	})
}

// Ctrl+N: the model chooses a tool, TwinFM asks, then runs it without a
// shell on the investigated target (the model's odd target is not used)
// and puts the output in the report.
func TestOSINTNextStep(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/echo as the program")
	}
	defer osint.ForTests(func(n string) (string, error) {
		if n == "sherlock" {
			return "/bin/echo", nil
		}
		return "", errors.New("no")
	}, true)()
	srv := aitest.NewLocal("")
	defer srv.Close()
	srv.Reply = func(aitest.Request) (string, string, int) {
		return `{"tool":"sherlock","target":"x; rm -rf ~","why":"find the accounts"}`, "", 0
	}
	a := duApp(t, t.TempDir())
	a.cfg.AIProvider, a.cfg.AILocalURL = "local", srv.API()
	defer func() { aiName = "Claude" }()
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.input.SetText("@some_dev")
		v.lookup()
		v.nextStep()
	})
	waitFor(t, func() bool { return v.pending != nil })
	if req := srv.Requests()[0]; !strings.Contains(req.Text(), "id sherlock") || !strings.Contains(fmt.Sprint(req.Body), "sherlock") {
		t.Errorf("the model was not told sherlock can run: %v", req.Body)
	}
	uiDoWait(func() { v.pending.Confirm() })
	waitFor(t, func() bool { return strings.Contains(v.text, "## Output: Sherlock (some_dev)") })
	uiDoWait(func() {
		if !strings.Contains(v.text, "--print-found --no-color some_dev") || strings.Contains(v.text, "rm -rf") {
			t.Errorf("report:\n%s", v.text)
		}
		v.frame.Close()
	})
}

func TestStepTarget(t *testing.T) {
	sh, _ := osint.ByID("sherlock")
	th, _ := osint.ByID("theharvester")
	ex, _ := osint.ByID("exiftool")
	for _, c := range []struct {
		tool       osint.Tool
		kind       osint.Kind
		model, out string
		ok         bool
	}{
		{th, osint.KindDomain, "dev.example.com", "dev.example.com", true}, // a subdomain it found
		{th, osint.KindDomain, "John Smith, Main St 5", "example.com", true},
		{sh, osint.KindDomain, "example.com", "", false}, // sherlock takes no domain
		{ex, osint.KindPhoto, "/etc/passwd", "/home/u/a.jpg", true},
	} {
		got, ok := stepTarget(c.tool, c.kind, "example.com", "/home/u/a.jpg", c.model)
		if got != c.out || ok != c.ok {
			t.Errorf("%s %q: %q %v", c.tool.ID, c.model, got, ok)
		}
	}
}

// The tools' descriptions are shown translated; the model's Overpass query
// is found in its answer.
func TestOSINTTextsAndOverpass(t *testing.T) {
	b, err := os.ReadFile("i18n/ru.json")
	if err != nil {
		t.Fatal(err)
	}
	ru := map[string]string{}
	json.Unmarshal(b, &ru)
	for _, tool := range osint.Tools {
		if ru[tool.What] == "" {
			t.Errorf("no Russian for %s: %q", tool.ID, tool.What)
		}
	}
	for answer, want := range map[string]string{
		"Найдём кафе:\n```overpass\n[out:json];\nnode[\"amenity\"=\"cafe\"](around:500,43.58,39.72);\nout;\n```\n": "[out:json];\nnode[\"amenity\"=\"cafe\"](around:500,43.58,39.72);\nout;",
		"```\nnwr[\"natural\"=\"peak\"](around:3000,43.5,39.7);\nout center;\n```":                                 "nwr[\"natural\"=\"peak\"](around:3000,43.5,39.7);\nout center;",
		"```bash\nexiftool -a photo.jpg\n```": "",
		"no code":                             "",
	} {
		if got := overpassQuery(answer); got != want {
			t.Errorf("%q: %q", answer, got)
		}
	}
}

// Asking about a user name nothing was searched for offers the search
// first; the AI then gets its output, and the material says plainly when
// there are no results.
func TestOSINTSearchFirst(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/echo as the program")
	}
	defer osint.ForTests(func(n string) (string, error) {
		if n == "sherlock" {
			return "/bin/echo", nil
		}
		return "", errors.New("no")
	}, true)()
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.input.SetText("@some_dev")
		v.lookup()
		if m := osintMaterialFor(v.text, v.kind, v.toolTarget(), false); !strings.Contains(m, "No tool has been run on this target yet") {
			t.Errorf("material:\n%s", m)
		}
		v.askAI()
	})
	waitFor(t, func() bool { return v.pending != nil })
	uiDoWait(func() { v.pending.Confirm() })
	var ask *askView
	waitFor(t, func() bool { ask = askOf(a); return ask != nil })
	uiDoWait(func() {
		if !strings.Contains(ask.context, "## Output: Sherlock (some_dev)") || strings.Contains(ask.context, "No tool has been run") {
			t.Errorf("material:\n%s", ask.context)
		}
		ask.frame.Close()
		v.frame.Close()
	})
}

// What an answer names that the material does not have is listed.
func TestNotInMaterial(t *testing.T) {
	material := "## Output: Sherlock (ivan)\n```\n[+] GitHub: https://github.com/ivan\n```\nTools: Google Lens (https://lens.google.com)\n"
	answer := "Найдено: https://github.com/ivan. Также есть https://vk.com/ivan и почта ivan@mail.ru, IP 203.0.113.5, ник @ivan_1990. Откройте https://lens.google.com/."
	got := strings.Join(notInMaterial(answer, material, "@ivan"), " | ")
	if got != "https://vk.com/ivan | ivan@mail.ru | 203.0.113.5 | @ivan_1990" {
		t.Errorf("got %q", got)
	}
	if n := notInMaterial("Запустите: docker run --rm "+osint.BoxImage+" yandex-images --image x.jpg; или docker run --rm "+osint.BoxImage+" maigret ivan", material, "@ivan"); len(n) != 1 || !strings.Contains(n[0], "yandex-images") {
		t.Errorf("made-up program: %v", n)
	}
	if n := notInMaterial("Sherlock нашёл https://github.com/ivan. Совет: https://yandex.ru/knowledge/", material, "@ivan"); len(n) != 0 {
		t.Errorf("found ones counted: %v", n)
	}
}

// Every dork's label is translated.
func TestDorkLabelsTranslated(t *testing.T) {
	b, _ := os.ReadFile("i18n/ru.json")
	ru := map[string]string{}
	json.Unmarshal(b, &ru)
	for _, k := range []osint.Kind{osint.KindDomain, osint.KindIP, osint.KindEmail, osint.KindUsername, osint.KindPhone, osint.KindHash, osint.KindCrypto} {
		tg := map[osint.Kind]string{osint.KindDomain: "example.com", osint.KindIP: "192.0.2.1", osint.KindEmail: "a@example.com", osint.KindUsername: "name", osint.KindPhone: "+79031234567", osint.KindHash: "d41d8cd98f00b204e9800998ecf8427e", osint.KindCrypto: "1A1zP1eP5QGefi2DMPTfTL5SLmv7DivfNa"}[k]
		ds := osint.Dorks(k, tg)
		if len(ds) == 0 {
			t.Errorf("no dorks for %s", k)
		}
		for _, d := range ds {
			if ru[d.Label] == "" {
				t.Errorf("no Russian for %q", d.Label)
			}
		}
	}
}

// "Visit the site" adds what the site itself shows, once.
func TestOSINTVisitSite(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "test-server")
		w.Write([]byte("<title>Shop</title>"))
	}))
	defer site.Close()
	defer osint.SiteForTests(func(d, scheme string) string { return site.URL })()
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.kind, v.target = osint.KindDomain, "shop.example"
		v.setReport("# shop.example (domain)\n")
		v.visitSite()
	})
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.text })
		return strings.Contains(s, "## Website") && strings.Contains(s, "Title: Shop") && strings.Contains(s, "Server: test-server")
	})
	uiDoWait(func() {
		n := strings.Count(v.text, "## Website")
		v.visitSite() // a second press adds nothing
		if n != 1 || strings.Count(v.text, "## Website") != 1 {
			t.Errorf("visited twice:\n%s", v.text)
		}
		v.frame.Close()
	})
}

// Tab in a view's entry goes to the other panel, as from a file list, not
// to a toolbar button; a toolbar or F-key button that has the focus still
// lets Escape and F10 through.
func TestTabFromViewEntry(t *testing.T) {
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.frame.focus()
		if a.win.Canvas().Focused() != v.input || !v.input.AcceptsTab() {
			t.Fatal("the entry does not take Tab")
		}
		p := a.activePanel()
		v.input.TypedKey(&fyne.KeyEvent{Name: fyne.KeyTab})
		if a.activePanel() == p {
			t.Error("Tab did not go to the other panel")
		}
		b := a.newKeyButton("x", nil, func() {})
		a.win.Canvas().Focus(b)
		v.frame.focus()
		b.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape}) // as if b had the focus
	})
	waitFor(t, func() bool { return osintOf(a) == nil })
}

// My data: a photo with GPS in a subfolder is found, one without is not;
// the clean copy has no place, the photo is unchanged, a second run does
// not write over the copy.
func TestMyDataPhotos(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "trip"), 0o755)
	gps := picstest.JPEG(nil, picstest.Photo{Make: "Apple", Model: "iPhone 15", Lat: 43.5855, Lon: 39.7231, GPS: true})
	put(t, filepath.Join(dir, "trip", "beach.jpg"), gps)
	put(t, filepath.Join(dir, "plain.jpg"), picstest.JPEG(nil, picstest.Photo{Make: "Apple", Model: "iPhone 15"}))
	a := duApp(t, dir)
	uiDoWait(func() { a.runAction("mydata") })
	var v *myDataView
	waitFor(t, func() bool {
		uiDoWait(func() {
			if f := a.panels[1].doc; f != nil {
				v, _ = f.owner.(*myDataView)
			}
		})
		return v != nil
	})
	uiDoWait(v.scanPhotos)
	waitFor(t, func() bool {
		var n int
		uiDoWait(func() { n = len(v.found) })
		return n == 1
	})
	uiDoWait(func() {
		if !strings.HasSuffix(v.found[0].path, "trip/beach.jpg") || !strings.Contains(strings.Join(v.found[0].what, " "), "place (GPS): 43.58550, 39.72310") {
			t.Errorf("%+v", v.found)
		}
		v.saveClean()
	})
	clean := filepath.Join(dir, "trip", "beach_clean.jpg")
	waitFor(t, func() bool { _, err := os.Stat(clean); return err == nil })
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.status.Text })
		return strings.Contains(s, "1 clean copies saved")
	})
	b, _ := os.ReadFile(clean)
	if e, err := pics.ReadExif(bytes.NewReader(b)); err == nil && (e.HasGPS || e.Make != "") {
		t.Errorf("the copy still has %+v", e)
	}
	if orig, _ := os.ReadFile(filepath.Join(dir, "trip", "beach.jpg")); !bytes.Equal(orig, gps) {
		t.Error("the photo was changed")
	}
	uiDoWait(v.saveClean)
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.status.Text })
		return strings.Contains(s, "1 already had one")
	})
	uiDoWait(func() { v.frame.Close() })
}

// Every page of My data has its Russian text.
func TestSelfLinksTranslated(t *testing.T) {
	b, _ := os.ReadFile("i18n/ru.json")
	ru := map[string]string{}
	json.Unmarshal(b, &ru)
	for _, l := range osint.SelfLinks {
		if ru[l.What] == "" || !strings.HasPrefix(l.URL, "https://") {
			t.Errorf("%s: %q", l.Name, l.What)
		}
	}
}

// An .eml under the cursor: its headers are read, not hashed.
func TestOSINTEml(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "offer.eml"), []byte("Received: from relay.example.org (relay.example.org [198.51.100.7]) by mx.example.net; Tue, 2 Dec 2025 10:00:05 +0000\r\n"+
		"From: Bank <alerts@bank.example>\r\nReply-To: x@other.example\r\nSubject: Hi\r\nDate: Tue, 2 Dec 2025 10:00:00 +0000\r\nMessage-ID: <1@bank.example>\r\n\r\nbody\r\n"))
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "offer.eml")
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.text })
		return strings.Contains(s, "replies go to another domain")
	})
	uiDoWait(func() {
		if v.kind != osint.KindHeaders || !strings.Contains(v.text, "File: offer.eml") || !strings.Contains(v.text, "198.51.100.7") {
			t.Errorf("%s\n%s", v.kind, v.text)
		}
		v.frame.Close()
	})
}

// Ctrl+S saves the report beside; opening the file takes it up again.
func TestOSINTSaveAndReopen(t *testing.T) {
	old := osint.DefaultRegion
	defer func() { osint.DefaultRegion = old }()
	osint.DefaultRegion = "RU"
	dir := t.TempDir()
	a := duApp(t, dir)
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.input.SetText("+7 903 123-45-67")
		v.lookup()
	})
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.status.Text })
		return s == ""
	})
	var text string
	uiDoWait(func() {
		text = v.text
		v.saveReport()
		v.saveReport() // the same minute: not written over
		v.frame.Close()
	})
	ms, _ := filepath.Glob(filepath.Join(dir, "osint-+79031234567-*.md"))
	if len(ms) != 1 {
		t.Fatalf("saved: %v", ms)
	}
	b, _ := os.ReadFile(ms[0])
	if !strings.HasPrefix(string(b), "<!-- twinfm-osint kind=phone target=%2B79031234567 ") {
		t.Errorf("%.120s", b)
	}
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() {
			a.refreshBoth()
			for _, e := range a.panels[0].tab().items {
				ok = ok || e.Name == filepath.Base(ms[0])
			}
		})
		return ok
	})
	cursorOn(t, a.panels[0], filepath.Base(ms[0]))
	uiDoWait(func() { a.runAction("osint") })
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() {
			ok = v.kind == osint.KindPhone && v.target == "+79031234567" && v.text == strings.TrimRight(text, "\n")
		})
		return ok
	})
	uiDoWait(func() { v.frame.Close() })
}

// The prompt keeps the bullets for the target's kind only, without marks.
func TestOSINTPromptFor(t *testing.T) {
	p := osintPromptFor(osint.KindPhone)
	if !strings.Contains(p, "- A phone number:") || strings.Contains(p, "E-mail headers") || strings.Contains(p, "- [") || !strings.Contains(p, "Limits:") {
		t.Error(p)
	}
	all := osintPromptFor("")
	for _, w := range []string{"- A phone number:", "- E-mail headers:", "- For a photo without a position", "- On the big social networks"} {
		if !strings.Contains(all, w) {
			t.Errorf("no %q", w)
		}
	}
	if len(osintPromptFor(osint.KindUsername)) > len(all)*3/4 {
		t.Error("the user name's prompt is hardly shorter")
	}
}

// Every explanation of a report's fields has its Russian.
func TestGlossaryTranslated(t *testing.T) {
	b, _ := os.ReadFile("i18n/ru.json")
	ru := map[string]string{}
	json.Unmarshal(b, &ru)
	for _, m := range osint.Meanings() {
		if ru[m] == "" {
			t.Errorf("no Russian for %q", m)
		}
	}
}

// OSINT takes the best tested model the server has, a seeing one for a
// photo; the settings' choice wins; untested copies are passed over.
func TestBestOSINT(t *testing.T) {
	lm := []ai.ModelInfo{
		{ID: "mistralai/ministral-3-14b-reasoning", Kind: "vlm"},
		{ID: "supergemma4-26b-uncensored-v2", Kind: "llm"},
		{ID: "openai/gpt-oss-20b", Kind: "llm"},
		{ID: "google/gemma-4-26b-a4b-qat", Kind: "vlm"},
		{ID: "mistralai/ministral-3-3b", Kind: "vlm", Loaded: true},
	}
	if got := bestOSINT(lm, false, ""); got != "google/gemma-4-26b-a4b-qat" {
		t.Error(got)
	}
	if got := bestOSINT(lm[:3], false, ""); got != "openai/gpt-oss-20b" {
		t.Error(got)
	}
	if got := bestOSINT(lm[:3], true, ""); got != "" {
		t.Error("a text model for a photo:", got)
	}
	ol := []ai.ModelInfo{{ID: "gemma4:26b", Kind: "vlm", Loaded: true}, {ID: "ministral-3:14b", Kind: "vlm"}}
	if got := bestOSINT(ol, true, ""); got != "ministral-3:14b" {
		t.Error(got)
	}

	a := &App{cfg: &config.Config{AIProvider: "local"}}
	localModels.Lock()
	old := localModels.list
	localModels.list = lm
	localModels.Unlock()
	defer func() { localModels.Lock(); localModels.list = old; localModels.Unlock() }()
	if got := a.localModel("osint-vision"); got != "google/gemma-4-26b-a4b-qat" {
		t.Error(got)
	}
	a.cfg.AILocalOSINT = "openai/gpt-oss-20b"
	if got := a.localModel("osint"); got != "openai/gpt-oss-20b" {
		t.Error(got)
	}
}

// The reasoning mode picks reasoning models for OSINT, or those that
// answer at once; switching the AI and the mode is kept in the settings.
func TestReasoningModes(t *testing.T) {
	lm := []ai.ModelInfo{
		{ID: "mistralai/ministral-3-14b-reasoning", Kind: "vlm"},
		{ID: "openai/gpt-oss-20b", Kind: "llm"},
		{ID: "google/gemma-4-26b-a4b-qat", Kind: "vlm"},
	}
	for _, c := range []struct {
		mode   string
		vision bool
		want   string
	}{
		{"", false, "google/gemma-4-26b-a4b-qat"},
		{"on", false, "openai/gpt-oss-20b"},
		{"on", true, "mistralai/ministral-3-14b-reasoning"},
		{"off", false, "google/gemma-4-26b-a4b-qat"},
		{"off", true, "google/gemma-4-26b-a4b-qat"},
	} {
		if got := bestOSINT(lm, c.vision, c.mode); got != c.want {
			t.Errorf("%q vision %v: %s", c.mode, c.vision, got)
		}
	}
	a := duApp(t, t.TempDir())
	uiDoWait(func() {
		a.cfg.AIProvider, a.cfg.AILocalNoThink, a.cfg.AILocalReasoning = "", true, ""
		if a.reasoning() != "off" {
			t.Error("the old setting is not read")
		}
		a.toggleAIProvider()
		if !a.aiLocal() {
			t.Error("not switched to local")
		}
		a.cycleReasoning() // off → automatic
		if a.reasoning() != "" || a.cfg.AILocalNoThink {
			t.Error("not automatic:", a.reasoning())
		}
		a.cycleReasoning()
		if a.reasoning() != "on" {
			t.Error(a.reasoning())
		}
		a.toggleAIProvider()
		if a.aiLocal() {
			t.Error("not switched back")
		}
	})
}

// An entry passes the window's Alt commands on; its own keys stay its.
func TestEntryPassesAlt(t *testing.T) {
	old := altShortcut
	defer func() { altShortcut = old }()
	var got []string
	altShortcut = func(s fyne.Shortcut) bool { got = append(got, s.ShortcutName()); return true }
	e := newDlgEntry()
	e.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyA, Modifier: fyne.KeyModifierAlt | fyne.KeyModifierShift})
	e.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyA, Modifier: fyne.KeyModifierControl})
	if len(got) != 1 {
		t.Error(got)
	}
}

func TestFixAround(t *testing.T) {
	for in, want := range map[string]string{
		`node["amenity"="cafe"](around:43.585500,39.723100,500);`: `node["amenity"="cafe"](around:500,43.585500,39.723100);`,
		`node(around:500,43.5855,39.7231);`:                       `node(around:500,43.5855,39.7231);`,
		`way(around: -33.86, 151.2, 1000)`:                        `way(around:1000,-33.86,151.2)`,
	} {
		if got := fixAround(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// pivotLinks are the findings of the report that can be clicked, by their
// text.
func pivotLinks(segs []widget.RichTextSegment) map[string]*widget.HyperlinkSegment {
	m := map[string]*widget.HyperlinkSegment{}
	var walk func([]widget.RichTextSegment)
	walk = func(segs []widget.RichTextSegment) {
		for _, s := range segs {
			switch s := s.(type) {
			case *widget.HyperlinkSegment:
				m[s.Text] = s
			case *widget.ParagraphSegment:
				walk(s.Texts)
			case *widget.ListSegment:
				walk(s.Items)
			case *widget.TableSegment:
				for _, row := range s.Rows {
					for _, c := range row {
						walk(c)
					}
				}
			}
		}
	}
	walk(segs)
	return m
}

// A finding in a report is a link: clicking it looks it up in the same
// panel, and Back (Alt+Left) shows the report before.
func TestOSINTPivot(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ip/") {
			w.Write([]byte(`{"name":"TEST-NET","country":"NL"}`))
			return
		}
		http.Error(w, "down", 503)
	}))
	defer srv.Close()
	oldR, oldI, oldS := osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase
	defer func() { osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = oldR, oldI, oldS }()
	osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = srv.URL, srv.URL, srv.URL
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	report := "# shop-example.net (domain)\n\n## DNS\n_rdap.org → the registry_\n\n- address: 192.0.2.7\n- name server: ns1.cheap-dns.net\n- TXT: google-site-verification=abc\n- abuse: abuse_team@registrar-example.com\n\n## Certificates\n\n- shop-example.net\n- admin.shop-example.net\n"
	uiDoWait(func() {
		v.kind, v.target = osint.KindDomain, "shop-example.net"
		v.input.SetText("shop-example.net")
		v.setReport(report)
		links := pivotLinks(v.report.Segments)
		for _, want := range []string{"192.0.2.7", "ns1.cheap-dns.net", "admin.shop-example.net", "abuse_team@registrar-example.com"} {
			if links[want] == nil {
				t.Errorf("%s is not a link", want)
			}
		}
		for _, not := range []string{"shop-example.net", "rdap.org"} {
			if links[not] != nil {
				t.Errorf("%s is a link", not)
			}
		}
		if !v.backBtn.Disabled() {
			t.Error("Back with nothing to go back to")
		}
		// a section more for the same target keeps the place read
		v.scroll.Offset.Y = 400
		v.setReport(report)
		if v.scroll.Offset.Y != 400 {
			t.Errorf("the same report scrolled to %v", v.scroll.Offset.Y)
		}
		if l := links["192.0.2.7"]; l != nil {
			l.OnTapped()
		}
	})
	waitFor(t, func() bool { return strings.Contains(v.text, "TEST-NET") })
	uiDoWait(func() {
		if v.kind != osint.KindIP || v.target != "192.0.2.7" || v.input.Text != "192.0.2.7" || v.backBtn.Disabled() {
			t.Errorf("after the click: %s %s %q, back disabled %v", v.kind, v.target, v.input.Text, v.backBtn.Disabled())
		}
		// another report starts at its top, not where the long one was left
		if v.scroll.Offset.Y != 0 {
			t.Errorf("the new report is shown from %v", v.scroll.Offset.Y)
		}
		v.scroll.Offset.Y = 400
		v.input.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyLeft, Modifier: fyne.KeyModifierAlt})
		if v.kind != osint.KindDomain || v.target != "shop-example.net" || v.text != report || v.input.Text != "shop-example.net" || !v.backBtn.Disabled() {
			t.Errorf("after Back: %s %s %q, back disabled %v", v.kind, v.target, v.input.Text, v.backBtn.Disabled())
		}
		if v.scroll.Offset.Y != 0 {
			t.Errorf("the report Back returned to is shown from %v", v.scroll.Offset.Y)
		}
		v.frame.Close()
	})
}

// "Look-alike domains" adds the ones that exist to the report, each a
// link to look it up.
func TestOSINTLookAlikes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer srv.Close()
	oldR := osint.RDAPBase
	defer func() { osint.RDAPBase = oldR }()
	osint.RDAPBase = srv.URL
	defer osint.LookHostForTests(func(ctx context.Context, name string) ([]string, error) {
		if name == "shop-exampel.net" {
			return []string{"203.0.113.66"}, nil
		}
		return nil, errors.New("no such host")
	})()
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.kind, v.target = osint.KindDomain, "shop-example.net"
		v.setReport("# shop-example.net (domain)\n")
		v.lookAlikes()
	})
	waitFor(t, func() bool { return strings.Contains(v.text, "## Look-alike domains") })
	uiDoWait(func() {
		if !strings.Contains(v.text, "- shop-exampel.net (letters swapped): points to 203.0.113.66") || pivotLinks(v.report.Segments)["shop-exampel.net"] == nil {
			t.Error(v.text)
		}
		v.frame.Close()
	})
}

// "Save as evidence" writes the report as a page with each source asked,
// when, and the SHA-256 of what came back.
func TestOSINTEvidence(t *testing.T) {
	const ipAnswer = `{"name":"TEST-NET","country":"NL"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/ip/") {
			w.Write([]byte(ipAnswer))
			return
		}
		http.Error(w, "down", 503)
	}))
	defer srv.Close()
	oldR, oldI, oldS := osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase
	defer func() { osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = oldR, oldI, oldS }()
	osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = srv.URL, srv.URL, srv.URL
	dir := t.TempDir()
	a := duApp(t, dir)
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.input.SetText("192.0.2.7")
		v.lookup()
	})
	waitFor(t, func() bool {
		var s string
		uiDoWait(func() { s = v.status.Text })
		return s == ""
	})
	var text string
	uiDoWait(func() {
		text = v.text
		v.saveEvidence()
		v.frame.Close()
	})
	ms, _ := filepath.Glob(filepath.Join(dir, "osint-192.0.2.7-*-evidence.html"))
	if len(ms) != 1 {
		t.Fatalf("saved: %v", ms)
	}
	b, _ := os.ReadFile(ms[0])
	page := string(b)
	sum := sha256.Sum256([]byte(ipAnswer))
	rep := sha256.Sum256([]byte(text))
	for _, want := range []string{
		"GET " + srv.URL + "/ip/192.0.2.7",
		hex.EncodeToString(sum[:]),
		"DNS PTR 192.0.2.7",
		hex.EncodeToString(rep[:]),
		"TEST-NET",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q in the page", want)
		}
	}
}

// A list file under the cursor opens as one table of its targets, each a
// link; Save as CSV writes the table beside.
func TestOSINTList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/domain/shop-example.net":
			w.Write([]byte(`{"events":[{"eventAction":"registration","eventDate":"2019-03-01T00:00:00Z"}]}`))
		case strings.HasPrefix(r.URL.Path, "/ip/"):
			w.Write([]byte(`{"name":"TEST-NET-3","country":"NL"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldR, oldI, oldS := osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase
	defer func() { osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = oldR, oldI, oldS }()
	osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = srv.URL, srv.URL, srv.URL
	defer osint.LookHostForTests(func(ctx context.Context, name string) ([]string, error) {
		if name == "shop-example.net" {
			return []string{"203.0.113.10"}, nil
		}
		return nil, errors.New("no such host")
	})()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "hosts.txt"), []byte("shop-example.net\n203.0.113.20\nnotes.pdf\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "letter.txt"), []byte("Hello,\nthe meeting is on Monday.\n"), 0o644)
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "hosts.txt")
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() { ok = v.kind == osint.KindList && len(v.rows) == 2 && v.status.Text == "" })
		return ok
	})
	uiDoWait(func() {
		if !strings.Contains(v.text, "| 203.0.113.10 | 2019-03-01 |") || !strings.Contains(v.text, "TEST-NET-3 (NL)") || !strings.Contains(v.text, "- notes.pdf") {
			t.Errorf("report:\n%s", v.text)
		}
		links := pivotLinks(v.report.Segments)
		for _, want := range []string{"shop-example.net", "203.0.113.20"} {
			if links[want] == nil {
				t.Errorf("%s in the table is not a link", want)
			}
		}
		// and drawn as one: a table's visual is kept for the same segment
		if !hyperlinkDrawn(v.report, "203.0.113.20") {
			t.Error("the table's links are drawn as plain text")
		}
		v.saveCSV()
		v.frame.Close()
	})
	ms, _ := filepath.Glob(filepath.Join(dir, "osint-hosts-*.csv"))
	if len(ms) != 1 {
		t.Fatalf("saved: %v", ms)
	}
	b, _ := os.ReadFile(ms[0])
	if !strings.Contains(string(b), ",domain,203.0.113.10,2019-03-01,") {
		t.Errorf("CSV:\n%s", b)
	}

	// a text file that is not a list is a file, as before
	cursorOn(t, a.panels[0], "letter.txt")
	uiDoWait(func() { a.runAction("osint") })
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() { ok = v.kind == osint.KindFile && v.target != "" })
		return ok
	})
	uiDoWait(func() { v.frame.Close() })
}

// buttonNamed is the first button with the text under o.
func buttonNamed(o fyne.CanvasObject, text string) *widget.Button {
	switch o := o.(type) {
	case *widget.Button:
		if o.Text == text {
			return o
		}
	case *fyne.Container:
		for _, c := range o.Objects {
			if b := buttonNamed(c, text); b != nil {
				return b
			}
		}
	}
	return nil
}

// Watch keeps the target; the next lookup shows what changed, and the
// empty panel lists the watched targets.
func TestOSINTWatch(t *testing.T) {
	var mu sync.Mutex
	ports := "[80]"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/ip/"):
			w.Write([]byte(`{"name":"TEST-NET","country":"NL"}`))
		case r.URL.Path == "/192.0.2.7":
			mu.Lock()
			w.Write([]byte(`{"ports":` + ports + `}`))
			mu.Unlock()
		default:
			http.Error(w, "down", 503)
		}
	}))
	defer srv.Close()
	oldR, oldI, oldS := osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase
	defer func() { osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = oldR, oldI, oldS }()
	osint.RDAPBase, osint.InternetDBBase, osint.RIPEStatBase = srv.URL, srv.URL, srv.URL
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	look := func() {
		uiDoWait(func() {
			v.input.SetText("192.0.2.7")
			v.lookup()
		})
		waitFor(t, func() bool {
			var s string
			uiDoWait(func() { s = v.status.Text })
			return s == ""
		})
	}
	look()
	uiDoWait(func() {
		if strings.Contains(v.text, "## Changes") {
			t.Error("changes before watching")
		}
		b := buttonNamed(v.tools, "Watch")
		if b == nil {
			t.Fatal("no Watch button")
		}
		b.OnTapped()
		if buttonNamed(v.tools, "Stop watching") == nil {
			t.Error("no Stop watching after Watch")
		}
	})
	mu.Lock()
	ports = "[80,3389]"
	mu.Unlock()
	look()
	uiDoWait(func() {
		if !strings.Contains(v.text, "- **new** in Open ports and vulnerabilities: open ports: 80, 3389") || !strings.Contains(v.text, "- **gone** from Open ports and vulnerabilities: open ports: 80\n") {
			t.Errorf("report:\n%s", v.text)
		}
		v.frame.Close()
	})
	uiDoWait(func() { a.runAction("osint") })
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		if !strings.Contains(v.text, "# Watched targets") || pivotLinks(v.report.Segments)["192.0.2.7"] == nil {
			t.Errorf("the empty panel:\n%s", v.text)
		}
		v.frame.Close()
	})
	if n := len((osint.WatchList{Dir: a.cfg.OSINTWatchDir()}).All()); n != 1 {
		t.Errorf("%d watched", n)
	}
}

// A video under the cursor: its metadata (a made-up place) and, on
// request, its key frames beside (skipped without ffmpeg).
func TestOSINTVideo(t *testing.T) {
	if !osint.HaveFFmpeg() {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=duration=3:size=320x240:rate=10",
		"-metadata", "location=+48.8584+002.2945/", "-movflags", "use_metadata_tags", "-pix_fmt", "yuv420p", filepath.Join(dir, "clip.mp4")).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg cannot make the clip: %v %s", err, out)
	}
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "clip.mp4")
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() { ok = v.video != nil && strings.Contains(v.text, "## Video") })
		return ok
	})
	uiDoWait(func() {
		if !strings.Contains(v.text, "position: 48.85840, 2.29450") || buttonNamed(v.tools, "Save key frames") == nil || buttonNamed(v.tools, "Map") == nil {
			t.Errorf("report:\n%s", v.text)
		}
		v.keyFrames()
	})
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() { ok = strings.Contains(v.text, "## Key frames") })
		return ok
	})
	ms, _ := filepath.Glob(filepath.Join(dir, "osint-clip-frames", "frame-*.jpg"))
	if len(ms) != 6 {
		t.Errorf("frames: %v\n%s", ms, v.text)
	}
	uiDoWait(func() { v.frame.Close() })
}

// entryNamed is the first entry with the placeholder under o.
func entryNamed(o fyne.CanvasObject, ph string) *widget.Entry {
	switch o := o.(type) {
	case *widget.Entry:
		if o.PlaceHolder == ph {
			return o
		}
	case *fyne.Container:
		for _, c := range o.Objects {
			if e := entryNamed(c, ph); e != nil {
				return e
			}
		}
	}
	return nil
}

// A photo with a place: street-level and satellite links, the sun at its
// time, the times a measured shadow gives, and the satellite images near
// its date.
func TestOSINTSun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"features":[{"properties":{"datetime":"2025-07-12T08:40:00Z","eo:cloud_cover":4}}]}`))
	}))
	defer srv.Close()
	old := osint.STACBase
	defer func() { osint.STACBase = old }()
	osint.STACBase = srv.URL
	dir := t.TempDir()
	put(t, filepath.Join(dir, "trip.jpg"), picstest.JPEG(nil, picstest.Photo{Make: "Apple", Model: "iPhone 15",
		Taken: time.Date(2025, 7, 14, 18, 5, 0, 0, time.Local), Lat: 43.5855, Lon: 39.7231, GPS: true}))
	a := duApp(t, dir)
	cursorOn(t, a.panels[0], "trip.jpg")
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		for _, b := range []string{"Mapillary", "KartaView", "Copernicus", "Sun and shadow", "Satellite images"} {
			if buttonNamed(v.tools, b) == nil {
				t.Errorf("no %s button", b)
			}
		}
		entryNamed(v.tools, "height").SetText("2")
		entryNamed(v.tools, "shadow").SetText("3,5")
		buttonNamed(v.tools, "Sun and shadow").OnTapped()
		if !strings.Contains(v.text, "## Sun and shadow") || !strings.Contains(v.text, "taken as UTC+3") || !strings.Contains(v.text, "a shadow 1.75 times the object's height means the sun 29.7° high: on 2025-07-14") {
			t.Errorf("report:\n%s", v.text)
		}
		buttonNamed(v.tools, "Sun and shadow").OnTapped() // again: one section
		if strings.Count(v.text, "## Sun and shadow") != 1 {
			t.Errorf("%d sections", strings.Count(v.text, "## Sun and shadow"))
		}
		buttonNamed(v.tools, "Satellite images").OnTapped()
	})
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() {
			ok = strings.Contains(v.text, "2025-07-12 08:40 UTC: clouds 4%, clear (-2 days from the photo)")
		})
		return ok
	})
	uiDoWait(func() { v.frame.Close() })
}

// hyperlinkDrawn says whether a link with the text is among the objects
// the widget draws, tables' cells included.
func hyperlinkDrawn(o fyne.CanvasObject, text string) bool {
	for _, x := range test.LaidOutObjects(o) {
		if h, ok := x.(*widget.Hyperlink); ok && h.Text == text {
			return true
		}
	}
	return false
}

// TestOSINTNoPictures: a picture that got into a report (unescaped, as if
// a section missed it) is shown as its address, never fetched.
func TestOSINTNoPictures(t *testing.T) {
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.kind, v.target = osint.KindDomain, "example.com"
		v.setReport("# example.com (domain)\n\n## Website\n\n- title: ![p](https://evil.example/track.png)\n\n![q](https://evil.example/big.png)\n")
		var walk func([]widget.RichTextSegment)
		pics, texts := 0, ""
		walk = func(segs []widget.RichTextSegment) {
			for _, s := range segs {
				switch x := s.(type) {
				case *widget.ImageSegment:
					pics++
				case *widget.ParagraphSegment:
					walk(x.Texts)
				case *widget.ListSegment:
					walk(x.Items)
				case *widget.TextSegment:
					texts += x.Text
				case *widget.HyperlinkSegment: // the address is a finding to look up
					texts += x.Text
				}
			}
		}
		walk(v.report.Segments)
		if pics != 0 || !strings.Contains(texts, "[picture: https://evil.example/track.png]") || !strings.Contains(texts, "[picture: https://evil.example/big.png]") {
			t.Errorf("%d pictures; text %q", pics, texts)
		}
		v.frame.Close()
	})
}

// A place and a time typed for a photo without EXIF: the sky from them,
// and the days of the year with the moon in a phase, in the place's zone.
func TestOSINTPlace(t *testing.T) {
	a := duApp(t, t.TempDir())
	uiDoWait(func() { a.runAction("osint") })
	var v *osintView
	waitFor(t, func() bool { v = osintOf(a); return v != nil })
	uiDoWait(func() {
		v.input.SetText("Sochi 2025-07-14 18:05")
		v.lookup()
	})
	waitFor(t, func() bool {
		var ok bool
		uiDoWait(func() {
			ok = strings.Contains(v.text, "## The place and the time") && buttonNamed(v.tools, tr("Sky")) != nil
		})
		return ok
	})
	uiDoWait(func() {
		test.Tap(buttonNamed(v.tools, tr("Sky")))
		if !strings.Contains(v.text, "## The sky") || !strings.Contains(v.text, "the time: 2025-07-14 18:05, taken as UTC+3 (the nearest town's zone, Europe/Moscow)") {
			t.Errorf("%s", v.text)
		}
		var phase *widget.Select
		var walk func(o fyne.CanvasObject)
		walk = func(o fyne.CanvasObject) {
			switch o := o.(type) {
			case *widget.Select:
				phase = o
			case *fyne.Container:
				for _, c := range o.Objects {
					walk(c)
				}
			}
		}
		walk(v.tools)
		if phase == nil {
			t.Fatal("no phase to choose")
		}
		test.Tap(buttonNamed(v.tools, tr("When?")))
		if strings.Contains(v.text, osint.MoonTitle) || v.status.Text == "" {
			t.Error("no phase chosen, yet an answer")
		}
		phase.SetSelectedIndex(4) // full moon
		test.Tap(buttonNamed(v.tools, tr("When?")))
		if !strings.Contains(v.text, "## "+osint.MoonTitle) || !strings.Contains(v.text, "full moon in 2025 (days in Europe/Moscow): 2025-01-1") {
			t.Errorf("%s", v.text)
		}
		v.frame.Close()
	})
}

// A photo without EXIF says the time its name holds, and what that time
// is (the names are real ones from Wikimedia Commons; the pictures have
// no metadata at all, as from a messenger).
func TestPhotoNameTime(t *testing.T) {
	dir := t.TempDir()
	var plain bytes.Buffer
	jpeg.Encode(&plain, image.NewGray(image.Rect(0, 0, 8, 8)), nil)
	f := vfs.NewLocal()
	for name, want := range map[string]string{
		"IMG-20190102-WA0006.jpg":    "- Time in the file's name: 2019-01-02 (the day WhatsApp saved the file, not when the photo was taken)",
		"PXL_20220104_182650882.jpg": "- Time in the file's name: 2022-01-04 18:26:50 UTC (UTC: a Pixel camera names photos by UTC)",
		"IMG_20170609_161849.jpg":    "- Time in the file's name: 2017-06-09 16:18:49 (local time, as phone cameras name photos; not proof",
		"IMG_1234.jpg":               "",
	} {
		put(t, filepath.Join(dir, name), plain.Bytes())
		md, _ := photoReport(f, vfs.FromOS(filepath.Join(dir, name)))
		if (want == "" && strings.Contains(md, "file's name")) || !strings.Contains(md, want) {
			t.Errorf("%s:\n%s", name, md)
		}
		if !strings.Contains(md, "## Signs of editing (the file's own data)\n\n- None found") || !strings.Contains(md, "signs, not proof") {
			t.Errorf("%s: no edit signs part:\n%s", name, md)
		}
		if brief := photoBrief(f, vfs.FromOS(filepath.Join(dir, name))); (want == "") != (brief == "") {
			t.Errorf("%s: brief %q", name, brief)
		}
	}
}
