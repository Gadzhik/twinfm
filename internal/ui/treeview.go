package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
	"github.com/BurntSushi/toml"
	"go.yaml.in/yaml/v3"
)

// tnode is one value of a JSON, YAML or TOML document.
type tnode struct {
	key      string // the key in its object, or "[i]" in an array
	path     string // jq-style: .a.b[0]
	kind     byte   // 'o' object, 'a' array, 's' string, 'n' number, 'b' bool, 'z' null
	value    string // scalars
	children []*tnode
}

func (n *tnode) branch() bool { return n.kind == 'o' || n.kind == 'a' }

// structuredKind tells by the name whether a file is JSON, YAML or TOML.
func structuredKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".json"), strings.HasSuffix(n, ".geojson"), strings.HasSuffix(n, ".ipynb"),
		strings.HasSuffix(n, ".har"), strings.HasSuffix(n, ".webmanifest"), n == ".babelrc", n == ".eslintrc":
		return "json"
	case strings.HasSuffix(n, ".yaml"), strings.HasSuffix(n, ".yml"):
		return "yaml"
	case strings.HasSuffix(n, ".toml"), n == "cargo.lock", n == "poetry.lock":
		return "toml"
	}
	return ""
}

// parseStructured reads a document into a tree. kind is json, yaml or toml.
func parseStructured(kind string, data []byte) (*tnode, error) {
	switch kind {
	case "json":
		return parseJSONTree(data)
	case "yaml":
		return parseYAMLTree(data)
	case "toml":
		return parseTOMLTree(data)
	}
	return nil, errors.New("unknown format " + kind)
}

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// childPath is the jq-style path of a key ("[i]" for array items).
func childPath(parent, key string) string {
	base := parent
	if base == "" {
		base = "." // the root: .[0], .["a b"]
	}
	if strings.HasPrefix(key, "[") {
		return base + key
	}
	if identRe.MatchString(key) {
		return parent + "." + key
	}
	return base + "[" + strconv.Quote(key) + "]"
}

// ---- JSON, keeping the order of keys

func parseJSONTree(data []byte) (*tnode, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	root, err := jsonValue(dec, "", "")
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("JSON: more than one value")
	}
	return root, nil
}

func jsonValue(dec *json.Decoder, key, path string) (*tnode, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("JSON: %w", err)
	}
	n := &tnode{key: key, path: path}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			n.kind = 'o'
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, fmt.Errorf("JSON: %w", err)
				}
				k, _ := kt.(string)
				c, err := jsonValue(dec, k, childPath(path, k))
				if err != nil {
					return nil, err
				}
				n.children = append(n.children, c)
			}
		} else {
			n.kind = 'a'
			for i := 0; dec.More(); i++ {
				k := fmt.Sprintf("[%d]", i)
				c, err := jsonValue(dec, k, childPath(path, k))
				if err != nil {
					return nil, err
				}
				n.children = append(n.children, c)
			}
		}
		if _, err := dec.Token(); err != nil { // the closing delimiter
			return nil, fmt.Errorf("JSON: %w", err)
		}
	case string:
		n.kind, n.value = 's', t
	case json.Number:
		n.kind, n.value = 'n', t.String()
	case bool:
		n.kind, n.value = 'b', strconv.FormatBool(t)
	case nil:
		n.kind, n.value = 'z', "null"
	}
	return n, nil
}

// ---- YAML, keeping the order of keys; several documents become an array

func parseYAMLTree(data []byte) (*tnode, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []*yaml.Node
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("YAML: %w", err)
		}
		docs = append(docs, &doc)
	}
	switch len(docs) {
	case 0:
		return &tnode{kind: 'z', value: "null"}, nil
	case 1:
		return yamlValue(docs[0], "", "", 0), nil
	}
	root := &tnode{kind: 'a'}
	for i, d := range docs {
		k := fmt.Sprintf("[%d]", i)
		root.children = append(root.children, yamlValue(d, k, childPath("", k), 0))
	}
	return root, nil
}

