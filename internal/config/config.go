// Package config stores user settings in the OS config directory.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"twinfm/internal/flows"
	"twinfm/internal/rules"
	"twinfm/internal/vfs"
)

// Tunnel is an SSH port forwarding the user added (those of
// ~/.ssh/config are read from there).
type Tunnel struct {
	Host   string `json:"host"` // an alias of ~/.ssh/config or user@host[:port]
	Kind   string `json:"kind"` // "L" or "R"
	Bind   string `json:"bind"`
	Target string `json:"target"`
}

// Versions: earlier versions of the files in some folders.
type Versions struct {
	On       bool     `json:"on,omitempty"`
	Roots    []string `json:"roots,omitempty"`
	Exclude  []string `json:"exclude,omitempty"`   // nil = the default
	Store    string   `json:"store,omitempty"`     // where they are kept; "" = this computer's data folder
	Interval int      `json:"interval,omitempty"`  // minutes between looks; 0 = 10
	MaxFile  int      `json:"max_file,omitempty"`  // MiB; larger files are not kept; 0 = 100
	KeepDays int      `json:"keep_days,omitempty"` // 0 = 365
	SpaceGiB int      `json:"space_gib,omitempty"` // 0 = no limit
}

// LocalSend: files to and from the LocalSend app on phones and computers
// of the same network.
type LocalSend struct {
	On    bool   `json:"on,omitempty"`    // seen and offered files while TwinFM runs, not only while its window is open
	Name  string `json:"name,omitempty"`  // "" = the computer's name
	Inbox string `json:"inbox,omitempty"` // "" = Downloads
	Plain bool   `json:"plain,omitempty"` // without encryption (as LocalSend's "Encryption" off)
}

// Chronicle is the journal of changes in some folders.
type Chronicle struct {
	On       bool     `json:"on,omitempty"`
	Roots    []string `json:"roots,omitempty"`
	Exclude  []string `json:"exclude,omitempty"`  // folder names (or paths under a root) left out; nil = the default
	Interval int      `json:"interval,omitempty"` // minutes between looks; 0 = 5
}

// Peers are this computer's side of TwinFM to TwinFM: what it shares,
// who may open it, and the computers it opens. Its key is in the keyring.
type Peers struct {
	Name    string      `json:"name,omitempty"` // as the others see it; "" = the host name
	Port    int         `json:"port,omitempty"` // 0 = peer.DefaultPort
	On      bool        `json:"on,omitempty"`   // sharing, also at the next start
	Shares  []PeerShare `json:"shares,omitempty"`
	Allowed []PeerKey   `json:"allowed,omitempty"` // may open the shares
	Known   []PeerKey   `json:"known,omitempty"`   // opened from here
	Relay   string      `json:"relay,omitempty"`   // host:port of a twinfm-relay (its password is in the keyring)
	// WebHTTPS: phone access over HTTPS (a self-signed certificate)
	WebHTTPS bool `json:"web_https,omitempty"`
}

// PeerShare is a folder shared with the allowed computers.
type PeerShare struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	ReadOnly bool   `json:"read_only,omitempty"`
}

// PeerKey is a paired computer: its public key, name and address.
type PeerKey struct {
	Key   string    `json:"key"`
	Name  string    `json:"name"`
	Addr  string    `json:"addr,omitempty"`
	Added time.Time `json:"added"`
}

// Bookmark is a saved location. Remote bookmarks reference a connection by name.
type Bookmark struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Conn string `json:"conn,omitempty"`
}

// UserCommand is a custom shell command bound to keys / shown in the menu.
// Placeholders: %p current folder, %n name under cursor, %f its full path,
// %s selected full paths (quoted), %o other panel folder, %O other panel cursor path.
type UserCommand struct {
	Name    string `json:"name"`
	Keys    string `json:"keys,omitempty"`
	Command string `json:"command"`
	Mode    string `json:"mode"` // "terminal" (embedded), "output" (show output), "background"
}

// TabState is persisted for restoring tabs on start (local tabs only).
type TabState struct {
	Path  string `json:"path"`
	Smart string `json:"smart,omitempty"` // the smart folder shown, by name
}

// RecentFile is a file opened from TwinFM: its local path, when, and how
// (open, view, edit).
type RecentFile struct {
	Path string    `json:"path"`
	At   time.Time `json:"at"`
	How  string    `json:"how"`
}

// RecentMax is how many recent files are kept.
const RecentMax = 50

// SmartFolder is a saved search: the files below Root that meet Query
// (see the smart folders in the guide), shown in a panel as one list.
type SmartFolder struct {
	Name  string `json:"name"`
	Root  string `json:"root"`
	Query string `json:"query"`
}

// PanelState is persisted per panel.
type PanelState struct {
	Tabs     []TabState `json:"tabs"`
	Active   int        `json:"active"`
	SortMode int        `json:"sort_mode"`
	SortDesc bool       `json:"sort_desc"`
}

// Session is a named set of the tabs of both panels (Alt+S); Focus is
// the panel that was active.
type Session struct {
	Name  string     `json:"name"`
	Left  PanelState `json:"left"`
	Right PanelState `json:"right"`
	Focus int        `json:"focus"`
	Saved time.Time  `json:"saved"`
}

