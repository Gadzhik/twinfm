package dockeraudit

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"twinfm/internal/maldoc"
)

func got(t *testing.T, path string) string {
	t.Helper()
	r, err := Scan(path)
	if err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, f := range r.Findings {
		lv := map[maldoc.Level]string{maldoc.Info: "info", maldoc.Warn: "warn", maldoc.Bad: "bad"}[f.Level]
		s = append(s, lv+" "+f.Where+" "+strings.TrimSpace(sprintf(f.Text, f.Args...)))
	}
	return strings.Join(s, "\n")
}

func sprintf(f string, a ...any) string {
	if len(a) == 0 {
		return f
	}
	return strings.TrimSpace(fmtS(f, a))
}

func want(t *testing.T, g string, ws ...string) {
	t.Helper()
	for _, w := range ws {
		if !strings.Contains(g, w) {
			t.Errorf("no %q in\n%s", w, g)
		}
	}
}

func TestBadDockerfile(t *testing.T) {
	dir := t.TempDir()
	b, _ := os.ReadFile("testdata/bad.Dockerfile")
	p := filepath.Join(dir, "Dockerfile")
	os.WriteFile(p, b, 0o644)
	g := got(t, p)
	want(t, g,
		"warn Dockerfile:7 the base image ubuntu:latest has no fixed version",
		"bad Dockerfile:8 a secret is written into the image: DB_PASSWORD",
		"warn Dockerfile:10 a secret is given as a build argument: API_TOKEN",
		"warn Dockerfile:11 an SSH server is put into the image",
		"warn Dockerfile:11 a script from the network is run as it comes, unchecked: curl -fsSL https://get.example.invalid/install.sh | bash",
		"warn Dockerfile:13 checking of certificates or signatures is turned off: --no-check-certificate",
		"warn Dockerfile:13 files are made writable for everyone",
		"warn Dockerfile:14 ADD downloads a file and nothing checks it",
		"bad Dockerfile:15 a secret file is copied into the image: id_rsa",
		"warn Dockerfile:17 an SSH server",
		"warn Dockerfile:7 the container runs as root: the last stage has no USER",
		"warn Dockerfile:4 the whole build folder is copied in, and there is no .dockerignore",
	)
	if strings.Contains(g, "golang has no fixed") == false {
		t.Error("an untagged build stage image is not told:\n" + g)
	}
	if strings.Contains(g, "APP_MODE") {
		t.Error(g)
	}
}

func TestGoodDockerfile(t *testing.T) {
	if g := got(t, "testdata/good.Dockerfile"); g != "" {
		t.Errorf("findings in a careful Dockerfile:\n%s", g)
	}
}

func TestCompose(t *testing.T) {
	g := got(t, "testdata/docker-compose.yml")
	want(t, g,
		"info docker-compose.yml:3 web uses the image nginx with no fixed version",
		"info docker-compose.yml:5 web publishes port 8080 on every address of the host",
		"bad docker-compose.yml:8 web is given the Docker socket /var/run/docker.sock",
		"warn docker-compose.yml:13 db has a secret written in the file: POSTGRES_PASSWORD",
		"warn docker-compose.yml:21 db publishes PostgreSQL (port 5432) on every address of the host",
		"bad docker-compose.yml:25 agent runs privileged",
		"warn docker-compose.yml:26 agent uses the host's network",
		"warn docker-compose.yml:27 agent sees and may signal the host's processes",
		"bad docker-compose.yml:28 agent is given the power SYS_ADMIN",
		"warn docker-compose.yml:28 agent is given the power NET_ADMIN",
		"warn docker-compose.yml:30 agent has a protection turned off: seccomp:unconfined",
		"warn docker-compose.yml:32 agent has the host's / mounted in it, read-only",
		"bad docker-compose.yml:33 agent has the host's /etc mounted in it, writable",
		"warn docker-compose.yml:36 agent has a secret written in the file: TOKEN",
		"info docker-compose.yml:37 agent is set to run as root",
		"info docker-compose.yml:41 shop has a placeholder for a secret: SECRET_KEY=changeme",
	)
	for _, no := range []string{"8443", "API_KEY", "POSTGRES_USER", "./site", "example/agent", "AUTH_", "SESSION_TOKEN", "PASSWORD_RESET"} {
		if strings.Contains(g, no) {
			t.Errorf("%s told:\n%s", no, g)
		}
	}
}

func TestSecretInFile(t *testing.T) {
	dir := t.TempDir()
	tok := "ghp_" + strings.Repeat("A1b2C3d4", 4) + "zz9Y"
	p := filepath.Join(dir, "Dockerfile")
	os.WriteFile(p, []byte("FROM alpine:3.20\nRUN git clone https://"+tok+"@github.com/x/y\nUSER app\n"), 0o644)
	g := got(t, p)
	want(t, g, "bad Dockerfile:2 a secret is written in the file: GitHub")
	if strings.Contains(g, tok) {
		t.Error("the whole token is shown")
	}
}

func TestKindOf(t *testing.T) {
	for n, k := range map[string]string{"Dockerfile": KindDockerfile, "dockerfile.dev": KindDockerfile, "app.Dockerfile": KindDockerfile, "Containerfile": KindDockerfile,
		"docker-compose.yml": KindCompose, "compose.yaml": KindCompose, "docker-compose.prod.yml": KindCompose, "app.compose.yml": KindCompose, "compose-dev.yaml": KindCompose,
		"config.yml": "", "Dockerfile.go": KindDockerfile, "main.go": "", "composer.json": ""} {
		if KindOf(n) != k {
			t.Errorf("%s: %q", n, KindOf(n))
		}
	}
	if _, err := Scan("dockeraudit.go"); err != ErrNotDocker {
		t.Error(err)
	}
}

func TestBadYAML(t *testing.T) {
	p := filepath.Join(t.TempDir(), "compose.yml")
	os.WriteFile(p, []byte("services: [\n"), 0o644)
	want(t, got(t, p), "warn  the file cannot be read as YAML")
}

func TestTexts(t *testing.T) {
	in := map[string]bool{KindDockerfile: true, KindCompose: true}
	for _, s := range Texts {
		in[s] = true
	}
	re := regexp.MustCompile(`r\.add\([^,]+, [^,]+, [^,]+, "((?:[^"\\]|\\.)*)"`)
	fs, _ := filepath.Glob("*.go")
	n := 0
	for _, f := range fs {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			n++
			if !in[m[1]] {
				t.Errorf("%q is not in Texts", m[1])
			}
		}
	}
	if n < 30 {
		t.Error("too few texts found:", n)
	}
}