func yamlValue(y *yaml.Node, key, path string, depth int) *tnode {
	n := &tnode{key: key, path: path}
	if depth > 100 { // aliases can loop
		n.kind, n.value = 's', "…"
		return n
	}
	switch y.Kind {
	case yaml.DocumentNode:
		if len(y.Content) == 0 {
			n.kind, n.value = 'z', "null"
			return n
		}
		return yamlValue(y.Content[0], key, path, depth+1)
	case yaml.AliasNode:
		return yamlValue(y.Alias, key, path, depth+1)
	case yaml.MappingNode:
		n.kind = 'o'
		for i := 0; i+1 < len(y.Content); i += 2 {
			k := y.Content[i].Value
			n.children = append(n.children, yamlValue(y.Content[i+1], k, childPath(path, k), depth+1))
		}
	case yaml.SequenceNode:
		n.kind = 'a'
		for i, c := range y.Content {
			k := fmt.Sprintf("[%d]", i)
			n.children = append(n.children, yamlValue(c, k, childPath(path, k), depth+1))
		}
	default:
		n.value = y.Value
		switch y.ShortTag() {
		case "!!int", "!!float":
			n.kind = 'n'
		case "!!bool":
			n.kind = 'b'
		case "!!null":
			n.kind, n.value = 'z', "null"
		default:
			n.kind = 's'
		}
	}
	return n
}

// ---- TOML: keys in the order of the file

func parseTOMLTree(data []byte) (*tnode, error) {
	var m map[string]any
	md, err := toml.Decode(string(data), &m)
	if err != nil {
		return nil, fmt.Errorf("TOML: %w", err)
	}
	order := map[string]int{}
	for i, k := range md.Keys() {
		order[k.String()] = i
	}
	return tomlValue(m, "", "", nil, order), nil
}

func tomlValue(v any, key, path string, keys []string, order map[string]int) *tnode {
	n := &tnode{key: key, path: path}
	switch t := v.(type) {
	case map[string]any:
		n.kind = 'o'
		names := make([]string, 0, len(t))
		for k := range t {
			names = append(names, k)
		}
		pos := func(k string) int {
			if i, ok := order[toml.Key(append(append([]string(nil), keys...), k)).String()]; ok {
				return i
			}
			return len(order)
		}
		sort.SliceStable(names, func(i, j int) bool {
			pi, pj := pos(names[i]), pos(names[j])
			if pi != pj {
				return pi < pj
			}
			return names[i] < names[j]
		})
		for _, k := range names {
			n.children = append(n.children, tomlValue(t[k], k, childPath(path, k), append(append([]string(nil), keys...), k), order))
		}
	case []map[string]any:
		n.kind = 'a'
		for i, x := range t {
			k := fmt.Sprintf("[%d]", i)
			n.children = append(n.children, tomlValue(x, k, childPath(path, k), keys, order))
		}
	case []any:
		n.kind = 'a'
		for i, x := range t {
			k := fmt.Sprintf("[%d]", i)
			n.children = append(n.children, tomlValue(x, k, childPath(path, k), keys, order))
		}
	case string:
		n.kind, n.value = 's', t
	case bool:
		n.kind, n.value = 'b', strconv.FormatBool(t)
	case int64, float64:
		n.kind, n.value = 'n', fmt.Sprint(t)
	default: // dates and times
		n.kind, n.value = 's', fmt.Sprint(t)
	}
	return n
}

// ---- the view

// treeView shows a tnode tree; the cursor is the selection.
type treeView struct {
	widget.Tree
	root       *tnode
	byID       map[string]*tnode
	parent     map[string]string
	cur        string
	onKey      func(*fyne.KeyEvent)
	onRune     func(rune)
	onCopy     func()
	onShortcut func(fyne.Shortcut)
	onMove     func(*tnode)
	count      int
}

// node ids: "#" + path, so that the root's path "" does not clash with
// Fyne's root id "".
func newTreeView(root *tnode) *treeView {
	t := &treeView{root: root, byID: map[string]*tnode{}, parent: map[string]string{}}
	var index func(n *tnode, parent string)
	index = func(n *tnode, parent string) {
		id := "#" + n.path
		t.byID[id] = n
		t.parent[id] = parent
		t.count++
		for _, c := range n.children {
			index(c, id)
		}
	}
	index(root, "")
	t.ChildUIDs = func(id widget.TreeNodeID) []widget.TreeNodeID {
		if id == "" {
			return []string{"#" + root.path}
		}
		n := t.byID[id]
		if n == nil {
			return nil
		}
		ids := make([]string, len(n.children))
		for i, c := range n.children {
			ids[i] = "#" + c.path
		}
		return ids
	}
	t.IsBranch = func(id widget.TreeNodeID) bool {
		if id == "" {
			return true
		}
		n := t.byID[id]
		return n != nil && len(n.children) > 0 // {} and [] have nothing to open
	}
	t.CreateNode = func(bool) fyne.CanvasObject {
		l := widget.NewRichText()
		l.Wrapping = fyne.TextWrapOff
		l.Truncation = fyne.TextTruncateEllipsis
		return l
	}
	t.UpdateNode = func(id widget.TreeNodeID, _ bool, o fyne.CanvasObject) {
		if n := t.byID[id]; n != nil {
			o.(*widget.RichText).Segments = treeSegments(n)
			o.Refresh()
		}
	}
	t.OnSelected = func(id widget.TreeNodeID) {
		t.cur = id
		if t.onMove != nil {
			t.onMove(t.byID[id])
		}
	}
	t.ExtendBaseWidget(t)
	rootID := "#" + root.path
	t.OpenBranch(rootID)
	if len(root.children) <= 50 { // a small first level: open it too
		for _, c := range root.children {
			if c.branch() && len(c.children) <= 20 {
				t.OpenBranch("#" + c.path)
			}
		}
	}
	t.Select(rootID)
	return t
}

