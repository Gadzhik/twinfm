// Package plugins runs TwinFM plugins: JavaScript files (ES5.1+ with many
// ES6 features, run by goja, so nothing has to be installed) that add
// commands and file previewers through the global `twinfm` object.
package plugins

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"

	"twinfm/internal/platform"
)

// EntryInfo describes a file for plugins.
type EntryInfo struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	IsDir   bool   `json:"isDir"`
	ModTime int64  `json:"modTime"` // unix milliseconds
}

// PanelInfo is a panel's state as plugins see it. Paths are native local
// paths when Local is true, otherwise display addresses (sftp://…).
type PanelInfo struct {
	Dir      string      `json:"dir"`
	Local    bool        `json:"local"`
	Cursor   string      `json:"cursor"`   // full path of the item under the cursor ("" for ..)
	Selected []string    `json:"selected"` // selected items, or the cursor item
	Files    []EntryInfo `json:"files"`
}

// Host is what the file manager offers to plugins. Methods may be called
// from plugin goroutines; the UI implementation hops to the UI thread.
type Host interface {
	Panel(other bool) PanelInfo
	Message(title, text string)
	ShowText(title, text string, markdown bool)
	Prompt(title, label, def string) (string, bool) // blocks until answered
	Confirm(title, text string) bool                // blocks until answered
	Refresh()
	Navigate(path string) error
	Select(names []string)
	Status(text string)
	SetClipboard(text string)
}

// Command is an action a plugin adds (menu, hotkeys).
type Command struct {
	ID     string // unique: plugin/command
	Title  string
	Keys   string
	plugin *Plugin
	fn     goja.Callable
}

// Previewer renders files with given extensions.
type Previewer struct {
	Exts   []string
	plugin *Plugin
	fn     goja.Callable
}

// Preview is a previewer's result.
type Preview struct {
	Text     string
	Markdown string
	Image    []byte // PNG/JPEG data
	Title    string
	Plugin   string // name of the plugin that made it
}

// Plugin is one loaded script.
type Plugin struct {
	Name        string
	Version     string
	Description string
	File        string
	Disabled    bool
	Err         error // load error
	Commands    []*Command
	Previewers  []*Previewer

	mu    sync.Mutex // one call into the runtime at a time
	rt    *goja.Runtime
	logMu sync.Mutex
	log   []string
	key   string // file name without extension: stable id
}

// Log returns the plugin's console output (last lines).
func (p *Plugin) Log() []string {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	return append([]string(nil), p.log...)
}

func (p *Plugin) logf(format string, args ...any) {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	line := time.Now().Format("15:04:05 ") + fmt.Sprintf(format, args...)
	p.log = append(p.log, line)
	if len(p.log) > 200 {
		p.log = p.log[len(p.log)-200:]
	}
}

// Manager holds the loaded plugins.
type Manager struct {
	Dir     string
	Host    Host
	Plugins []*Plugin
}

// Load (re)reads every *.js file in m.Dir; disabled names are listed but not run.
func (m *Manager) Load(disabled map[string]bool) error {
	m.Plugins = nil
	files, err := filepath.Glob(filepath.Join(m.Dir, "*.js"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	for _, f := range files {
		key := strings.TrimSuffix(filepath.Base(f), ".js")
		p := &Plugin{File: f, key: key, Name: key}
		m.Plugins = append(m.Plugins, p)
		if disabled[key] {
			p.Disabled = true
			continue
		}
		p.Err = m.load(p)
	}
	return nil
}

// Key is the plugin's stable id (its file name).
func (p *Plugin) Key() string { return p.key }

func (m *Manager) load(p *Plugin) (err error) {
	src, err := os.ReadFile(p.File)
	if err != nil {
		return err
	}
	rt := goja.New()
	rt.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))
	p.rt = rt
	m.installAPI(p)
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	timer := time.AfterFunc(5*time.Second, func() { rt.Interrupt("plugin took too long to load") })
	defer timer.Stop()
	if _, err := rt.RunScript(filepath.Base(p.File), string(src)); err != nil {
		return jsError(err)
	}
	return nil
}

func jsError(err error) error {
	var ex *goja.Exception
	if errors.As(err, &ex) {
		// "message\n at file.js:3:5(12)": drop TwinFM's own (native) frames
		var lines []string
		for _, l := range strings.Split(strings.TrimSpace(ex.String()), "\n") {
			if strings.Contains(l, "(native)") {
				continue
			}
			l = strings.TrimPrefix(l, "GoError: ")
			lines = append(lines, strings.TrimSpace(l))
		}
		return errors.New(strings.Join(lines, "\n"))
	}
	var ie *goja.InterruptedError
	if errors.As(err, &ie) {
		return fmt.Errorf("stopped: %v", ie.Value())
	}
	return err
}

// Commands lists the commands of enabled, working plugins.
func (m *Manager) Commands() []*Command {
	var out []*Command
	for _, p := range m.Plugins {
		if !p.Disabled && p.Err == nil {
			out = append(out, p.Commands...)
		}
	}
	return out
}

