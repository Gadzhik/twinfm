package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/zalando/go-keyring"

	"twinfm/internal/ai"
	"twinfm/internal/semindex"
)

// The API key, if the user gives one here, lives in the system keyring
// (Secret Service, Windows Credential Manager, macOS Keychain), never in
// the config file. A local server rarely needs one; its own is kept apart.
const (
	keyringService = "TwinFM"
	keyringUser    = "anthropic-api-key"
	keyringLocal   = "local-api-key"
)

// aiStoredKey returns the key kept in the keyring, or "".
func aiStoredKey() string {
	k, err := keyring.Get(keyringService, keyringUser)
	if err != nil {
		return ""
	}
	return k
}

func aiLocalKey() string {
	k, err := keyring.Get(keyringService, keyringLocal)
	if err != nil {
		return ""
	}
	return k
}

// aiCredentials tells whether some credential is there: a stored key, the
// environment, or a profile of `ant auth login`.
func aiCredentials() bool {
	if os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != "" || aiStoredKey() != "" {
		return true
	}
	var dirs []string
	if d, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(d, "anthropic"))
	}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, ".config", "anthropic"))
	}
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

// aiLocal tells whether a local model server is used instead of Claude.
func (a *App) aiLocal() bool { return a.cfg.AIProvider == "local" }

func (a *App) aiLocalURL() string { return ai.NormalizeURL(a.cfg.AILocalURL) }

// localModels is what the local server said about its models last time.
var localModels struct {
	sync.Mutex
	url  string
	list []ai.ModelInfo
}

func localInfo(url, id string) (ai.ModelInfo, bool) {
	localModels.Lock()
	defer localModels.Unlock()
	if localModels.url != url {
		return ai.ModelInfo{}, false
	}
	for _, m := range localModels.list {
		if m.ID == id {
			return m, true
		}
	}
	return ai.ModelInfo{}, false
}

// pickLocal chooses a model of the kind wanted ("chat", "vision",
// "embeddings") when the settings name none: a loaded one first.
func pickLocal(list []ai.ModelInfo, kind string) string {
	fits := func(m ai.ModelInfo) bool {
		switch kind {
		case "embeddings":
			return m.Kind == "embeddings"
		case "vision":
			return m.Kind == "vlm"
		}
		return m.Kind != "embeddings"
	}
	// for search by meaning a model that knows other languages than
	// English first: folders mix them
	firsts := []func(ai.ModelInfo) bool{func(ai.ModelInfo) bool { return true }}
	if kind == "embeddings" {
		firsts = []func(ai.ModelInfo) bool{func(m ai.ModelInfo) bool { return semindex.Multilingual(m.ID) }, firsts[0]}
	}
	for _, first := range firsts {
		for _, loaded := range []bool{true, false} {
			for _, m := range list {
				if fits(m) && first(m) && m.Loaded == loaded {
					return m.ID
				}
			}
		}
	}
	return ""
}

// osintRanking are the local models that did best in TestLiveOSINT
// (December 2026, docs/guide.md "Which model for OSINT"), best first:
// Ministral 3 14B and Gemma 4 26B A4B did all 8 tasks and see pictures,
// gpt-oss 20B all 6 text tasks. The reasoning Ministral and the 3B one did
// worse and are not taken; nor are retrained copies (uncensored and the
// like), which were not tested.
type osintModel struct {
	parts       []string // the id contains one of these
	vision      bool     // it sees pictures
	reasoningID bool     // the reasoning build: its id says "reasoning" (others must not)
}

var (
	osintMinistral   = osintModel{[]string{"ministral-3-14b", "ministral-3:14b"}, true, false}
	osintGemma       = osintModel{[]string{"gemma-4-26b-a4b", "gemma4:26b"}, true, false}
	osintGPTOSS      = osintModel{[]string{"gpt-oss-20b", "gpt-oss:20b"}, false, false} // it always reasons
	osintMinistralRe = osintModel{[]string{"ministral-3-14b-reasoning"}, true, true}
)

