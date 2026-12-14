package osint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"twinfm/internal/platform"
)

// MaxOutput is how much of a program's output is kept for the report (and
// the model): the end is cut, and the report says so.
const MaxOutput = 24 << 10

// RunTimeout stops a program that runs too long (SpiderFoot can take an
// hour on a big domain).
var RunTimeout = 20 * time.Minute

// ansiRe: colours (CSI) and links (OSC 8) of terminal output
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\r`)

// noiseRe is what a program prints about itself, not about the target:
// gau's warning that it has no config file (an empty one would clear its
// defaults, so none is made).
var noiseRe = regexp.MustCompile(`(?m)^time="[^"]*" level=warning msg="error reading config: Config file \S+ not found, using default config"\n?`)

// Run starts t for target without a shell (the target is one argument,
// never read as a command) and returns what it printed, cleaned of
// colours. dir is the folder of a local target (mounted in the toolbox).
func Run(ctx context.Context, t Tool, target, dir string) (string, error) {
	if t.console {
		return "", fmt.Errorf("%s is interactive: run it in the terminal", t.Name)
	}
	argv, ok := t.Argv(target, dir)
	if !ok {
		return "", fmt.Errorf("%s is not installed and the OSINT toolbox is not built", t.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, RunTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if dir != "" && t.Bin() != "" {
		cmd.Dir = dir
	}
	platform.HideWindow(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	s := noiseRe.ReplaceAllString(ansiRe.ReplaceAllString(out.String(), ""), "")
	if len(s) > MaxOutput {
		s = s[:MaxOutput] + fmt.Sprintf("\n… (cut: %d bytes in all)", len(s))
	}
	s = strings.TrimSpace(s)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return s, fmt.Errorf("%s ran longer than %v and was stopped", t.Name, RunTimeout)
	case ctx.Err() != nil:
		return s, ctx.Err()
	case err != nil && s == "":
		return s, err
	}
	return s, nil // a non-zero exit with output: the output says why
}