// Config is the full settings file.
type Config struct {
	Bookmarks    []Bookmark        `json:"bookmarks"`
	Sessions     []Session         `json:"sessions,omitempty"`
	Hotkeys      map[string]string `json:"hotkeys,omitempty"` // action id -> "Ctrl+T, F5" (overrides)
	UserCommands []UserCommand     `json:"user_commands,omitempty"`
	Connections  []vfs.ConnParams  `json:"connections"`
	Tunnels      []Tunnel          `json:"tunnels,omitempty"`
	Peers        Peers             `json:"peers"` // other computers with TwinFM
	Chronicle    Chronicle         `json:"chronicle"`
	Versions     Versions          `json:"versions"`
	LocalSend    LocalSend         `json:"localsend"`
	Rules        []rules.Rule      `json:"rules,omitempty"` // folder rules
	Flows        []flows.Flow      `json:"flows,omitempty"` // scenarios
	Left         PanelState        `json:"left"`
	Right        PanelState        `json:"right"`
	ShowHidden   bool              `json:"show_hidden"`
	TagWords     []string          `json:"tag_words,omitempty"`     // word tags offered in Tags… (colours are always there)
	MusicPattern string            `json:"music_pattern,omitempty"` // names ⇄ tags, e.g. "[track] [artist] - [title]"
	SmartFolders []SmartFolder     `json:"smart_folders,omitempty"`
	HideGit      bool              `json:"hide_git,omitempty"` // no git colours / branch in local folders
	RclonePath   string            `json:"rclone_path,omitempty"`
	ResticPath   string            `json:"restic_path,omitempty"`  // "" = restic on PATH
	ResticRepos  []string          `json:"restic_repos,omitempty"` // opened repositories, newest first (never their passwords)
	AIModel      string            `json:"ai_model,omitempty"`     // "" = ai.DefaultModel
	AISendOK     bool              `json:"ai_send_ok,omitempty"`   // do not ask before sending files to Claude
	// a local model server (LM Studio, Ollama…) instead of Claude
	OCRLangs          string   `json:"ocr_langs,omitempty"`           // tesseract's languages, "eng+rus"
	AIProvider        string   `json:"ai_provider,omitempty"`         // "" = Claude, "local"
	AILocalURL        string   `json:"ai_local_url,omitempty"`        // "" = LM Studio's
	AILocalModel      string   `json:"ai_local_model,omitempty"`      // "" = the loaded one
	AILocalVision     string   `json:"ai_local_vision,omitempty"`     // for pictures; "" = AILocalModel
	AILocalEmbed      string   `json:"ai_local_embed,omitempty"`      // for search by meaning; "" = the first embedding model
	AILocalOSINT      string   `json:"ai_local_osint,omitempty"`      // for OSINT; "" = the best tested one the server has
	AIGuideModel      string   `json:"ai_guide_model,omitempty"`      // for guides from links (translation); "" = AILocalModel
	AILocalContext    int      `json:"ai_local_context,omitempty"`    // tokens; 0 = as the server says
	AILocalNoThink    bool     `json:"ai_local_no_think,omitempty"`   // ask reasoning models to answer at once (kept with AILocalReasoning "off")
	AILocalReasoning  string   `json:"ai_local_reasoning,omitempty"`  // "" automatic, "on" with reasoning, "off" without
	Language          string   `json:"language,omitempty"`            // "" = English, "ru", "system" = the system's
	Theme             string   `json:"theme"`                         // "dark", "light", "" = system
	UIFont            string   `json:"ui_font,omitempty"`             // "" = Noto Sans Medium (built in), "thin" = Fyne's Noto Sans Regular, else a .ttf/.otf file
	TextSize          float32  `json:"text_size,omitempty"`           // the interface's text, 0 = 14
	EditorTextSize    float32  `json:"editor_text_size,omitempty"`    // the built-in editor's and the viewer's text, 0 = TextSize
	EditorLineSpacing float32  `json:"editor_line_spacing,omitempty"` // between their lines, stored +1 (0 = 8)
	UseTrash          bool     `json:"use_trash"`
	ConfirmDelete     bool     `json:"confirm_delete"`
	WindowW           float32  `json:"window_w"`
	WindowH           float32  `json:"window_h"`
	Split             float64  `json:"split"`
	MDMode            string   `json:"md_mode,omitempty"`          // edit, split, read
	Editor            string   `json:"editor,omitempty"`           // external editor command; "" = built-in
	EditorMode        string   `json:"editor_mode,omitempty"`      // auto, panel (embedded terminal), window
	PluginsOff        []string `json:"plugins_disabled,omitempty"` // plugin file names (without .js) that are not run
	TermShell         string   `json:"term_shell,omitempty"`
	TermSplit         float64  `json:"term_split"`
	ClassicIcons      bool     `json:"classic_icons"` // built-in icons instead of the system theme
	// IconSet: "" the system's icon theme, "colour" or "mono" TwinFM's own;
	// IconTheme names an installed icon theme to use instead of the
	// system's (Linux)
	IconSet   string `json:"icon_set,omitempty"`
	IconTheme string `json:"icon_theme,omitempty"`
	// Highlight is how the active panel is marked ("" violet bar);
	// HighlightColor overrides its colour: "#rrggbb", "accent" the theme's
	Highlight      string `json:"highlight,omitempty"`
	HighlightColor string `json:"highlight_color,omitempty"`
	CheckUpdates   bool   `json:"check_updates"` // ask GitHub for a new release at start (once a day)
	// AddressService is the Nominatim server asked for a photo's address
	// in OSINT: "" OpenStreetMap's own, "off" none (its policy wants the
	// server switchable without an update)
	AddressService string    `json:"address_service,omitempty"`
	UpdateChecked  time.Time `json:"update_checked,omitempty"`

	// Recent: the files last opened, viewed or edited from TwinFM, the
	// newest first (at most RecentMax); RecentOff keeps no list.
	Recent    []RecentFile `json:"recent,omitempty"`
	RecentOff bool         `json:"recent_off,omitempty"`
	// WatermarkText: the text last put on pictures and PDFs
	WatermarkText string `json:"watermark_text,omitempty"`
	// LowSpaceOff: no warning when a drive is almost full
	LowSpaceOff bool `json:"low_space_off,omitempty"`
	// TextIndexes: the folders with a word index (Ctrl+Alt+W); a search
	// below one of them uses it
	TextIndexes []string `json:"text_indexes,omitempty"`
	// Sections: the menu's sections of commands shown (true) or hidden;
	// nil in a settings file from before them: all shown
	Sections map[string]bool `json:"sections,omitempty"`
	// Fresh: there was no settings file yet (a first start)
	Fresh bool `json:"-"`

	mu   sync.Mutex
	path string
}

