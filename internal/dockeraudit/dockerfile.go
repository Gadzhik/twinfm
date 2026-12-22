package dockeraudit

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"twinfm/internal/maldoc"
)

type instr struct {
	line int
	cmd  string // upper case
	args string
	raw  string
}

// lines joins a Dockerfile's continued lines; heredoc bodies go into
// their instruction.
func lines(s string) []instr {
	var out []instr
	src := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	escape := `\`
	for i := 0; i < len(src); i++ {
		l := strings.TrimSpace(src[i])
		if strings.HasPrefix(l, "#") {
			if m := regexp.MustCompile(`(?i)^#\s*escape\s*=\s*(\S)`).FindStringSubmatch(l); m != nil && len(out) == 0 {
				escape = m[1]
			}
			continue
		}
		if l == "" {
			continue
		}
		start := i + 1
		var b strings.Builder
		for {
			if strings.HasSuffix(l, escape) {
				b.WriteString(strings.TrimSuffix(l, escape) + " ")
				i++
				for i < len(src) && (strings.HasPrefix(strings.TrimSpace(src[i]), "#") || strings.TrimSpace(src[i]) == "") {
					i++
				}
				if i >= len(src) {
					break
				}
				l = strings.TrimSpace(src[i])
				continue
			}
			b.WriteString(l)
			break
		}
		full := b.String()
		// heredocs: RUN <<EOF … EOF
		for _, m := range regexp.MustCompile(`<<-?["']?(\w+)["']?`).FindAllStringSubmatch(full, -1) {
			for i+1 < len(src) {
				i++
				if strings.TrimSpace(src[i]) == m[1] {
					break
				}
				full += "\n" + src[i]
			}
		}
		cmd, args, _ := strings.Cut(full, " ")
		out = append(out, instr{line: start, cmd: strings.ToUpper(cmd), args: strings.TrimSpace(args), raw: full})
	}
	return out
}

var (
	pipeShell  = regexp.MustCompile(`(?i)\b(curl|wget)\b[^|;&]*\|\s*(sudo\s+)?(ba|z|da)?sh\b|\b(ba)?sh\s+-c\s+["']?\$\((curl|wget)\b|\b(ba)?sh\s+<\(\s*(curl|wget)\b`)
	noCheck    = regexp.MustCompile(`(?i)(--no-check-certificate|\bcurl\b[^;&|]*\s(-k|--insecure)\b|--trusted-host|strict-ssl\s+false|sslverify\s*=?\s*false|--allow-untrusted|--allow-unauthenticated|--nogpgcheck|--nosignature|GIT_SSL_NO_VERIFY|PYTHONHTTPSVERIFY=0|NODE_TLS_REJECT_UNAUTHORIZED=0|--disable-pip-version-check\s+--trusted)`)
	chmod777   = regexp.MustCompile(`\bchmod\s+(-R\s+)?(0?777|a\+rwx|ugo\+rwx)\b`)
	secretFile = regexp.MustCompile(`(?i)(^|[\s/])(id_rsa|id_ed25519|id_ecdsa|\.env|\.npmrc|\.pypirc|\.netrc|\.git-credentials|credentials(\.json)?|[\w.-]+\.(pem|key|p12|pfx|kdbx))(\s|$)`)
	sshServer  = regexp.MustCompile(`\b(openssh-server|dropbear)\b`)
)

