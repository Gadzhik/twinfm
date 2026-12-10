// Package sshtest is an SSH server for tests: password login, the sftp
// subsystem over the local file system, and commands run with the local
// sh (exec requests, a pty request accepted). Closing a session stops
// its command.
package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"io"
	"net"
	"os/exec"
	"sync"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Server is a running test server.
type Server struct {
	ln   net.Listener
	cfg  *ssh.ServerConfig
	mu   sync.Mutex
	cmds []string
}

// Start listens on 127.0.0.1 and accepts user/password.
func Start(user, password string) (*Server, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if c.User() == user && string(p) == password {
				return nil, nil
			}
			return nil, io.EOF
		},
	}}
	s.cfg.AddHostKey(signer)
	s.ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	go s.accept()
	return s, nil
}

// Port is the port the server listens on.
func (s *Server) Port() int { return s.ln.Addr().(*net.TCPAddr).Port }

// Close stops listening.
func (s *Server) Close() error { return s.ln.Close() }

// Commands returns the command lines run so far.
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.cmds...)
}

func (s *Server) accept() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.serve(c)
	}
}

func (s *Server) serve(c net.Conn) {
	_, chans, reqs, err := ssh.NewServerConn(c, s.cfg)
	if err != nil {
		c.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "only sessions")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go s.session(ch, creqs)
	}
}

func payloadString(b []byte) string {
	if len(b) < 4 {
		return ""
	}
	n := binary.BigEndian.Uint32(b)
	if int(n) > len(b)-4 {
		return ""
	}
	return string(b[4 : 4+n])
}

func (s *Server) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for r := range reqs {
		switch r.Type {
		case "pty-req", "env":
			_ = r.Reply(true, nil)
		case "subsystem":
			if payloadString(r.Payload) != "sftp" {
				_ = r.Reply(false, nil)
				continue
			}
			_ = r.Reply(true, nil)
			srv, err := sftp.NewServer(ch)
			if err == nil {
				_ = srv.Serve()
			}
			return
		case "exec":
			line := payloadString(r.Payload)
			s.mu.Lock()
			s.cmds = append(s.cmds, line)
			s.mu.Unlock()
			_ = r.Reply(true, nil)
			cmd := exec.Command("sh", "-c", line)
			cmd.Stdout, cmd.Stderr = ch, ch.Stderr()
			if err := cmd.Start(); err != nil {
				return
			}
			done := make(chan struct{})
			go func() { // a signal, or the client closing the session, stops the command
				for r := range reqs {
					if r.Type == "signal" {
						_ = cmd.Process.Kill()
					}
					if r.WantReply {
						_ = r.Reply(false, nil)
					}
				}
				select {
				case <-done:
				default:
					_ = cmd.Process.Kill()
				}
			}()
			code := 0
			if err := cmd.Wait(); err != nil {
				code = 255
				if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() >= 0 {
					code = ee.ExitCode()
				}
			}
			close(done)
			_ = ch.CloseWrite()
			st := make([]byte, 4)
			binary.BigEndian.PutUint32(st, uint32(code))
			_, _ = ch.SendRequest("exit-status", false, st)
			return
		default:
			_ = r.Reply(false, nil)
		}
	}
}