// osintRanking is the order for a reasoning mode: automatic takes the
// best results (8 of 8, 8 of 8, 6 of 6); "on" the reasoning models
// (gpt-oss 20B 6 of 6 text tasks, Ministral 3 14B Reasoning 6 of 8);
// "off" those that answer at once.
func osintRanking(mode string) []osintModel {
	switch mode {
	case "on":
		return []osintModel{osintGPTOSS, osintMinistralRe}
	case "off":
		return []osintModel{osintMinistral, osintGemma}
	}
	return []osintModel{osintMinistral, osintGemma, osintGPTOSS}
}

// bestOSINT is the best tested model for OSINT on the server for the
// reasoning mode, one that sees pictures when vision is wanted; a loaded
// one of two copies first.
func bestOSINT(list []ai.ModelInfo, vision bool, mode string) string {
	untested := func(id string) bool {
		for _, w := range []string{"uncensored", "heretic", "abliterated"} {
			if strings.Contains(id, w) {
				return true
			}
		}
		return false
	}
	for _, r := range osintRanking(mode) {
		if vision && !r.vision {
			continue
		}
		best := ""
		for _, m := range list {
			id := strings.ToLower(m.ID)
			if untested(id) || (vision && m.Kind != "vlm") || m.Kind == "embeddings" || strings.Contains(id, "reasoning") != r.reasoningID {
				continue
			}
			for _, p := range r.parts {
				if strings.Contains(id, p) && (best == "" || m.Loaded) {
					best = m.ID
				}
			}
		}
		if best != "" {
			return best
		}
	}
	return ""
}

// localModel is the model of the kind wanted, from the settings or picked.
func (a *App) localModel(kind string) string {
	m := a.cfg.AILocalModel
	switch kind {
	case "osint", "osint-vision":
		vision := kind == "osint-vision"
		if o := a.cfg.AILocalOSINT; o != "" {
			if info, ok := localInfo(a.aiLocalURL(), o); !vision || !ok || info.Kind == "vlm" {
				return o
			}
		}
		localModels.Lock()
		best := bestOSINT(localModels.list, vision, a.reasoning())
		localModels.Unlock()
		if best != "" {
			return best
		}
		if vision {
			return a.localModel("vision")
		}
		return a.localModel("chat")
	case "vision":
		if a.cfg.AILocalVision != "" {
			return a.cfg.AILocalVision
		}
		if info, ok := localInfo(a.aiLocalURL(), m); m != "" && (!ok || info.Kind == "vlm") {
			return m
		}
	case "embeddings":
		m = a.cfg.AILocalEmbed
	}
	if m != "" {
		return m
	}
	localModels.Lock()
	defer localModels.Unlock()
	return pickLocal(localModels.list, kind)
}

// aiClientFor makes a client for a kind of work: "chat" (most), "vision"
// (pictures), "embeddings" (search by meaning).
func (a *App) aiClientFor(kind string) *ai.Client {
	if !a.aiLocal() {
		key := ""
		if os.Getenv("ANTHROPIC_API_KEY") == "" {
			key = aiStoredKey()
		}
		return ai.New(key, a.cfg.AIModel)
	}
	model := a.localModel(kind)
	ctxLen := a.cfg.AILocalContext
	if ctxLen <= 0 {
		if info, ok := localInfo(a.aiLocalURL(), model); ok && info.Loaded {
			ctxLen = info.Context
		} else {
			ctxLen = 4096 // what LM Studio and Ollama load a model with by default
		}
	}
	c := ai.NewLocal(ai.LocalConfig{URL: a.aiLocalURL(), Model: model, Key: aiLocalKey(), Context: ctxLen})
	c.SetNoThinking(a.reasoning() == "off")
	thinking := fmt.Sprintf(tr("%s is thinking…"), c.Name())
	c.OnThinking = func() { uiDo(func() { a.setStatusNote(thinking) }) }
	c.OnDone = func() { uiDo(func() { a.clearStatusNote(thinking) }) }
	c.OnTrim = func(n int) {
		uiDo(func() {
			a.setStatusNote(fmt.Sprintf(tr("%s of the material left out: it does not fit into the context of %s"), humanSize(int64(n)), c.Name()))
		})
	}
	return c
}

