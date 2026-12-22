// Package dockeraudit checks Dockerfiles and compose files for what
// makes containers unsafe: running as root, privileged containers, the
// Docker socket or host folders given to them, secrets written into
// images, scripts from the network run as they come, ports open to
// every network. Files are only read.
package dockeraudit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"twinfm/internal/maldoc"
	"twinfm/internal/secrets"
)

// Kinds of files.
const (
	KindDockerfile = "Dockerfile"
	KindCompose    = "Compose file"
)

// ErrNotDocker: not a Dockerfile or compose file, by its name.
var ErrNotDocker = errors.New("not a Dockerfile or compose file")

var composeName = regexp.MustCompile(`^(docker-)?compose([.-][\w.-]+)?\.ya?ml$|\.compose\.ya?ml$`)

// KindOf tells the kind of a file by its name ("" for neither).
func KindOf(name string) string {
	n := strings.ToLower(filepath.Base(name))
	switch {
	case n == "dockerfile" || n == "containerfile" || strings.HasPrefix(n, "dockerfile.") || strings.HasPrefix(n, "containerfile.") || strings.HasSuffix(n, ".dockerfile") || strings.HasSuffix(n, ".containerfile"):
		return KindDockerfile
	case composeName.MatchString(n):
		return KindCompose
	}
	return ""
}

// MaxSize of a file read.
const MaxSize = 4 << 20

// Scan checks one file.
func Scan(path string) (*maldoc.Report, error) {
	kind := KindOf(path)
	if kind == "" {
		return nil, ErrNotDocker
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > MaxSize {
		return nil, ErrNotDocker
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r := &report{Report: maldoc.Report{Path: path, Kind: kind}, base: filepath.Base(path)}
	if kind == KindDockerfile {
		r.dockerfile(string(b), filepath.Dir(path))
	} else if err := r.compose(b); err != nil {
		r.add(maldoc.Warn, 0, "", "the file cannot be read as YAML: %s", err.Error())
	}
	for _, s := range secrets.ScanText(path, b) {
		if s.Sure {
			r.add(maldoc.Bad, s.Line, "", "a secret is written in the file: %s (%s)", s.Rule, s.Shown)
		}
	}
	sort.SliceStable(r.Findings, func(i, j int) bool { return r.line[i] < r.line[j] })
	return &r.Report, nil
}

type report struct {
	maldoc.Report
	base string
	seen map[string]bool
	line []int
}

func (r *report) add(l maldoc.Level, line int, detail, text string, args ...any) {
	where := ""
	if line > 0 {
		where = fmt.Sprintf("%s:%d", r.base, line)
	}
	k := fmt.Sprint(line, text, args)
	if r.seen == nil {
		r.seen = map[string]bool{}
	}
	if r.seen[k] {
		return
	}
	r.seen[k] = true
	r.line = append(r.line, line)
	r.Findings = append(r.Findings, maldoc.Finding{Level: l, Text: text, Args: args, Detail: strings.TrimSpace(detail), Where: where})
}

// secretName: a name that holds a secret.
var (
	secretName = regexp.MustCompile(`(?i)(^|_)(PASSWORD|PASSWD|PASS|PWD|SECRET|TOKEN|API_?KEY|ACCESS_?KEY|PRIVATE_?KEY|CREDENTIALS?)($|_)`)
	// names that only tell about a secret: where it is, whether it is used
	notSecret = regexp.MustCompile(`(?i)_(URL|URI|HOST|PORT|FILE|PATH|DIR|USER|USERNAME|NAME|TYPE|MODE|ENABLED?|DISABLED?|LENGTH|EXPIRY|EXPIRES?|TTL|TIMEOUT|HEADER|ALGORITHM|ISSUER)$`)
)

func isSecretName(n string) bool { return secretName.MatchString(n) && !notSecret.MatchString(n) }

// literal tells a value written out, not taken from elsewhere
// (${VAR}, a file, empty).
func literal(v string) bool {
	v = strings.Trim(strings.TrimSpace(v), `"'`)
	if v == "" || strings.HasPrefix(v, "$") || strings.HasPrefix(v, "/run/secrets/") {
		return false
	}
	low := strings.ToLower(v)
	switch low {
	case "true", "false", "yes", "no", "on", "off", "0", "1", "null", "none":
		return false
	}
	if strings.Trim(low, "*x.") == "" {
		return false
	}
	return !placeholder(v)
}

// placeholder: a value meant to be replaced ("changeme", "<your key>").
// Left as it is, every copy runs with the same, known secret.
func placeholder(v string) bool {
	low := strings.ToLower(strings.Trim(strings.TrimSpace(v), `"'`))
	for _, w := range []string{"changeme", "change_me", "change-me", "xxx", "<", "your_", "example"} {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

// riskyPorts are services usually kept off networks.
var riskyPorts = map[string]string{"21": "FTP", "23": "Telnet", "2375": "Docker API", "2376": "Docker API", "3306": "MySQL", "5432": "PostgreSQL", "6379": "Redis", "27017": "MongoDB", "9200": "Elasticsearch", "11211": "memcached", "5984": "CouchDB", "1433": "SQL Server", "1521": "Oracle", "5900": "VNC", "3389": "Remote Desktop", "8086": "InfluxDB", "9042": "Cassandra", "5672": "RabbitMQ", "15672": "RabbitMQ", "2181": "ZooKeeper", "9092": "Kafka"}
