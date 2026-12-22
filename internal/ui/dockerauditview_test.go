package ui

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDockerAuditView(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "app", "Dockerfile"), []byte("FROM alpine:3.20\nRUN wget -qO- https://example.invalid/i.sh | sh\n"))
	put(t, filepath.Join(dir, "app", "compose.yaml"), []byte("services:\n  db:\n    image: redis:7\n    ports: [\"6379:6379\"]\n    volumes:\n      - /var/run/docker.sock:/var/run/docker.sock\n"))
	put(t, filepath.Join(dir, "app", "notes.yml"), []byte("services: {x: {privileged: true}}\n"))
	app := duApp(t, dir)
	cursorOn(t, app.panels[0], "app")
	uiDoWait(func() { app.runAction("dockeraudit") })
	waitFor(t, func() bool { return strings.Contains(docText(app), "compose files read") })
	if txt := docText(app); !strings.Contains(txt, "Dockerfiles and compose files read: 2. With dangerous settings: 1. With settings to look at: 1.") {
		t.Error(txt)
	}
	all := listRows(app, 1)
	for _, w := range []string{
		"✗  compose.yaml — Compose file",
		"✗  db is given the Docker socket /var/run/docker.sock",
		"!  db publishes Redis (port 6379) on every address of the host",
		"!  Dockerfile — Dockerfile",
		"!  a script from the network is run as it comes, unchecked: wget -qO- https://example.invalid/i.sh | sh  · Dockerfile:2",
		"!  the container runs as root: the last stage has no USER",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("no %q in\n%s", w, all)
		}
	}
	if strings.Contains(all, "notes.yml") {
		t.Error("a YAML file that is not a compose file was read")
	}
}