// Dir returns the config directory.
func Dir() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "twinfm")
}

// OSINTWatchDir is where the OSINT panel keeps its watched targets:
// next to the config file.
func (c *Config) OSINTWatchDir() string {
	if c.path == "" {
		return filepath.Join(Dir(), "osint-watch")
	}
	return filepath.Join(filepath.Dir(c.path), "osint-watch")
}

// LocalSendCert is the file with this computer's LocalSend certificate
// and key: next to the config file.
func (c *Config) LocalSendCert() string {
	if c.path == "" {
		return filepath.Join(Dir(), "localsend.pem")
	}
	return filepath.Join(filepath.Dir(c.path), "localsend.pem")
}

// IntegrityDir is where the integrity baselines are kept: next to the
// config file.
func (c *Config) IntegrityDir() string {
	if c.path == "" {
		return filepath.Join(Dir(), "integrity")
	}
	return filepath.Join(filepath.Dir(c.path), "integrity")
}

// QuarantineDir is where quarantined files are kept: next to the config
// file.
func (c *Config) QuarantineDir() string {
	if c.path == "" {
		return filepath.Join(Dir(), "quarantine")
	}
	return filepath.Join(filepath.Dir(c.path), "quarantine")
}

// DecoysFile is the list of decoy files: next to the config file.
func (c *Config) DecoysFile() string {
	if c.path == "" {
		return filepath.Join(Dir(), "decoys.json")
	}
	return filepath.Join(filepath.Dir(c.path), "decoys.json")
}

// LANFile remembers the devices seen on the local network.
func (c *Config) LANFile() string {
	if c.path == "" {
		return filepath.Join(Dir(), "lan.json")
	}
	return filepath.Join(filepath.Dir(c.path), "lan.json")
}

// PluginDir is where plugins (*.js) live: next to the config file.
func (c *Config) PluginDir() string {
	if c.path == "" {
		return filepath.Join(Dir(), "plugins")
	}
	return filepath.Join(filepath.Dir(c.path), "plugins")
}

// Load reads the config or returns defaults.
func Load() *Config { return LoadFrom(filepath.Join(Dir(), "config.json")) }

// LoadFrom reads the config from a specific file.
// Path is the settings file.
func (c *Config) Path() string { return c.path }

func LoadFrom(path string) *Config {
	c := &Config{UseTrash: true, ConfirmDelete: true, WindowW: 1280, WindowH: 800, Split: 0.5}
	c.path = path
	if data, err := os.ReadFile(c.path); err == nil {
		_ = json.Unmarshal(data, c)
	} else {
		c.Fresh = true
	}
	if len(c.Bookmarks) == 0 {
		home := vfs.HomeDir()
		c.Bookmarks = []Bookmark{{Name: "Home", Path: home}}
		for _, d := range []string{"Desktop", "Documents", "Downloads", "Pictures"} {
			p := vfs.FromOS(filepath.Join(filepath.FromSlash(home), d))
			if fi, err := os.Stat(filepath.FromSlash(p)); err == nil && fi.IsDir() {
				c.Bookmarks = append(c.Bookmarks, Bookmark{Name: d, Path: p})
			}
		}
	}
	return c
}

// Save writes the config atomically.
func (c *Config) Save() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}