// aiClient makes a client with the settings' model and credentials. The
// environment's key wins over the stored one, as the SDK would have it.
func (a *App) aiClient() *ai.Client { return a.aiClientFor("chat") }

// setAIName names the AI in the interface after the settings.
func (a *App) setAIName() {
	aiName = "Claude"
	if a.aiLocal() {
		if m := a.localModel("chat"); m != "" {
			aiName = ai.NewLocal(ai.LocalConfig{Model: m}).Name()
		} else {
			aiName = tr("local model")
		}
	}
}

// probeLocal asks the local server about its models (in the background
// at the start, so the name and the context are known).
func (a *App) probeLocal(ctx context.Context) ([]ai.ModelInfo, error) {
	url := a.aiLocalURL()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := ai.ListModels(ctx, url, aiLocalKey())
	if err != nil {
		return nil, err
	}
	localModels.Lock()
	localModels.url, localModels.list = url, list
	localModels.Unlock()
	uiDo(a.setAIName)
	return list, nil
}

// withAI runs fn with a client once there are credentials and the user
// agreed to send what (e.g. "the changes to commit", size in bytes) to
// Anthropic. It asks for the settings first if there are no credentials.
// A local server on this computer needs no consent: it is checked first,
// so a server that is not running is said at once. cancelled (may be nil)
// runs if the user backs out instead.
func (a *App) withAI(what string, size int, fn func(c *ai.Client), cancelled func()) {
	a.withAIFor("chat", what, size, fn, cancelled)
}

func (a *App) withAIFor(kind, what string, size int, fn func(c *ai.Client), cancelled func()) {
	if cancelled == nil {
		cancelled = func() {}
	}
	if a.aiLocal() {
		a.withLocal(kind, what, size, fn, cancelled)
		return
	}
	if kind == "embeddings" {
		cancelled()
		a.info(tr("Search by meaning"), tr("Search by meaning needs a local model server with an embedding model (LM Studio or Ollama): AI → AI settings."))
		return
	}
	if !aiCredentials() {
		a.showAISettings(func() { a.withAIFor(kind, what, size, fn, cancelled) }, cancelled)
		return
	}
	if a.cfg.AISendOK {
		fn(a.aiClientFor(kind))
		return
	}
	a.consent(fmt.Sprintf(tr("This sends %s (%s) to Claude through the Anthropic API, model %s."), what, humanSize(int64(size)), a.aiModel())+
		"\n\n"+tr("Anthropic's terms for the API apply to the data. Send it?"), tr("Send to Claude"), true,
		func() { fn(a.aiClientFor(kind)) }, cancelled)
}

// consent asks before sending; remember offers "Do not ask again".
func (a *App) consent(text, title string, remember bool, yes, no func()) {
	lbl := widget.NewLabel(text)
	lbl.Wrapping = fyne.TextWrapWord
	always := widget.NewCheck(tr("Do not ask again"), nil)
	box := container.NewVBox(lbl)
	if remember {
		box.Add(always)
	}
	var d *dialog.ConfirmDialog
	content, k := withKeys(box, func() { d.Confirm() }, func() { d.Dismiss() })
	d = dialog.NewCustomConfirm(title, tr("Send"), tr("Cancel"), content, func(ok bool) {
		if !ok {
			no()
			return
		}
		if always.Checked {
			a.cfg.AISendOK = true
			_ = a.cfg.Save()
		}
		yes()
	}, a.win)
	d.Resize(fyne.NewSize(520, 0))
	showDialog(a.win, d)
	a.win.Canvas().Focus(k)
}

