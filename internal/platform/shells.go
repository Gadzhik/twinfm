package platform

import (
	"path/filepath"
	"strings"
)

// Shell is a command interpreter the embedded terminal can run.
type Shell struct {
	Name string   // shown in the UI: bash, zsh, fish, pwsh, powershell, cmd…
	Path string   // absolute executable path
	Args []string // extra arguments
}

// Kind returns the quoting family of a shell: "posix", "fish", "powershell", "cmd" or "nu".
func (s Shell) Kind() string {
	n := strings.ToLower(filepath.Base(strings.ReplaceAll(s.Path, `\`, "/")))
	n = strings.TrimSuffix(n, ".exe")
	switch n {
	case "fish":
		return "fish"
	case "pwsh", "powershell":
		return "powershell"
	case "cmd":
		return "cmd"
	case "nu":
		return "nu"
	}
	return "posix"
}

// CdCommand returns the command line that changes the shell's directory.
func (s Shell) CdCommand(dir string) string {
	switch s.Kind() {
	case "powershell":
		return "Set-Location -LiteralPath '" + strings.ReplaceAll(dir, "'", "''") + "'"
	case "cmd":
		return `cd /d "` + dir + `"`
	case "fish":
		r := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
		return " cd -- '" + r.Replace(dir) + "'"
	case "nu":
		return "cd '" + strings.ReplaceAll(dir, "'", "") + "'"
	}
	return " cd -- '" + strings.ReplaceAll(dir, "'", `'\''`) + "'"
}

// ClearLine is sent before a command to discard what the user has typed.
func (s Shell) ClearLine() string {
	switch s.Kind() {
	case "powershell", "cmd":
		return "\x1b"
	}
	return "\x15" // Ctrl+U
}

// FindShell picks a shell by name or path from the available ones,
// falling back to the default.
func FindShell(name string) Shell {
	shells := Shells()
	for _, s := range shells {
		if name != "" && (s.Name == name || s.Path == name) {
			return s
		}
	}
	return shells[0]
}