// Command finds a command by id.
func (m *Manager) Command(id string) *Command {
	for _, c := range m.Commands() {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// Plugin returns the command's plugin.
func (c *Command) Plugin() *Plugin { return c.plugin }

// Run executes a command (call it off the UI thread).
func (m *Manager) Run(c *Command) (err error) {
	p := c.plugin
	p.mu.Lock()
	defer p.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: %v", c.Title, r)
		}
	}()
	ctx := p.rt.ToValue(map[string]any{"panel": m.Host.Panel(false), "other": m.Host.Panel(true)})
	if _, err := c.fn(goja.Undefined(), ctx); err != nil {
		err = jsError(err)
		p.logf("error: %v", err)
		return fmt.Errorf("%s: %w", c.Title, err)
	}
	return nil
}

// HasPreviewer reports whether an enabled plugin previews this file name.
func (m *Manager) HasPreviewer(name string) bool { return m.previewer(name) != nil }

func (m *Manager) previewer(name string) *Previewer {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	low := strings.ToLower(name)
	for _, p := range m.Plugins {
		if p.Disabled || p.Err != nil {
			continue
		}
		for _, pv := range p.Previewers {
			for _, e := range pv.Exts {
				if e == ext || (strings.Contains(e, ".") && strings.HasSuffix(low, "."+e)) || e == low {
					return pv
				}
			}
		}
	}
	return nil
}

// Preview asks the matching previewer to render a local file.
func (m *Manager) Preview(ctx context.Context, path string) (res Preview, ok bool, err error) {
	pv := m.previewer(filepath.Base(path))
	if pv == nil {
		return res, false, nil
	}
	p := pv.plugin
	res.Plugin = p.Name
	p.mu.Lock()
	defer p.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	stop := context.AfterFunc(ctx, func() { p.rt.Interrupt("cancelled") })
	defer stop()
	timer := time.AfterFunc(10*time.Second, func() { p.rt.Interrupt("preview took too long") })
	defer timer.Stop()
	defer p.rt.ClearInterrupt()
	file := map[string]any{"path": path, "name": filepath.Base(path), "ext": strings.TrimPrefix(filepath.Ext(path), ".")}
	if st, e := os.Stat(path); e == nil {
		file["size"] = st.Size()
	}
	v, err := pv.fn(goja.Undefined(), p.rt.ToValue(file))
	if err != nil {
		err = jsError(err)
		p.logf("preview %s: %v", filepath.Base(path), err)
		return res, true, fmt.Errorf("%s: %w", p.Name, err)
	}
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return res, false, nil // the plugin declined
	}
	if s, isStr := v.Export().(string); isStr {
		res.Text = s
		return res, true, nil
	}
	o := v.ToObject(p.rt)
	str := func(k string) string {
		if x := o.Get(k); x != nil && !goja.IsUndefined(x) && !goja.IsNull(x) {
			return x.String()
		}
		return ""
	}
	res.Text, res.Markdown, res.Title = str("text"), str("markdown"), str("title")
	if img := str("image"); img != "" {
		res.Image, err = os.ReadFile(img)
		if err != nil {
			return res, true, err
		}
	}
	if b64 := str("imageBase64"); b64 != "" {
		res.Image, err = base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return res, true, err
		}
	}
	return res, true, nil
}

// ---------------------------------------------------------------- API