// withLocal checks the local server and the model, then runs fn; another
// computer's server is asked about like the Anthropic API.
func (a *App) withLocal(kind, what string, size int, fn func(c *ai.Client), cancelled func()) {
	a.setStatusNote(tr("Asking the local model server…"))
	go func() {
		list, err := a.probeLocal(context.Background())
		uiDo(func() {
			a.setStatusNote("")
			if err != nil {
				cancelled()
				a.aiError(err)
				return
			}
			model := a.localModel(kind)
			if model == "" {
				cancelled()
				msg := tr("The local server has no model to chat with: download or load one in LM Studio, or ollama pull one.")
				switch kind {
				case "embeddings":
					msg = tr("Search by meaning needs an embedding model on the local server. Best for Russian and other languages: bge-m3 (Ollama: ollama pull bge-m3; LM Studio: search for bge-m3). LM Studio's own nomic-embed-text works for English only.")
				case "vision", "osint-vision":
					msg = tr("Pictures need a model that sees them (vision): choose one in AI → AI settings, for example qwen3-vl or gemma.")
				}
				a.info(tr("Local model"), msg)
				return
			}
			known := false
			for _, m := range list {
				known = known || m.ID == model
			}
			if !known {
				cancelled()
				a.aiError(fmt.Errorf("%w: %s", ai.ErrNoModel, model))
				return
			}
			run := func() { fn(a.aiClientFor(kind)) }
			if ai.IsLoopback(a.aiLocalURL()) || a.cfg.AISendOK {
				run()
				return
			}
			a.consent(fmt.Sprintf(tr("This sends %s (%s) to the model %s on the server %s, not on this computer. Send it?"),
				what, humanSize(int64(size)), model, a.aiLocalURL()), tr("Send to the model server"), true, run, cancelled)
		})
	}()
}

// aiModel names the model in status lines.
func (a *App) aiModel() string {
	if a.aiLocal() {
		m := a.localModel("chat")
		if m == "" {
			m = tr("local model")
		}
		return m + " · " + tr("local")
	}
	if a.cfg.AIModel != "" {
		return a.cfg.AIModel
	}
	return ai.DefaultModel
}

// aiError shows an AI failure in words; missing credentials open the settings.
func (a *App) aiError(err error) {
	switch {
	case err == nil || errors.Is(err, context.Canceled):
	case errors.Is(err, ai.ErrLocalDown):
		a.info(tr("Local model"), fmt.Sprintf(tr("No local model server answers at %s.\n\nStart LM Studio's server (Developer → Start server, or lms server start) or Ollama, or change the address in AI → AI settings."), a.aiLocalURL()))
	case errors.Is(err, ai.ErrNoModel):
		a.info(tr("Local model"), tr("The local server does not have this model. Choose another one in AI → AI settings (Refresh lists them).")+"\n\n"+err.Error())
	case errors.Is(err, ai.ErrTooLong):
		a.info(tr("Local model"), tr("This does not fit into the model's context. Load the model with a longer context (LM Studio: context length; Ollama: OLLAMA_CONTEXT_LENGTH), or set the context size in AI → AI settings, or send less.")+"\n\n"+err.Error())
	case errors.Is(err, ai.ErrAuth) && a.aiLocal():
		a.info(tr("Local model"), tr("The model server did not accept the key: set it in AI → AI settings.")+"\n\n"+err.Error())
	case errors.Is(err, ai.ErrAuth):
		a.showAISettings(nil, nil)
		a.info(tr("Claude"), tr("The Anthropic API did not accept the credentials. Sign in again or enter another API key."))
	case errors.Is(err, ai.ErrRefused):
		a.info(trAI("Claude"), trAI("Claude declined this request."))
	case errors.Is(err, ai.ErrLimit):
		a.info(tr("Claude"), tr("A rate or spend limit of your Anthropic account was reached. Try again later."))
	case errors.Is(err, ai.ErrBusy):
		a.info(tr("Claude"), tr("The Anthropic API is overloaded. Try again in a moment."))
	default:
		a.showError(err)
	}
}

