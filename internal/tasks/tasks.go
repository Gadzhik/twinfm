// Package tasks finds what a project knows how to run: make targets,
// package.json scripts, go and cargo commands, just recipes, Taskfile
// tasks and docker compose.
package tasks

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Task is one thing to run.
type Task struct {
	Source  string // make, npm, go, cargo, just, task, compose
	Name    string
	Command string // the command line, run in Dir
	Dir     string
	Desc    string
}

// Discover lists the tasks of dir and of the folders above it, up to the
// repository's root (a folder with .git) and at most 6 levels; the
// nearest come first.
func Discover(dir string) []Task {
	var out []Task
	for i := 0; i < 7; i++ {
		out = append(out, inDir(dir)...)
		if isDir(filepath.Join(dir, ".git")) || isFile(filepath.Join(dir, ".git")) {
			break
		}
		up := filepath.Dir(dir)
		if up == dir {
			break
		}
		dir = up
	}
	return out
}

func isFile(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }
func isDir(p string) bool  { st, err := os.Stat(p); return err == nil && st.IsDir() }

func inDir(dir string) []Task {
	var out []Task
	for _, n := range []string{"GNUmakefile", "makefile", "Makefile"} {
		if b, err := os.ReadFile(filepath.Join(dir, n)); err == nil {
			out = append(out, makeTargets(dir, b)...)
			break
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		out = append(out, npmScripts(dir, b)...)
	}
	for _, n := range []string{"justfile", "Justfile", ".justfile"} {
		if b, err := os.ReadFile(filepath.Join(dir, n)); err == nil {
			out = append(out, justRecipes(dir, b)...)
			break
		}
	}
	for _, n := range []string{"Taskfile.yml", "Taskfile.yaml", "taskfile.yml", "taskfile.yaml"} {
		if b, err := os.ReadFile(filepath.Join(dir, n)); err == nil {
			out = append(out, taskfileTasks(dir, b)...)
			break
		}
	}
	if isFile(filepath.Join(dir, "go.mod")) {
		for _, c := range [][2]string{{"build", "go build ./..."}, {"test", "go test ./..."}, {"vet", "go vet ./..."}, {"tidy", "go mod tidy"}} {
			out = append(out, Task{Source: "go", Name: c[0], Command: c[1], Dir: dir})
		}
	}
	if isFile(filepath.Join(dir, "Cargo.toml")) {
		for _, c := range []string{"build", "test", "run", "clippy", "fmt"} {
			out = append(out, Task{Source: "cargo", Name: c, Command: "cargo " + c, Dir: dir})
		}
	}
	for _, n := range []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"} {
		if isFile(filepath.Join(dir, n)) {
			for _, c := range [][2]string{{"up", "up -d"}, {"down", "down"}, {"ps", "ps"}, {"logs", "logs -f --tail 200"}, {"pull", "pull"}, {"build", "build"}} {
				out = append(out, Task{Source: "compose", Name: c[0], Command: "docker compose " + c[1], Dir: dir})
			}
			break
		}
	}
	return out
}

var (
	makeRule = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_./ -]*?)\s*:([^=]|$)`)
	justRule = regexp.MustCompile(`^@?([A-Za-z_][A-Za-z0-9_-]*)(\s[^:]*)?:([^=]|$)`) // params may have defaults: x='1'
)

// makeTargets reads the rules of a Makefile: "## text" after a target, or
// a comment line just above it, is its description.
func makeTargets(dir string, b []byte) []Task {
	var out []Task
	seen := map[string]bool{}
	prev := ""
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			prev = strings.TrimSpace(strings.TrimLeft(line, "#"))
			continue
		}
		m := makeRule.FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(line, "\t") {
			prev = ""
			continue
		}
		desc := prev
		if i := strings.Index(line, "##"); i >= 0 {
			desc = strings.TrimSpace(line[i+2:])
		}
		for _, name := range strings.Fields(m[1]) {
			if strings.ContainsAny(name, "%$") || strings.HasPrefix(name, ".") || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, Task{Source: "make", Name: name, Command: "make " + name, Dir: dir, Desc: desc})
		}
		prev = ""
	}
	return out
}

// npmScripts reads package.json's scripts in their order, run by the
// package manager the lock file names.
func npmScripts(dir string, b []byte) []Task {
	var pkg struct {
		Scripts json.RawMessage `json:"scripts"`
	}
	if json.Unmarshal(b, &pkg) != nil || len(pkg.Scripts) == 0 {
		return nil
	}
	run := "npm run"
	switch {
	case isFile(filepath.Join(dir, "pnpm-lock.yaml")):
		run = "pnpm run"
	case isFile(filepath.Join(dir, "yarn.lock")):
		run = "yarn run"
	case isFile(filepath.Join(dir, "bun.lockb")), isFile(filepath.Join(dir, "bun.lock")):
		run = "bun run"
	}
	dec := json.NewDecoder(bytes.NewReader(pkg.Scripts))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var out []Task
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			break
		}
		var body string
		if dec.Decode(&body) != nil {
			break
		}
		name, _ := kt.(string)
		out = append(out, Task{Source: run[:strings.Index(run, " ")], Name: name, Command: run + " " + name, Dir: dir, Desc: body})
	}
	return out
}

// justRecipes reads a justfile's recipes; the comment above is the
// description, and _private ones are left out.
func justRecipes(dir string, b []byte) []Task {
	var out []Task
	prev := ""
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			prev = strings.TrimSpace(strings.TrimLeft(line, "#"))
			continue
		}
		m := justRule.FindStringSubmatch(line)
		name := ""
		if m != nil {
			name = m[1]
		}
		switch {
		case m == nil, strings.HasPrefix(line, " "), strings.HasPrefix(line, "\t"),
			name == "set", name == "alias", name == "export", name == "import", name == "mod", strings.HasPrefix(name, "_"):
			if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				prev = ""
			}
			continue
		}
		out = append(out, Task{Source: "just", Name: name, Command: "just " + name, Dir: dir, Desc: prev})
		prev = ""
	}
	return out
}

// taskfileTasks reads the tasks of a Taskfile (go-task), with their desc.
func taskfileTasks(dir string, b []byte) []Task {
	var doc yaml.Node
	if yaml.Unmarshal(b, &doc) != nil || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	var out []Task
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "tasks" {
			continue
		}
		ts := root.Content[i+1]
		for j := 0; j+1 < len(ts.Content); j += 2 {
			name, body := ts.Content[j].Value, ts.Content[j+1]
			desc, internal := "", false
			for k := 0; k+1 < len(body.Content); k += 2 {
				switch body.Content[k].Value {
				case "desc":
					desc = body.Content[k+1].Value
				case "internal":
					internal = body.Content[k+1].Value == "true"
				}
			}
			if !internal {
				out = append(out, Task{Source: "task", Name: name, Command: "task " + name, Dir: dir, Desc: desc})
			}
		}
	}
	return out
}
