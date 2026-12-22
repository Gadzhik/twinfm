//go:build !windows

package platform

import (
	"bufio"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// freedesktop icon theme lookup: extension -> MIME type -> icon name -> file.

type iconDB struct {
	extMime map[string]string // "pdf" -> "application/pdf"
	generic map[string]string // mime -> generic icon name
	files   map[string]string // icon name -> best file path
	scores  map[string]float64
}

var (
	icons     *iconDB
	iconsOnce sync.Once
	iconsMu   sync.RWMutex
)

// WarmIcons builds the icon index in the background and calls done when ready.
func WarmIcons(done func()) {
	go func() {
		iconsOnce.Do(func() {
			db := buildIconDB()
			iconsMu.Lock()
			icons = db
			iconsMu.Unlock()
		})
		if done != nil {
			done()
		}
	}()
}

// themeOverride is the icon theme chosen in TwinFM's settings ("" the
// system's).
var themeOverride string

// SetIconTheme uses the installed icon theme name instead of the
// system's ("" back to the system's); ReloadIcons then reads it.
func SetIconTheme(name string) {
	iconsMu.Lock()
	themeOverride = name
	iconsMu.Unlock()
}

// ReloadIcons builds the icon index again (another theme) and calls done.
func ReloadIcons(done func()) {
	go func() {
		db := buildIconDB()
		iconsMu.Lock()
		icons = db
		iconsMu.Unlock()
		if done != nil {
			done()
		}
	}()
}

// IconThemes lists the installed icon themes that have icons for files
// (not cursor themes), by name, sorted.
func IconThemes() []string {
	seen := map[string]bool{}
	var out []string
	for _, b := range iconBaseDirs() {
		es, _ := os.ReadDir(b)
		for _, e := range es {
			n := e.Name()
			if seen[n] || n == "hicolor" || n == "default" || !e.IsDir() {
				continue
			}
			d := filepath.Join(b, n)
			if _, err := os.Stat(filepath.Join(d, "index.theme")); err != nil {
				continue
			}
			files := false
			for _, sub := range []string{"places", "mimetypes"} {
				if m, _ := filepath.Glob(filepath.Join(d, "*", sub)); len(m) > 0 {
					files = true
				}
				if m, _ := filepath.Glob(filepath.Join(d, sub, "*")); len(m) > 0 {
					files = true
				}
			}
			if files {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	return out
}

func iconThemeName() string {
	iconsMu.RLock()
	o := themeOverride
	iconsMu.RUnlock()
	if o != "" {
		return o
	}
	if out, err := exec.Command("gsettings", "get", "org.gnome.desktop.interface", "icon-theme").Output(); err == nil {
		if n := strings.Trim(strings.TrimSpace(string(out)), "'\""); n != "" {
			return n
		}
	}
	home, _ := os.UserHomeDir()
	for _, f := range []string{".config/gtk-4.0/settings.ini", ".config/gtk-3.0/settings.ini"} {
		data, err := os.ReadFile(filepath.Join(home, f))
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(data), "\n") {
			if k, v, ok := strings.Cut(l, "="); ok && strings.TrimSpace(k) == "gtk-icon-theme-name" {
				return strings.Trim(strings.TrimSpace(v), "\"")
			}
		}
	}
	return "Adwaita"
}

func iconBaseDirs() []string {
	home, _ := os.UserHomeDir()
	dirs := []string{filepath.Join(home, ".local/share/icons"), filepath.Join(home, ".icons")}
	xdg := os.Getenv("XDG_DATA_DIRS")
	if xdg == "" {
		xdg = "/usr/local/share:/usr/share"
	}
	for _, d := range strings.Split(xdg, ":") {
		dirs = append(dirs, filepath.Join(d, "icons"))
	}
	return append(dirs, "/usr/share/pixmaps")
}

func themeInherits(dir string) []string {
	data, err := os.ReadFile(filepath.Join(dir, "index.theme"))
	if err != nil {
		return nil
	}
	for _, l := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok && strings.TrimSpace(k) == "Inherits" {
			var out []string
			for _, t := range strings.Split(v, ",") {
				if t = strings.TrimSpace(t); t != "" {
					out = append(out, t)
				}
			}
			return out
		}
	}
	return nil
}

var sizeRe = regexp.MustCompile(`^(\d+)x\d+(@(\d)x)?$`)

// sizeScore: lower is better. We want crisp ~32-48px bitmaps (HiDPI friendly).
func sizeScore(dirName string) float64 {
	if dirName == "scalable" {
		return 40 // SVGs work but complex ones may render imperfectly
	}
	m := sizeRe.FindStringSubmatch(dirName)
	if m == nil {
		return 100
	}
	sz, _ := strconv.Atoi(m[1])
	scale := 1
	if m[3] != "" {
		scale, _ = strconv.Atoi(m[3])
	}
	return math.Abs(float64(sz*scale) - 48)
}

func buildIconDB() *iconDB {
	db := &iconDB{extMime: map[string]string{}, generic: map[string]string{},
		files: map[string]string{}, scores: map[string]float64{}}
	// MIME globs: weight:mime:glob
	weights := map[string]int{}
	if f, err := os.Open("/usr/share/mime/globs2"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			parts := strings.SplitN(sc.Text(), ":", 4)
			if len(parts) < 3 || strings.HasPrefix(parts[0], "#") {
				continue
			}
			w, _ := strconv.Atoi(parts[0])
			glob := parts[2]
			if !strings.HasPrefix(glob, "*.") || strings.ContainsAny(glob[2:], "*?[") {
				continue
			}
			ext := strings.ToLower(glob[2:])
			if w > weights[ext] || db.extMime[ext] == "" {
				weights[ext] = w
				db.extMime[ext] = parts[1]
			}
		}
		f.Close()
	}
	if data, err := os.ReadFile("/usr/share/mime/generic-icons"); err == nil {
		for _, l := range strings.Split(string(data), "\n") {
			if m, icon, ok := strings.Cut(l, ":"); ok {
				db.generic[m] = icon
			}
		}
	}
	// theme chain: theme, its parents (depth-first), hicolor
	var chain []string
	seen := map[string]bool{}
	var add func(name string)
	add = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, b := range iconBaseDirs() {
			d := filepath.Join(b, name)
			if fi, err := os.Stat(d); err == nil && fi.IsDir() {
				chain = append(chain, d)
				for _, p := range themeInherits(d) {
					add(p)
				}
				break
			}
		}
	}
	add(iconThemeName())
	add("Adwaita")
	add("hicolor")
	// index: earlier themes win; inside a theme the best size wins
	for ti, dir := range chain {
		penalty := float64(ti) * 1000
		sizes, _ := os.ReadDir(dir)
		for _, sd := range sizes {
			if !sd.IsDir() {
				continue
			}
			score := sizeScore(sd.Name()) + penalty
			ctxs, _ := os.ReadDir(filepath.Join(dir, sd.Name()))
			for _, cd := range ctxs {
				switch cd.Name() {
				case "mimetypes", "places", "devices", "apps":
				default:
					continue
				}
				files, _ := os.ReadDir(filepath.Join(dir, sd.Name(), cd.Name()))
				for _, f := range files {
					n := f.Name()
					ext := filepath.Ext(n)
					if ext != ".png" && ext != ".svg" {
						continue
					}
					name := strings.TrimSuffix(n, ext)
					if strings.HasSuffix(name, "-symbolic") {
						continue
					}
					if old, ok := db.scores[name]; !ok || score < old {
						db.scores[name] = score
						db.files[name] = filepath.Join(dir, sd.Name(), cd.Name(), n)
					}
				}
			}
		}
	}
	return db
}