// showAISettings chooses Claude or a local model server and its models.
// then (may be nil) runs after a save that leaves the AI usable,
// cancelled (may be nil) otherwise.
func (a *App) showAISettings(then, cancelled func()) {
	if cancelled == nil {
		cancelled = a.focusActive
	}
	provider := widget.NewRadioGroup([]string{tr("Claude (Anthropic API)"), tr("Local model (LM Studio, Ollama or another OpenAI-compatible server)")}, nil)
	provider.Required = true

	// Claude
	info := widget.NewLabel(tr("TwinFM uses Claude through the Anthropic API (a Claude Console account, not a claude.ai subscription).\n\n" +
		"Either sign in once in a terminal with  ant auth login  (the Anthropic CLI), or set ANTHROPIC_API_KEY, " +
		"or paste an API key from platform.claude.com here: it is kept in the system keyring."))
	info.Wrapping = fyne.TextWrapWord
	model := newDlgSelectEntry(ai.Models)
	model.SetText(a.cfg.AIModel)
	if a.cfg.AIModel == "" {
		model.SetText(ai.DefaultModel)
	}
	key := newDlgPassword()
	stored := aiStoredKey() != ""
	switch {
	case os.Getenv("ANTHROPIC_API_KEY") != "":
		key.SetPlaceHolder(tr("ANTHROPIC_API_KEY is set: it is used"))
	case stored:
		key.SetPlaceHolder(tr("a key is stored; type a new one to replace it"))
	default:
		key.SetPlaceHolder("sk-ant-…")
	}
	forget := widget.NewCheck(tr("Remove the stored key"), nil)
	if !stored {
		forget.Hide()
	}
	claudeBox := container.NewVBox(info, widget.NewForm(widget.NewFormItem(tr("Model"), model), widget.NewFormItem(tr("API key"), key)), forget)

	// local
	linfo := widget.NewLabel(tr("A model on your computer: free, private, works without the internet. Start the server in LM Studio (Developer → Start server, or lms server start) or run Ollama, then press Refresh. On this computer nothing is sent anywhere, so TwinFM does not ask before sending."))
	linfo.Wrapping = fyne.TextWrapWord
	url := newDlgEntry()
	url.SetText(a.cfg.AILocalURL)
	url.SetPlaceHolder(ai.LMStudioURL)
	lmodel := newDlgSelectEntry(nil)
	lmodel.SetText(a.cfg.AILocalModel)
	lmodel.SetPlaceHolder(tr("the loaded model"))
	vision := newDlgSelectEntry(nil)
	vision.SetText(a.cfg.AILocalVision)
	vision.SetPlaceHolder(tr("the same, if it sees pictures"))
	osintM := newDlgSelectEntry(nil)
	osintM.SetText(a.cfg.AILocalOSINT)
	osintM.SetPlaceHolder(tr("the best tested one: Ministral 3 14B, Gemma 4 26B A4B, gpt-oss 20B"))
	embed := newDlgSelectEntry(nil)
	embed.SetText(a.cfg.AILocalEmbed)
	embed.SetPlaceHolder(tr("the first embedding model"))
	ctxE := newDlgEntry()
	if a.cfg.AILocalContext > 0 {
		ctxE.SetText(strconv.Itoa(a.cfg.AILocalContext))
	}
	ctxE.SetPlaceHolder(tr("as the server loaded the model"))
	var reasonNames []string
	for _, r := range reasoningModes {
		reasonNames = append(reasonNames, reasoningName(r))
	}
	reason := widget.NewSelect(reasonNames, nil)
	reason.SetSelected(reasoningName(a.reasoning()))
	reasonWhat := widget.NewLabel(tr("Automatic: each model as it is made; OSINT takes the best tested model. With reasoning: the model thinks before it answers, which takes longer; OSINT takes gpt-oss 20B or Ministral 3 14B Reasoning (in our OSINT test they were not better than the automatic choice). Without reasoning: reasoning models are asked to answer at once, many times faster without a graphics card (models that always think, such as gpt-oss, still think a little); OSINT takes Ministral 3 14B or Gemma 4 26B A4B. The setting is for local models only."))
	reasonWhat.Wrapping = fyne.TextWrapWord
	reasonWhat.Importance = widget.LowImportance
	lkey := newDlgPassword()
	lkey.SetPlaceHolder(tr("usually none"))
	if aiLocalKey() != "" {
		lkey.SetPlaceHolder(tr("a key is stored; type a new one to replace it"))
	}
	result := widget.NewLabel("")
	result.Wrapping = fyne.TextWrapWord
	refresh := func() {
		result.SetText(tr("Asking the server…"))
		u, k := ai.NormalizeURL(url.Text), strings.TrimSpace(lkey.Text)
		if k == "" {
			k = aiLocalKey()
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			list, err := ai.ListModels(ctx, u, k)
			uiDo(func() {
				if err != nil {
					result.SetText(err.Error())
					return
				}
				localModels.Lock()
				localModels.url, localModels.list = u, list
				localModels.Unlock()
				sort.SliceStable(list, func(i, j int) bool { return list[i].Loaded && !list[j].Loaded })
				var chat, see, emb, loaded []string
				for _, m := range list {
					switch m.Kind {
					case "embeddings":
						emb = append(emb, m.ID)
					case "vlm":
						see = append(see, m.ID)
						chat = append(chat, m.ID)
					default:
						chat = append(chat, m.ID)
					}
					if m.Loaded {
						l := m.ID
						if m.Context > 0 {
							l += fmt.Sprintf(tr(" (%d tokens)"), m.Context)
						}
						loaded = append(loaded, l)
					}
				}
				lmodel.SetOptions(chat)
				osintM.SetOptions(chat)
				vision.SetOptions(see)
				embed.SetOptions(emb)
				s := fmt.Sprintf(tr("Models: %d; %d to chat with, %d see pictures, %d for search by meaning."), len(list), len(chat), len(see), len(emb))
				if len(loaded) > 0 {
					s += " " + tr("Loaded:") + " " + strings.Join(loaded, ", ")
				}
				result.SetText(s)
			})
		}()
	}
	test := func() {
		result.SetText(tr("Asking the model…"))
		u, m, k := ai.NormalizeURL(url.Text), strings.TrimSpace(lmodel.Text), strings.TrimSpace(lkey.Text)
		if k == "" {
			k = aiLocalKey()
		}
		if m == "" {
			localModels.Lock()
			m = pickLocal(localModels.list, "chat")
			localModels.Unlock()
		}
		go func() {
			start := time.Now()
			c := ai.NewLocal(ai.LocalConfig{URL: u, Model: m, Key: k})
			// a thinking model can think for a minute before its first word
			c.OnThinking = func() { uiDo(func() { result.SetText(fmt.Sprintf(tr("%s is thinking…"), m)) }) }
			reply, err := c.Ask(context.Background(), "Reply with one short sentence.", []ai.Turn{{User: true, Text: "Say hello to the user of TwinFM, a file manager."}}, "", nil)
			hint := ""
			if err == nil {
				hint = slowHint(u, k, m)
			}
			uiDo(func() {
				if err != nil {
					result.SetText(err.Error())
					return
				}
				result.SetText(fmt.Sprintf(tr("%s answered in %.1f s: %s"), m, time.Since(start).Seconds(), reply) + hint)
			})
		}()
	}
	low := func(label string, icon fyne.Resource, fn func()) *widget.Button {
		b := widget.NewButtonWithIcon(label, icon, fn)
		b.Importance = widget.LowImportance
		return b
	}
	presets := container.NewHBox(
		low("LM Studio", nil, func() { url.SetText(ai.LMStudioURL); refresh() }),
		low("Ollama", nil, func() { url.SetText(ai.OllamaURL); refresh() }),
		layout.NewSpacer(),
		low(tr("Refresh"), theme.ViewRefreshIcon(), refresh),
		low(tr("Test"), theme.MediaPlayIcon(), test))
	localBox := container.NewVBox(linfo, widget.NewForm(
		widget.NewFormItem(tr("Server"), url),
		widget.NewFormItem("", presets),
		widget.NewFormItem(tr("Model"), lmodel),
		widget.NewFormItem(tr("Pictures"), vision),
		widget.NewFormItem(tr("OSINT"), osintM),
		widget.NewFormItem(tr("Search by meaning"), embed),
		widget.NewFormItem(tr("Context, tokens"), ctxE),
		widget.NewFormItem(tr("Reasoning"), reason),
		widget.NewFormItem("", reasonWhat),
		widget.NewFormItem(tr("Key"), lkey)), result)

	listed := false
	provider.OnChanged = func(s string) {
		if s == provider.Options[1] {
			claudeBox.Hide()
			localBox.Show()
			if !listed {
				listed = true
				refresh()
			}
		} else {
			localBox.Hide()
			claudeBox.Show()
		}
	}
	if a.aiLocal() {
		provider.SetSelected(provider.Options[1])
	} else {
		provider.SetSelected(provider.Options[0])
	}
	var d *dialog.ConfirmDialog
	d = dialog.NewCustomConfirm(tr("AI settings"), tr("Save"), tr("Cancel"), container.NewVBox(provider, widget.NewSeparator(), claudeBox, localBox), func(ok bool) {
		if !ok {
			cancelled()
			return
		}
		local := provider.Selected == provider.Options[1]
		a.cfg.AIProvider = ""
		if local {
			a.cfg.AIProvider = "local"
		}
		m := strings.TrimSpace(model.Text)
		if m == ai.DefaultModel {
			m = ""
		}
		a.cfg.AIModel = m
		a.cfg.AILocalURL = strings.TrimSpace(url.Text)
		if ai.NormalizeURL(a.cfg.AILocalURL) == ai.LMStudioURL {
			a.cfg.AILocalURL = ""
		}
		a.cfg.AILocalModel = strings.TrimSpace(lmodel.Text)
		a.cfg.AILocalVision = strings.TrimSpace(vision.Text)
		a.cfg.AILocalOSINT = strings.TrimSpace(osintM.Text)
		a.cfg.AILocalEmbed = strings.TrimSpace(embed.Text)
		a.cfg.AILocalContext, _ = strconv.Atoi(strings.TrimSpace(ctxE.Text))
		for _, r := range reasoningModes {
			if reasoningName(r) == reason.Selected {
				a.cfg.AILocalReasoning, a.cfg.AILocalNoThink = r, r == "off"
			}
		}
		_ = a.cfg.Save()
		if k := strings.TrimSpace(lkey.Text); k != "" {
			_ = keyring.Set(keyringService, keyringLocal, k)
		}
		if k := strings.TrimSpace(key.Text); k != "" {
			if err := keyring.Set(keyringService, keyringUser, k); err != nil {
				cancelled()
				a.showError(errors.New(tr("The system keyring is not available, so the key cannot be stored. Set ANTHROPIC_API_KEY instead.") + "\n\n" + err.Error()))
				return
			}
		} else if forget.Checked {
			_ = keyring.Delete(keyringService, keyringUser)
		}
		a.setAIName()
		if local {
			go a.probeLocal(context.Background())
		}
		if then != nil && (local || aiCredentials()) {
			then()
			return
		}
		cancelled()
	}, a.win)
	key.onEnter = func() { d.Confirm() }
	key.onEsc = func() { d.Dismiss() }
	for _, e := range []*dlgEntry{url, ctxE, lkey} {
		e.onEsc = func() { d.Dismiss() }
	}
	for _, e := range []*dlgSelectEntry{model, lmodel, vision, osintM, embed} {
		e.onEsc = func() { d.Dismiss() }
	}
	url.onEnter = refresh
	d.Resize(fyne.NewSize(680, 0))
	showDialog(a.win, d)
	if a.aiLocal() {
		a.win.Canvas().Focus(url)
	} else {
		a.win.Canvas().Focus(key)
	}
}

