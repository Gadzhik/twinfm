package osint

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ChangesTitle is the section a watched target's report gets.
const ChangesTitle = "Changes"

// Watchable tells the kinds of targets that can be watched: the ones
// whose lookups ask services that change.
func Watchable(k Kind) bool { return k == KindDomain || k == KindIP || k == KindEmail || k == KindASN }

// Snapshot is what a lookup found, section by section, as sorted lines:
// what a later lookup is compared with.
type Snapshot struct {
	Kind     Kind                `json:"kind"`
	Target   string              `json:"target"`
	Taken    time.Time           `json:"taken"`
	Sections map[string][]string `json:"sections"`
}

// unwatched are sections that change by themselves: the archive saves
// the site every day, a guess of the place moves with the database.
var unwatched = map[string]bool{"Internet Archive": true}

// SnapshotOf keeps a report's sections that answered (a service that
// failed is not "everything removed").
func SnapshotOf(r *Report, at time.Time) Snapshot {
	s := Snapshot{Kind: r.Kind, Target: r.Target, Taken: at, Sections: map[string][]string{}}
	for _, sec := range r.Sections {
		if sec.Err != "" || unwatched[sec.Title] || sec.Title == ChangesTitle {
			continue
		}
		var ls []string
		for _, l := range sec.Lines {
			if strings.HasPrefix(l, "last update of RDAP database") || strings.HasPrefix(l, "… and ") {
				continue
			}
			ls = append(ls, l)
		}
		title := sec.Title
		if ip, ok := strings.CutPrefix(title, HostingPrefix); ok {
			// one section whatever the address: a move to another one
			// is a change in it, not a section gone and a new one
			title = HostingTitle
			ls = append(ls, "address: "+ip)
		}
		sort.Strings(ls)
		s.Sections[title] = ls
	}
	return s
}

// Change is what differs in one section.
type Change struct {
	Section        string
	Added, Removed []string
}