func (r *report) dockerfile(s, dir string) {
	ins := lines(s)
	stages := map[string]bool{}
	var user string
	userLine := 0
	lastFrom := 0
	copiesAll := 0
	for _, in := range ins {
		a := in.args
		switch in.cmd {
		case "FROM":
			f := strings.Fields(a)
			var img string
			for _, x := range f {
				if !strings.HasPrefix(x, "--") {
					img = x
					break
				}
			}
			for i, x := range f {
				if strings.EqualFold(x, "AS") && i+1 < len(f) {
					stages[strings.ToLower(f[i+1])] = true
				}
			}
			user, userLine, lastFrom = "", 0, in.line
			if img == "" || img == "scratch" || stages[strings.ToLower(img)] || strings.Contains(img, "$") {
				continue
			}
			if strings.Contains(img, "nonroot") {
				user = "nonroot"
			}
			if !strings.Contains(img, "@sha256:") {
				name := img[strings.LastIndex(img, "/")+1:]
				if !strings.Contains(name, ":") || strings.HasSuffix(name, ":latest") {
					r.add(maldoc.Warn, in.line, in.raw, "the base image %s has no fixed version: the image changes under you from one build to the next; name a version, or a digest (@sha256:…)", img)
				}
			}
		case "USER":
			user, userLine = strings.Fields(a + " ")[0], in.line
		case "RUN":
			if m := pipeShell.FindString(a); m != "" {
				r.add(maldoc.Warn, in.line, in.raw, "a script from the network is run as it comes, unchecked: %s", m)
			}
			if m := noCheck.FindString(a); m != "" {
				r.add(maldoc.Warn, in.line, in.raw, "checking of certificates or signatures is turned off: %s", strings.TrimSpace(m))
			}
			if chmod777.MatchString(a) {
				r.add(maldoc.Warn, in.line, in.raw, "files are made writable for everyone (chmod 777)")
			}
			if sshServer.MatchString(a) {
				r.add(maldoc.Warn, in.line, in.raw, "an SSH server is put into the image: a container is reached with docker exec, and an SSH server is one more way in")
			}
		case "ADD":
			if strings.Contains(a, "://") && !strings.Contains(a, "--checksum") && !strings.Contains(a, "git@") {
				r.add(maldoc.Warn, in.line, in.raw, "ADD downloads a file and nothing checks it: give ADD --checksum=sha256:…, or download with a checked sum in RUN")
			}
			fallthrough
		case "COPY":
			if !strings.Contains(a, "--from") {
				src := strings.Fields(a)
				for _, x := range src {
					if x == "." || x == "./" {
						copiesAll = in.line
					}
				}
				if m := secretFile.FindStringSubmatch(" " + a + " "); m != nil && !strings.Contains(a, "--mount=type=secret") {
					r.add(maldoc.Bad, in.line, in.raw, "a secret file is copied into the image: %s (whoever has the image has it; use a build secret, --mount=type=secret)", m[2])
				}
			}
		case "ENV", "ARG":
			for name, val := range kv(a) {
				if isSecretName(name) && literal(val) {
					if in.cmd == "ENV" {
						r.add(maldoc.Bad, in.line, "", "a secret is written into the image: %s (ENV keeps it in the image and every container; use a build secret, or give it when the container starts)", name)
					} else {
						r.add(maldoc.Warn, in.line, "", "a secret is given as a build argument: %s (ARG values stay in the image's history; use --mount=type=secret)", name)
					}
				} else if isSecretName(name) && placeholder(val) {
					r.add(maldoc.Info, in.line, "", "a placeholder for a secret: %s=%s (replace it before running: left as it is, every copy has the same known secret)", name, strings.TrimSpace(val))
				}
			}
		case "EXPOSE":
			for _, p := range strings.Fields(a) {
				p = strings.Split(p, "/")[0]
				if p == "22" {
					r.add(maldoc.Warn, in.line, in.raw, "an SSH server is put into the image: a container is reached with docker exec, and an SSH server is one more way in")
				}
			}
		}
	}
	if lastFrom > 0 {
		u := strings.ToLower(strings.Split(user, ":")[0])
		switch {
		case u == "":
			r.add(maldoc.Warn, lastFrom, "", "the container runs as root: the last stage has no USER (a break-out from the program starts as root; add USER with a user of its own)")
		case u == "root" || u == "0":
			r.add(maldoc.Warn, userLine, "", "the container runs as root: the last USER is %s", user)
		}
	}
	if copiesAll > 0 {
		ig, err := os.ReadFile(filepath.Join(dir, ".dockerignore"))
		switch {
		case err != nil:
			r.add(maldoc.Warn, copiesAll, "", "the whole build folder is copied in, and there is no .dockerignore: .git, .env files and keys in it go into the image")
		case !strings.Contains(string(ig), ".env") && !strings.Contains(string(ig), ".git") && !strings.Contains(string(ig), "*"):
			r.add(maldoc.Info, copiesAll, "", "the whole build folder is copied in, and .dockerignore leaves out neither .git nor .env")
		}
	}
}

// kv reads "A=b C=d" or "A b" (old ENV form) of ENV and ARG.
func kv(s string) map[string]string {
	out := map[string]string{}
	s = strings.TrimSpace(s)
	if !strings.Contains(strings.Fields(s + " ")[0], "=") {
		n, v, _ := strings.Cut(s, " ")
		if strings.Contains(s, " ") {
			out[n] = v
		} else {
			out[n] = "" // ARG without a value
		}
		return out
	}
	for _, m := range regexp.MustCompile(`([A-Za-z_][\w.-]*)=("(?:[^"\\]|\\.)*"|'[^']*'|\S*)`).FindAllStringSubmatch(s, -1) {
		out[m[1]] = m[2]
	}
	return out
}