// slowHint says when much of the model sits in main memory instead of the
// graphics card's (Ollama tells it), which makes it many times slower:
// usually its context is set too large for the card.
// slowHintOS is the system the hint is written for (a test changes it).
var slowHintOS = runtime.GOOS

func slowHint(url, key, model string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ms, err := ai.ListModels(ctx, url, key)
	if err != nil {
		return ""
	}
	for _, x := range ms {
		if x.ID == model && x.InRAM > 0.25 {
			h := "\n\n" + fmt.Sprintf(tr("%.0f%% of the model is in main memory, not on the graphics card, which makes it slow. Its context is %d tokens: lower the context length in the server's settings (Ollama: Settings → Context length), or pick a smaller model."), x.InRAM*100, x.Context)
			if slowHintOS == "linux" {
				h += "\n\n" + tr("Ollama on Linux has no settings window. For the system service run `sudo systemctl edit ollama`, add under [Service]:\n\nEnvironment=\"OLLAMA_CONTEXT_LENGTH=16384\"\nEnvironment=\"OLLAMA_FLASH_ATTENTION=1\"\nEnvironment=\"OLLAMA_KV_CACHE_TYPE=q8_0\"\n\nthen `sudo systemctl restart ollama`. For `ollama serve` started by hand, set the same variables before it.")
			}
			return h
		}
	}
	return ""
}

