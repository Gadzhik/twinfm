package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, p, s string) {
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func list(ts []Task) string {
	var s []string
	for _, x := range ts {
		s = append(s, x.Source+":"+x.Name+"="+x.Command+"#"+x.Desc+"@"+filepath.Base(x.Dir))
	}
	return strings.Join(s, "\n")
}

func TestDiscover(t *testing.T) {
	root := filepath.Join(t.TempDir(), "proj")
	os.MkdirAll(filepath.Join(root, ".git"), 0o755)
	write(t, filepath.Join(root, "Makefile"), `.PHONY: build test
VERSION := 1.0
# Build the binary
build: deps ## compile it
	go build
test lint:
	go test
%.o: %.c
	cc
deps:
`)
	write(t, filepath.Join(root, "go.mod"), "module x\n")
	web := filepath.Join(root, "web")
	write(t, filepath.Join(web, "package.json"), `{"name": "w", "scripts": {"dev": "vite", "build": "vite build", "a-test": "vitest"}}`)
	write(t, filepath.Join(web, "pnpm-lock.yaml"), "")
	write(t, filepath.Join(web, "justfile"), "set shell := [\"bash\", \"-c\"]\n# Serve it\nserve port='8000':\n  python -m http.server {{port}}\n_hidden:\n  true\n@deploy: serve\n  echo\n")
	write(t, filepath.Join(web, "Taskfile.yml"), "version: '3'\ntasks:\n  gen:\n    desc: Generate code\n    cmds: [go generate]\n  helper:\n    internal: true\n")
	write(t, filepath.Join(web, "compose.yaml"), "services: {}\n")
	// above the repository: not looked at
	write(t, filepath.Join(filepath.Dir(root), "Makefile"), "outside:\n")

	got := list(Discover(web))
	want := strings.Join([]string{
		"pnpm:dev=pnpm run dev#vite@web",
		"pnpm:build=pnpm run build#vite build@web",
		"pnpm:a-test=pnpm run a-test#vitest@web",
		"just:serve=just serve#Serve it@web",
		"just:deploy=just deploy#@web",
		"task:gen=task gen#Generate code@web",
		"compose:up=docker compose up -d#@web",
		"compose:down=docker compose down#@web",
		"compose:ps=docker compose ps#@web",
		"compose:logs=docker compose logs -f --tail 200#@web",
		"compose:pull=docker compose pull#@web",
		"compose:build=docker compose build#@web",
		"make:build=make build#compile it@proj",
		"make:test=make test#@proj",
		"make:lint=make lint#@proj",
		"make:deps=make deps#@proj",
		"go:build=go build ./...#@proj",
		"go:test=go test ./...#@proj",
		"go:vet=go vet ./...#@proj",
		"go:tidy=go mod tidy#@proj",
	}, "\n")
	if got != want {
		t.Errorf("got\n%s\n\nwant\n%s", got, want)
	}
}
