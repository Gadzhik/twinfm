package dockeraudit

import (
	"strings"

	"go.yaml.in/yaml/v3"

	"twinfm/internal/maldoc"
)

func get(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func items(n *yaml.Node) []*yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	return n.Content
}

func truthy(n *yaml.Node) bool {
	return n != nil && (n.Value == "true" || n.Value == "True" || n.Value == "yes")
}

// hostDirs are host folders whose mounting gives a container power over
// the host, or its secrets.
var hostDirs = map[string]maldoc.Level{"/": maldoc.Bad, "/etc": maldoc.Bad, "/root": maldoc.Bad, "/boot": maldoc.Bad, "/proc": maldoc.Warn, "/sys": maldoc.Warn, "/dev": maldoc.Warn, "/var/lib/docker": maldoc.Bad, "/home": maldoc.Warn, "/var/log": maldoc.Info, "/lib/modules": maldoc.Warn}

func (r *report) compose(b []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return err
	}
	if len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	svcs := get(root, "services")
	if svcs == nil || svcs.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(svcs.Content); i += 2 {
		r.service(svcs.Content[i].Value, svcs.Content[i+1])
	}
	return nil
}

func (r *report) service(name string, s *yaml.Node) {
	if v := get(s, "privileged"); truthy(v) {
		r.add(maldoc.Bad, v.Line, "", "%s runs privileged: it can do all the host can, a break-out is one step", name)
	}
	for _, k := range []string{"network_mode", "pid", "ipc", "userns_mode", "uts"} {
		if v := get(s, k); v != nil && v.Value == "host" {
			switch k {
			case "network_mode":
				r.add(maldoc.Warn, v.Line, "", "%s uses the host's network: every port it opens is open on the host, with no published-port list", name)
			case "pid":
				r.add(maldoc.Warn, v.Line, "", "%s sees and may signal the host's processes (pid: host)", name)
			default:
				r.add(maldoc.Warn, v.Line, "", "%s shares the host's %s (%s: host)", name, k, k)
			}
		}
	}
	for _, c := range items(get(s, "cap_add")) {
		cp := strings.ToUpper(strings.TrimPrefix(strings.ToUpper(c.Value), "CAP_"))
		switch cp {
		case "ALL", "SYS_ADMIN", "SYS_MODULE", "SYS_RAWIO", "DAC_READ_SEARCH":
			r.add(maldoc.Bad, c.Line, "", "%s is given the power %s: with it a container can reach the host", name, cp)
		case "SYS_PTRACE", "NET_ADMIN", "SYS_BOOT", "SYS_TIME", "BPF", "PERFMON":
			r.add(maldoc.Warn, c.Line, "", "%s is given the power %s", name, cp)
		}
	}
	for _, o := range items(get(s, "security_opt")) {
		v := strings.ReplaceAll(o.Value, "=", ":")
		if strings.Contains(v, "unconfined") || v == "label:disable" || strings.Contains(v, "no-new-privileges:false") {
			r.add(maldoc.Warn, o.Line, "", "%s has a protection turned off: %s", name, o.Value)
		}
	}
	for _, d := range items(get(s, "devices")) {
		r.add(maldoc.Info, d.Line, "", "%s is given the host's device %s", name, strings.Split(d.Value, ":")[0])
	}
	for _, v := range items(get(s, "volumes")) {
		src, ro := "", false
		switch v.Kind {
		case yaml.ScalarNode:
			f := strings.Split(v.Value, ":")
			src = f[0]
			ro = len(f) > 2 && strings.Contains(f[2], "ro")
		case yaml.MappingNode:
			if t := get(v, "type"); t != nil && t.Value != "bind" {
				continue
			}
			if x := get(v, "source"); x != nil {
				src = x.Value
			}
			ro = truthy(get(v, "read_only"))
		}
		src = strings.TrimSuffix(src, "/")
		if src == "" && strings.HasPrefix(v.Value, "/:") {
			src = "/"
		}
		if strings.HasSuffix(src, "docker.sock") || strings.HasSuffix(src, "podman.sock") || strings.HasSuffix(src, "containerd.sock") {
			r.add(maldoc.Bad, v.Line, "", "%s is given the Docker socket %s: whoever controls the container controls the host as root (even read-only)", name, src)
			continue
		}
		if l, ok := hostDirs[src]; ok {
			if ro && l > maldoc.Info {
				l--
			}
			if ro {
				r.add(l, v.Line, "", "%s has the host's %s mounted in it, read-only", name, src)
			} else {
				r.add(l, v.Line, "", "%s has the host's %s mounted in it, writable", name, src)
			}
		}
	}
	for _, p := range items(get(s, "ports")) {
		var hostIP, published, target string
		switch p.Kind {
		case yaml.ScalarNode:
			v := strings.Split(p.Value, "/")[0]
			f := splitPort(v)
			switch len(f) {
			case 1:
				target = f[0]
			case 2:
				published, target = f[0], f[1]
			default:
				hostIP, published, target = strings.Trim(f[0], "[]"), f[1], f[2]
			}
		case yaml.MappingNode:
			if x := get(p, "host_ip"); x != nil {
				hostIP = x.Value
			}
			if x := get(p, "published"); x != nil {
				published = x.Value
			}
			if x := get(p, "target"); x != nil {
				target = x.Value
			}
		}
		if hostIP != "" && hostIP != "0.0.0.0" && hostIP != "::" {
			continue
		}
		if published == "" {
			published = target
		}
		if svc, ok := riskyPorts[target]; ok {
			r.add(maldoc.Warn, p.Line, "", "%s publishes %s (port %s) on every address of the host: other computers reach it, and Docker's rules pass by ufw; write 127.0.0.1:%s:%s if only this computer needs it", name, svc, published, published, target)
		} else {
			r.add(maldoc.Info, p.Line, "", "%s publishes port %s on every address of the host (Docker's rules pass by ufw); write 127.0.0.1:%s:%s if only this computer needs it", name, published, published, target)
		}
	}
	env := get(s, "environment")
	check := func(k, v string, line int) {
		if isSecretName(k) && literal(v) {
			r.add(maldoc.Warn, line, "", "%s has a secret written in the file: %s (keep it in an .env file left out of git, or in Docker secrets)", name, k)
		} else if isSecretName(k) && placeholder(v) {
			r.add(maldoc.Info, line, "", "%s has a placeholder for a secret: %s=%s (replace it before running: left as it is, every copy has the same known secret)", name, k, strings.TrimSpace(v))
		}
	}
	switch {
	case env != nil && env.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(env.Content); i += 2 {
			check(env.Content[i].Value, env.Content[i+1].Value, env.Content[i].Line)
		}
	default:
		for _, e := range items(env) {
			k, v, _ := strings.Cut(e.Value, "=")
			check(k, v, e.Line)
		}
	}
	if img := get(s, "image"); img != nil && img.Value != "" && !strings.Contains(img.Value, "$") && !strings.Contains(img.Value, "@sha256:") {
		n := img.Value[strings.LastIndex(img.Value, "/")+1:]
		if !strings.Contains(n, ":") || strings.HasSuffix(n, ":latest") {
			r.add(maldoc.Info, img.Line, "", "%s uses the image %s with no fixed version: it changes under you on the next pull", name, img.Value)
		}
	}
	if u := get(s, "user"); u != nil && (u.Value == "root" || u.Value == "0" || strings.HasPrefix(u.Value, "0:") || strings.HasPrefix(u.Value, "root:")) {
		r.add(maldoc.Info, u.Line, "", "%s is set to run as root", name)
	}
}

// splitPort splits "ip:host:container", keeping IPv6 in brackets whole.
func splitPort(v string) []string {
	if strings.HasPrefix(v, "[") {
		if i := strings.Index(v, "]:"); i > 0 {
			return append([]string{v[:i+1]}, strings.Split(v[i+2:], ":")...)
		}
	}
	return strings.Split(v, ":")
}
