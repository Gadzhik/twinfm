// Package platform contains OS-specific helpers.
package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// OpenDefault opens a file with the system's default application.
func OpenDefault(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	case "darwin":
		cmd = exec.Command("open", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	return cmd.Start()
}

// OpenTerminal opens a terminal emulator in dir.
func OpenTerminal(dir string) error {
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("wt.exe"); err == nil {
			return exec.Command(p, "-d", dir).Start()
		}
		cmd := exec.Command("cmd", "/c", "start", "cmd.exe")
		cmd.Dir = dir
		return cmd.Start()
	}
	candidates := []string{}
	if t := os.Getenv("TERMINAL"); t != "" {
		candidates = append(candidates, t)
	}
	candidates = append(candidates, "xdg-terminal-exec", "alacritty", "ghostty", "kitty", "foot",
		"wezterm", "gnome-terminal", "konsole", "xfce4-terminal", "xterm")
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			cmd := exec.Command(p)
			cmd.Dir = dir
			return cmd.Start()
		}
	}
	return fmt.Errorf("no terminal emulator found (set $TERMINAL)")
}

// OpenEditor opens a file in an external editor ($VISUAL/$EDITOR or default app).
func OpenEditor(path string) error {
	return OpenDefault(path)
}

// RunShell runs a command line in dir, detached, in the system shell.
func RunShell(dir, cmdline string) (string, error) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", cmdline)
	} else {
		sh := os.Getenv("SHELL")
		if sh == "" {
			sh = "/bin/sh"
		}
		cmd = exec.Command(sh, "-c", cmdline)
	}
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Trash moves a local file or directory to the system trash.
func Trash(path string) error {
	if runtime.GOOS == "windows" {
		return trashWindows(path)
	}
	return trashFreedesktop(path)
}

func trashWindows(path string) error {
	ps := `Add-Type -AssemblyName Microsoft.VisualBasic; ` +
		`$p = $env:TWINFM_TRASH; ` +
		`if (Test-Path -LiteralPath $p -PathType Container) { [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteDirectory($p,'OnlyErrorDialogs','SendToRecycleBin') } ` +
		`else { [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile($p,'OnlyErrorDialogs','SendToRecycleBin') }`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.Env = append(os.Environ(), "TWINFM_TRASH="+path)
	hideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("recycle bin: %v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func trashFreedesktop(path string) error {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		h, _ := os.UserHomeDir()
		data = filepath.Join(h, ".local", "share")
	}
	trash := filepath.Join(data, "Trash")
	files, info := filepath.Join(trash, "files"), filepath.Join(trash, "info")
	if err := os.MkdirAll(files, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(info, 0o700); err != nil {
		return err
	}
	abs, _ := filepath.Abs(path)
	base := filepath.Base(abs)
	name := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(filepath.Join(files, name)); os.IsNotExist(err) {
			if _, err := os.Lstat(filepath.Join(info, name+".trashinfo")); os.IsNotExist(err) {
				break
			}
		}
		ext := filepath.Ext(base)
		name = fmt.Sprintf("%s.%d%s", strings.TrimSuffix(base, ext), i, ext)
	}
	infoText := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n",
		urlEscapePath(abs), time.Now().Format("2006-01-02T15:04:05"))
	infoPath := filepath.Join(info, name+".trashinfo")
	if err := os.WriteFile(infoPath, []byte(infoText), 0o600); err != nil {
		return err
	}
	if err := os.Rename(abs, filepath.Join(files, name)); err != nil {
		os.Remove(infoPath)
		return fmt.Errorf("cannot move to trash (different volume?): %w", err)
	}
	return nil
}

func urlEscapePath(p string) string {
	var b strings.Builder
	for _, c := range []byte(p) {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			strings.IndexByte("/-_.~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// HideWindow keeps a console program from flashing a window on Windows.
func HideWindow(cmd *exec.Cmd) { hideWindow(cmd) }