// Diff is what differs between two snapshots, in the sections both have.
func Diff(old, cur Snapshot) []Change {
	var titles []string
	for t := range cur.Sections {
		if _, ok := old.Sections[t]; ok {
			titles = append(titles, t)
		}
	}
	sort.Strings(titles)
	var out []Change
	for _, t := range titles {
		was := map[string]bool{}
		for _, l := range old.Sections[t] {
			was[l] = true
		}
		is := map[string]bool{}
		c := Change{Section: t}
		for _, l := range cur.Sections[t] {
			is[l] = true
			if !was[l] {
				c.Added = append(c.Added, l)
			}
		}
		for _, l := range old.Sections[t] {
			if !is[l] {
				c.Removed = append(c.Removed, l)
			}
		}
		if len(c.Added)+len(c.Removed) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// ChangesMarkdown is the section that says what changed since prev, the
// watched target as it was before this look-up. When nothing has, the
// last change found is given with its date: the daily check finds it,
// keeps the new look-up and sends a notification, and the panel opened
// on it compares with that, so it alone could say what changed.
func ChangesMarkdown(prev Watch, cs []Change) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n## %s\n_since the last look-up, %s_\n\n", ChangesTitle, prev.Taken.Local().Format("2006-01-02 15:04"))
	if len(cs) == 0 {
		b.WriteString("- nothing changed\n")
		if len(prev.Last) > 0 {
			fmt.Fprintf(&b, "\n_the last change, found %s_\n\n", prev.Changed.Local().Format("2006-01-02 15:04"))
			changeLines(&b, prev.Last)
		}
		return b.String()
	}
	changeLines(&b, cs)
	return b.String()
}

func changeLines(b *strings.Builder, cs []Change) {
	for _, c := range cs {
		for _, l := range c.Added {
			fmt.Fprintf(b, "- **new** in %s: %s\n", EscapeMarkdown(c.Section), EscapeMarkdown(l))
		}
		for _, l := range c.Removed {
			fmt.Fprintf(b, "- **gone** from %s: %s\n", EscapeMarkdown(c.Section), EscapeMarkdown(l))
		}
	}
}

// ChangedLines is how many lines cs added and removed.
func ChangedLines(cs []Change) int {
	n := 0
	for _, c := range cs {
		n += len(c.Added) + len(c.Removed)
	}
	return n
}

// Watch is one watched target as kept on disk.
type Watch struct {
	Snapshot
	Since   time.Time `json:"since"`             // when watching began
	Changed time.Time `json:"changed,omitempty"` // when a change was last found
	Last    []Change  `json:"last,omitempty"`    // what changed then
}

// WatchList keeps the watched targets, a JSON file each, in Dir.
type WatchList struct{ Dir string }

func (w WatchList) file(k Kind, target string) string {
	h := sha256.Sum256([]byte(string(k) + " " + strings.ToLower(target)))
	return filepath.Join(w.Dir, hex.EncodeToString(h[:8])+".json")
}

// Get is the watched target, or false when it is not watched.
func (w WatchList) Get(k Kind, target string) (Watch, bool) {
	b, err := os.ReadFile(w.file(k, target))
	if err != nil {
		return Watch{}, false
	}
	var x Watch
	if json.Unmarshal(b, &x) != nil {
		return Watch{}, false
	}
	return x, true
}

// Put keeps a watched target.
func (w WatchList) Put(x Watch) error {
	if err := os.MkdirAll(w.Dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(x, "", " ")
	if err != nil {
		return err
	}
	tmp := w.file(x.Kind, x.Target) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, w.file(x.Kind, x.Target))
}

// Remove stops watching a target.
func (w WatchList) Remove(k Kind, target string) error {
	err := os.Remove(w.file(k, target))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// All are the watched targets, by name.
func (w WatchList) All() []Watch {
	ms, _ := filepath.Glob(filepath.Join(w.Dir, "*.json"))
	var out []Watch
	for _, m := range ms {
		b, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		var x Watch
		if json.Unmarshal(b, &x) == nil && x.Target != "" {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Target < out[j].Target })
	return out
}

// Update compares a new lookup of a watched target with the last one,
// keeps the new one and returns the changes and the watched target as it
// was before; ok is false when the target is not watched.
func (w WatchList) Update(r *Report, at time.Time) (prev Watch, cs []Change, ok bool, err error) {
	x, ok := w.Get(r.Kind, r.Target)
	if !ok {
		return Watch{}, nil, false, nil
	}
	prev = x
	old := x.Snapshot
	cur := SnapshotOf(r, at)
	cs = Diff(old, cur)
	// a section that did not answer this time keeps its last lines
	for t, ls := range old.Sections {
		if _, ok := cur.Sections[t]; !ok {
			cur.Sections[t] = ls
		}
	}
	cur.Target = old.Target // as it was watched
	x.Snapshot = cur
	if len(cs) > 0 {
		x.Changed, x.Last = at, cs
	}
	return prev, cs, true, w.Put(x)
}

// WatchedTitle heads the list of the watched targets.
const WatchedTitle = "Watched targets"

// WatchedMarkdown lists the watched targets for the panel: each a link,
// when it was last looked up, and what changed last.
func WatchedMarkdown(ws []Watch) string {
	if len(ws) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# " + WatchedTitle + "\n\n")
	for _, x := range ws {
		fmt.Fprintf(&b, "- %s (%s): looked up %s", EscapeMarkdown(x.Target), x.Kind, x.Taken.Local().Format("2006-01-02 15:04"))
		if !x.Changed.IsZero() {
			n, s := ChangedLines(x.Last), "s"
			if n == 1 {
				s = ""
			}
			fmt.Fprintf(&b, "; **changed %s** (%d line%s)", x.Changed.Local().Format("2006-01-02"), n, s)
		} else {
			b.WriteString("; no change since " + x.Since.Local().Format("2006-01-02"))
		}
		b.WriteString("\n")
	}
	return b.String()
}
