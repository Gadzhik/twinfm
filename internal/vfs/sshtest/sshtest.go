// Package sshtest is an SSH server for tests: password login, the sftp
// subsystem over the local file system, and commands run with the local
// sh (exec requests, a pty request accepted). Closing a session stops
// its command.
package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os/exec"
	"sync"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Server is a running test server.
type Server struct {
	ln    net.Listener
	cfg   *ssh.ServerConfig
	mu    sync.Mutex
	cmds  []string
	dials []string // direct-tcpip targets asked for (ssh -L, jump hosts)
}

// Dials returns the host:port the clients asked the server to connect to.
func (s *Server) Dials() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.dials...)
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
	sc, chans, reqs, err := ssh.NewServerConn(c, s.cfg)
	if err != nil {
		c.Close()
		return
	}
	go s.global(sc, reqs)
	for nc := range chans {
		if nc.ChannelType() == "direct-tcpip" {
			go s.direct(nc)
			continue
		}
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

// direct connects a client's channel to host:port (ssh -L, ProxyJump).
func (s *Server) direct(nc ssh.NewChannel) {
	var m struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(nc.ExtraData(), &m); err != nil {
		nc.Reject(ssh.ConnectionFailed, "bad request")
		return
	}
	addr := net.JoinHostPort(m.Host, fmt.Sprint(m.Port))
	s.mu.Lock()
	s.dials = append(s.dials, addr)
	s.mu.Unlock()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		nc.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, creqs, err := nc.Accept()
	if err != nil {
		conn.Close()
		return
	}
	go ssh.DiscardRequests(creqs)
	pipe(ch, conn)
}

func pipe(ch ssh.Channel, conn net.Conn) {
	go func() { io.Copy(ch, conn); ch.CloseWrite() }()
	io.Copy(conn, ch)
	conn.Close()
	ch.Close()
}

// global answers "tcpip-forward" (ssh -R): the server listens on
// 127.0.0.1 and sends what comes to the client.
func (s *Server) global(sc *ssh.ServerConn, reqs <-chan *ssh.Request) {
	lns := map[string]net.Listener{}
	defer func() {
		for _, ln := range lns {
			ln.Close()
		}
	}()
	for r := range reqs {
		var m struct {
			Addr string
			Port uint32
		}
		switch r.Type {
		case "tcpip-forward":
			if ssh.Unmarshal(r.Payload, &m) != nil {
				r.Reply(false, nil)
				continue
			}
			ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(m.Port)))
			if err != nil {
				r.Reply(false, nil)
				continue
			}
			port := uint32(ln.Addr().(*net.TCPAddr).Port)
			lns[fmt.Sprint(m.Addr, ":", m.Port)] = ln
			r.Reply(true, ssh.Marshal(struct{ Port uint32 }{port}))
			go func(addr string) {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					ra := c.RemoteAddr().(*net.TCPAddr)
					ch, creqs, err := sc.OpenChannel("forwarded-tcpip", ssh.Marshal(struct {
						Addr       string
						Port       uint32
						OriginAddr string
						OriginPort uint32
					}{addr, port, ra.IP.String(), uint32(ra.Port)}))
					if err != nil {
						c.Close()
						continue
					}
					go ssh.DiscardRequests(creqs)
					go pipe(ch, c)
				}
			}(m.Addr)
		case "cancel-tcpip-forward":
			if ssh.Unmarshal(r.Payload, &m) == nil {
				if ln, ok := lns[fmt.Sprint(m.Addr, ":", m.Port)]; ok {
					ln.Close()
				}
			}
			r.Reply(true, nil)
		default:
			if r.WantReply {
				r.Reply(false, nil)
			}
		}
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