func (m *Manager) installAPI(p *Plugin) {
	rt := p.rt
	tw := rt.NewObject()
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	throw := func(format string, args ...any) {
		panic(rt.NewGoError(fmt.Errorf(format, args...)))
	}
	callable := func(v goja.Value, what string) goja.Callable {
		fn, ok := goja.AssertFunction(v)
		if !ok {
			throw("%s must be a function", what)
		}
		return fn
	}
	getStr := func(o *goja.Object, k string) string {
		if v := o.Get(k); v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
			return v.String()
		}
		return ""
	}

	must(tw.Set("version", "1"))
	must(tw.Set("os", runtime.GOOS))
	must(tw.Set("plugin", func(info *goja.Object) {
		if s := getStr(info, "name"); s != "" {
			p.Name = s
		}
		p.Version = getStr(info, "version")
		p.Description = getStr(info, "description")
	}))
	must(tw.Set("command", func(def *goja.Object) {
		id := getStr(def, "id")
		title := getStr(def, "title")
		if title == "" {
			throw("command needs a title")
		}
		if id == "" {
			id = strings.ToLower(strings.ReplaceAll(title, " ", "-"))
		}
		p.Commands = append(p.Commands, &Command{ID: p.key + "/" + id, Title: title, Keys: getStr(def, "keys"),
			plugin: p, fn: callable(def.Get("run"), "run")})
	}))
	must(tw.Set("previewer", func(def *goja.Object) {
		var exts []string
		if err := rt.ExportTo(def.Get("extensions"), &exts); err != nil || len(exts) == 0 {
			throw("previewer needs extensions: [\"csv\", ...]")
		}
		for i := range exts {
			exts[i] = strings.ToLower(strings.TrimPrefix(exts[i], "."))
		}
		p.Previewers = append(p.Previewers, &Previewer{Exts: exts, plugin: p, fn: callable(def.Get("preview"), "preview")})
	}))

	// UI
	must(tw.Set("panel", func() PanelInfo { return m.Host.Panel(false) }))
	must(tw.Set("otherPanel", func() PanelInfo { return m.Host.Panel(true) }))
	must(tw.Set("message", func(text string, title goja.Value) {
		t := p.Name
		if title != nil && !goja.IsUndefined(title) {
			t = title.String()
		}
		m.Host.Message(t, text)
	}))
	must(tw.Set("showText", func(title, text string) { m.Host.ShowText(title, text, false) }))
	must(tw.Set("showMarkdown", func(title, text string) { m.Host.ShowText(title, text, true) }))
	must(tw.Set("prompt", func(label string, def goja.Value) goja.Value {
		d := ""
		if def != nil && !goja.IsUndefined(def) {
			d = def.String()
		}
		s, ok := m.Host.Prompt(p.Name, label, d)
		if !ok {
			return goja.Null()
		}
		return rt.ToValue(s)
	}))
	must(tw.Set("confirm", func(text string) bool { return m.Host.Confirm(p.Name, text) }))
	must(tw.Set("refresh", func() { m.Host.Refresh() }))
	must(tw.Set("navigate", func(path string) {
		if err := m.Host.Navigate(path); err != nil {
			throw("%v", err)
		}
	}))
	must(tw.Set("select", func(names []string) { m.Host.Select(names) }))
	must(tw.Set("status", func(text string) { m.Host.Status(text) }))
	must(tw.Set("setClipboard", func(text string) { m.Host.SetClipboard(text) }))

	// processes
	must(tw.Set("exec", func(cmd string, args []string, opts *goja.Object) map[string]any {
		c := exec.Command(cmd, args...)
		platform.HideWindow(c) // no console window flashing up on Windows
		if opts != nil {
			c.Dir = getStr(opts, "dir")
			if in := getStr(opts, "stdin"); in != "" {
				c.Stdin = strings.NewReader(in)
			}
		}
		var out, errb bytes.Buffer
		c.Stdout, c.Stderr = &out, &errb
		err := c.Run()
		code := 0
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			} else {
				throw("%v", err)
			}
		}
		return map[string]any{"code": code, "stdout": platform.DecodeOutput(out.Bytes()), "stderr": platform.DecodeOutput(errb.Bytes())}
	}))

	// files (local)
	fs := rt.NewObject()
	must(fs.Set("readText", func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			throw("%v", err)
		}
		return string(b)
	}))
	must(fs.Set("readBase64", func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			throw("%v", err)
		}
		return base64.StdEncoding.EncodeToString(b)
	}))
	must(fs.Set("writeText", func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			throw("%v", err)
		}
	}))
	must(fs.Set("exists", func(path string) bool { _, err := os.Stat(path); return err == nil }))
	must(fs.Set("stat", func(path string) EntryInfo {
		st, err := os.Stat(path)
		if err != nil {
			throw("%v", err)
		}
		return EntryInfo{Name: st.Name(), Path: path, Size: st.Size(), IsDir: st.IsDir(), ModTime: st.ModTime().UnixMilli()}
	}))
	must(fs.Set("list", func(dir string) []EntryInfo {
		es, err := os.ReadDir(dir)
		if err != nil {
			throw("%v", err)
		}
		out := make([]EntryInfo, 0, len(es))
		for _, e := range es {
			info := EntryInfo{Name: e.Name(), Path: filepath.Join(dir, e.Name()), IsDir: e.IsDir()}
			if st, err := e.Info(); err == nil {
				info.Size, info.ModTime = st.Size(), st.ModTime().UnixMilli()
			}
			out = append(out, info)
		}
		return out
	}))
	must(fs.Set("mkdir", func(path string) {
		if err := os.MkdirAll(path, 0o755); err != nil {
			throw("%v", err)
		}
	}))
	must(fs.Set("rename", func(from, to string) {
		if err := os.Rename(from, to); err != nil {
			throw("%v", err)
		}
	}))
	must(fs.Set("remove", func(path string) {
		if err := os.Remove(path); err != nil {
			throw("%v", err)
		}
	}))
	must(tw.Set("fs", fs))

	// paths
	pathObj := rt.NewObject()
	must(pathObj.Set("join", func(parts ...string) string { return filepath.Join(parts...) }))
	must(pathObj.Set("base", filepath.Base))
	must(pathObj.Set("dir", filepath.Dir))
	must(pathObj.Set("ext", func(p string) string { return strings.TrimPrefix(filepath.Ext(p), ".") }))
	must(pathObj.Set("sep", string(filepath.Separator)))
	must(tw.Set("path", pathObj))

	must(rt.Set("twinfm", tw))
	console := rt.NewObject()
	logFn := func(call goja.FunctionCall) goja.Value {
		var parts []string
		for _, a := range call.Arguments {
			parts = append(parts, a.String())
		}
		p.logf("%s", strings.Join(parts, " "))
		return goja.Undefined()
	}
	must(console.Set("log", logFn))
	must(console.Set("error", logFn))
	must(console.Set("warn", logFn))
	must(rt.Set("console", console))
}
