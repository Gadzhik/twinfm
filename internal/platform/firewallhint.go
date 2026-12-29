package platform

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// unitActive says whether a systemd unit runs; tests replace it.
var unitActive = func(unit string) bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	return exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil
}

// FirewallOpen names the firewall that is on (ufw or firewalld, Linux)
// and the command that lets other devices reach the TCP ports, or "" and
// "" when there is none that TwinFM knows. Nothing is changed: the user
// runs the command (it needs the administrator's password).
func FirewallOpen(ports ...int) (name, command string) {
	if runtime.GOOS != "linux" || len(ports) == 0 {
		return "", ""
	}
	switch {
	case unitActive("ufw"):
		var c []string
		for _, p := range ports {
			c = append(c, fmt.Sprintf("sudo ufw allow %d/tcp", p))
		}
		return "ufw", strings.Join(c, " && ")
	case unitActive("firewalld"):
		var c []string
		for _, p := range ports {
			c = append(c, fmt.Sprintf("--add-port=%d/tcp", p))
		}
		return "firewalld", "sudo firewall-cmd --permanent " + strings.Join(c, " ") + " && sudo firewall-cmd --reload"
	}
	return "", ""
}