var specialDirs = map[string]string{
	"desktop": "user-desktop", "documents": "folder-documents", "downloads": "folder-download",
	"music": "folder-music", "pictures": "folder-pictures", "videos": "folder-videos",
	"templates": "folder-templates", "public": "folder-publicshare", ".git": "folder-git",
	"projects": "folder-development", "work": "folder-development",
}

// IconFor returns icon file data for a file name, plus a cache key.
// ok is false while the index is not ready or nothing suitable exists.
// knownNames are files whose extension would give the wrong icon
// (go.mod is not a tracker module).
var knownNames = map[string]string{
	"go.mod": "text-x-script", "go.sum": "text-x-generic", "go.work": "text-x-script",
	"makefile": "text-x-makefile", "dockerfile": "text-x-script", "license": "text-x-copying",
}

func IconFor(name string, isDir bool) (data []byte, key string, ok bool) {
	iconsMu.RLock()
	db := icons
	iconsMu.RUnlock()
	if db == nil {
		return nil, "", false
	}
	var cands []string
	if isDir {
		if s, ok := specialDirs[strings.ToLower(name)]; ok {
			cands = append(cands, s)
		}
		cands = append(cands, "folder", "inode-directory")
	} else {
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		if strings.HasSuffix(strings.ToLower(name), ".tar.gz") {
			ext = "gz"
		}
		if m := knownNames[strings.ToLower(name)]; m != "" {
			cands = append(cands, m)
		} else if m := db.extMime[ext]; m != "" {
			cands = append(cands, strings.ReplaceAll(m, "/", "-"))
			if g := db.generic[m]; g != "" {
				cands = append(cands, g)
			}
			top, _, _ := strings.Cut(m, "/")
			cands = append(cands, top+"-x-generic")
		}
		cands = append(cands, "text-x-generic", "unknown")
	}
	for _, c := range cands {
		if p, found := db.files[c]; found {
			if b := readIconCached(p); b != nil {
				return b, p, true
			}
		}
	}
	return nil, "", false
}

var (
	iconData   = map[string][]byte{}
	iconDataMu sync.Mutex
)

func readIconCached(p string) []byte {
	iconDataMu.Lock()
	defer iconDataMu.Unlock()
	if b, ok := iconData[p]; ok {
		return b
	}
	b, err := os.ReadFile(p)
	if err != nil {
		b = nil
	}
	iconData[p] = b
	return b
}