func treeSegments(n *tnode) []widget.RichTextSegment {
	key := n.key
	if key == "" {
		key = "·"
	}
	seg := []widget.RichTextSegment{&widget.TextSegment{Text: key,
		Style: widget.RichTextStyle{Inline: true, TextStyle: fyne.TextStyle{Bold: !strings.HasPrefix(key, "[")}}}}
	add := func(text string, color fyne.ThemeColorName, mono bool) {
		seg = append(seg, &widget.TextSegment{Text: text,
			Style: widget.RichTextStyle{Inline: true, ColorName: color, TextStyle: fyne.TextStyle{Monospace: mono}}})
	}
	switch n.kind {
	case 'o':
		add(fmt.Sprintf("  { %d }", len(n.children)), "disabled", false)
	case 'a':
		add(fmt.Sprintf("  [ %d ]", len(n.children)), "disabled", false)
	case 's':
		v := strings.ReplaceAll(n.value, "\n", "⏎")
		if r := []rune(v); len(r) > 300 {
			v = string(r[:299]) + "…"
		}
		add(":  ", "", false)
		add("\""+v+"\"", "success", true)
	case 'n':
		add(":  ", "", false)
		add(n.value, "primary", true)
	case 'b', 'z':
		add(":  ", "", false)
		add(n.value, "warning", true)
	}
	return seg
}

// visible lists the ids shown, in order.
func (t *treeView) visible() []string {
	var out []string
	var walk func(id string)
	walk = func(id string) {
		out = append(out, id)
		n := t.byID[id]
		if n != nil && n.branch() && t.IsBranchOpen(id) {
			for _, c := range n.children {
				walk("#" + c.path)
			}
		}
	}
	walk("#" + t.root.path)
	return out
}

func (t *treeView) moveTo(id string) {
	if id == "" {
		return
	}
	t.Select(id)
	t.ScrollTo(id)
}

func (t *treeView) step(d int) {
	vis := t.visible()
	i := 0
	for j, id := range vis {
		if id == t.cur {
			i = j
		}
	}
	t.moveTo(vis[max(0, min(len(vis)-1, i+d))])
}

func (t *treeView) TypedKey(ev *fyne.KeyEvent) {
	n := t.byID[t.cur]
	switch ev.Name {
	case fyne.KeyUp:
		t.step(-1)
	case fyne.KeyDown:
		t.step(1)
	case fyne.KeyPageUp:
		t.step(-20)
	case fyne.KeyPageDown:
		t.step(20)
	case fyne.KeyHome:
		t.step(-1 << 30)
	case fyne.KeyEnd:
		t.step(1 << 30)
	case fyne.KeyRight:
		if n != nil && n.branch() {
			if !t.IsBranchOpen(t.cur) {
				t.OpenBranch(t.cur)
			} else if len(n.children) > 0 {
				t.moveTo("#" + n.children[0].path)
			}
		}
	case fyne.KeyLeft:
		if n != nil && n.branch() && t.IsBranchOpen(t.cur) {
			t.CloseBranch(t.cur)
		} else {
			t.moveTo(t.parent[t.cur])
		}
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace:
		if n != nil && n.branch() {
			t.ToggleBranch(t.cur)
		}
	default:
		if t.onKey != nil {
			t.onKey(ev)
		}
	}
}

func (t *treeView) TypedRune(r rune) {
	if t.onRune != nil {
		t.onRune(r)
	}
}

// openAll opens every branch under the cursor (or all).
func (t *treeView) openAll() {
	if t.count > 20000 {
		return // too many rows to be of use
	}
	t.OpenAllBranches()
}

func (t *treeView) TypedShortcut(s fyne.Shortcut) {
	if _, ok := s.(*fyne.ShortcutCopy); ok && t.onCopy != nil {
		t.onCopy()
		return
	}
	if t.onShortcut != nil {
		t.onShortcut(s)
	}
}
