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
var noiseRe = regexp.MustCompile(`(?m)^time="[^"]*" level=warning msg="error reading config: Config file \S+ not found, using default config"\n?` +
	// a Python program's traceback (Maigret's for a site its own database
	// breaks); the error line it logs before it stays
	`|(?ms)^Traceback \(most recent call last\):\n.*?^\w+(?:Error|Exception): [^\n]*\n?`)

// lineEnds: Windows line ends, and a progress bar's carriage returns
// (each a frame) as lines, not run into one
var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// holeheOutput is holehe's answer in short: where the address is used,
// how many sites said it is not, and the ones that did not answer (a rate
// limit or a refusal: those are not checked, which --only-used hid, so
// "used nowhere" looked like a finding). Its banner and progress bar go.
// Output that is not holehe's list is given back as it is.
func holeheOutput(s string) string {
	var used, limited []string
	notUsed, summary := 0, ""
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "[+] Email used,"): // the legend
		case strings.HasPrefix(l, "[+] "):
			used = append(used, strings.TrimPrefix(l, "[+] "))
		case strings.HasPrefix(l, "[-] "):
			notUsed++
		case strings.HasPrefix(l, "[x] "):
			limited = append(limited, strings.TrimPrefix(l, "[x] "))
		case strings.Contains(l, "websites checked in"):
			summary = l
		}
	}
	if summary == "" && len(used)+notUsed+len(limited) == 0 {
		return s
	}
	var b strings.Builder
	if len(used) > 0 {
		fmt.Fprintf(&b, "used on %d: %s\n", len(used), strings.Join(used, ", "))
	} else {
		b.WriteString("used on none of the sites that answered\n")
	}
	fmt.Fprintf(&b, "not used: %d sites\n", notUsed)
	if len(limited) > 0 {
		fmt.Fprintf(&b, "not checked, the site limited or refused the request (try again later, or from another address): %d: %s\n", len(limited), strings.Join(limited, ", "))
	}
	if summary != "" {
		b.WriteString(summary + "\n")
	}
	return b.String()
}

// Run starts t for target without a shell (the target is one argument,
// never read as a command) and returns what it printed, cleaned of
// colours. dir is the folder of a local target (mounted in the toolbox).
func Run(ctx context.Context, t Tool, target, dir string) (string, error) {
	if t.console {
		return "", fmt.Errorf("%s is interactive: run it in the terminal", t.Name)
	}
	if OptionLike(target) {
		return "", fmt.Errorf("%q starts with \"-\": %s would take it for an option, not a target", target, t.Name)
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
	s := noiseRe.ReplaceAllString(ansiRe.ReplaceAllString(lineEnds.Replace(out.String()), ""), "")
	if t.ID == "holehe" {
		s = holeheOutput(s)
	}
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