// reasoning is the local models' reasoning mode: "" automatic, "on", "off".
func (a *App) reasoning() string {
	if r := a.cfg.AILocalReasoning; r != "" {
		return r
	}
	if a.cfg.AILocalNoThink {
		return "off"
	}
	return ""
}

// reasoningName names a reasoning mode in the interface.
func reasoningName(r string) string {
	switch r {
	case "on":
		return tr("with reasoning")
	case "off":
		return tr("without reasoning")
	}
	return tr("automatic")
}

var reasoningModes = []string{"", "on", "off"}

// aiWatchers are told when the AI or its reasoning mode changes.
var aiWatchers = map[*int]func(){}

func (a *App) watchAI(fn func()) (stop func()) {
	k := new(int)
	aiWatchers[k] = fn
	return func() { delete(aiWatchers, k) }
}

func (a *App) aiChanged(note string) {
	_ = a.cfg.Save()
	a.setAIName()
	for _, fn := range aiWatchers {
		fn()
	}
	a.setStatusNote(note)
}

// aiNow says which AI answers now.
func (a *App) aiNow() string {
	if a.aiLocal() {
		return fmt.Sprintf(tr("AI: the local model (%s), reasoning: %s"), a.aiModel(), reasoningName(a.reasoning()))
	}
	return fmt.Sprintf(tr("AI: Claude (%s) through the Anthropic API"), a.aiModel())
}

// toggleAIProvider switches between Claude and the local model server.
func (a *App) toggleAIProvider() {
	if a.aiLocal() {
		a.cfg.AIProvider = ""
	} else {
		a.cfg.AIProvider = "local"
	}
	a.aiChanged(a.aiNow())
}

// setReasoning sets the local models' reasoning mode.
func (a *App) setReasoning(r string) {
	a.cfg.AILocalReasoning = r
	a.cfg.AILocalNoThink = r == "off"
	a.aiChanged(a.aiNow())
}

// cycleReasoning goes automatic → with → without reasoning.
func (a *App) cycleReasoning() {
	cur := a.reasoning()
	for i, r := range reasoningModes {
		if r == cur {
			a.setReasoning(reasoningModes[(i+1)%len(reasoningModes)])
			return
		}
	}
	a.setReasoning("")
}
