package vfs

import (
	"context"
	"io"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Runner is a file system that can also run shell commands where its
// files are (a server connected over SSH).
type Runner interface {
	// Run starts cmdline in dir with its output (stdout and stderr) going
	// to out; wait returns when it ends. Cancelling ctx stops it.
	Run(ctx context.Context, dir, cmdline string, out io.Writer) (wait func() error, err error)
	// Where names the place, for titles: user@host.
	Where() string
}

// ShQuote quotes s for a POSIX shell.
func ShQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Where is user@host.
func (s *SFTP) Where() string { return s.params.User + "@" + s.params.Host }

// Run runs cmdline on the server, in dir, through the login shell. A
// terminal is asked for, so that closing the session (ctx cancelled)
// hangs the command up; its output then comes with \r\n line ends.
func (s *SFTP) Run(ctx context.Context, dir, cmdline string, out io.Writer) (func() error, error) {
	sess, err := s.ssh.NewSession()
	if err != nil {
		return nil, err
	}
	// "dumb": no colours or cursor games from well-behaved tools
	_ = sess.RequestPty("dumb", 50, 200, ssh.TerminalModes{ssh.ECHO: 0})
	sess.Stdout, sess.Stderr = out, out
	if err := sess.Start("cd " + ShQuote(dir) + " && " + cmdline); err != nil {
		sess.Close()
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() {
		_ = sess.Signal(ssh.SIGTERM)
		_ = sess.Close()
	})
	return func() error {
		err := sess.Wait()
		stop()
		sess.Close()
		return err
	}, nil
}
