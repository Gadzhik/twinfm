// twinfm-relay joins two TwinFM that cannot reach each other: both
// connect out to it, and it passes the bytes between them. They stay
// encrypted end to end (TLS between the two TwinFM, keys checked at the
// ends): the relay sees neither files nor names.
//
//	TWINFM_RELAY_SECRET=… twinfm-relay -listen :47391
//	twinfm-relay -listen :47391 -secret-file /etc/twinfm-relay.secret
//
// The same password is set in each TwinFM (Other computers → Relay…).
// Without one, anyone who finds the relay can pass bytes through it.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"twinfm/internal/peer"
)

func main() {
	listen := flag.String("listen", fmt.Sprintf(":%d", peer.DefaultRelayPort), "address to listen on")
	secretFile := flag.String("secret-file", "", "file with the relay's password (else $TWINFM_RELAY_SECRET)")
	open := flag.Bool("no-password", false, "run without a password (anyone may use the relay)")
	quiet := flag.Bool("quiet", false, "no log of connections")
	flag.Parse()

	secret := os.Getenv("TWINFM_RELAY_SECRET")
	if *secretFile != "" {
		b, err := os.ReadFile(*secretFile)
		if err != nil {
			log.Fatal(err)
		}
		secret = strings.TrimSpace(string(b))
	}
	if secret == "" && !*open {
		log.Fatal("no password: set TWINFM_RELAY_SECRET or -secret-file (or -no-password to let anyone use it)")
	}
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	r := &peer.Relay{Secret: secret}
	if !*quiet {
		r.Log = log.New(os.Stderr, "", log.LstdFlags)
	}
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		<-ch
		r.Close()
	}()
	log.Printf("TwinFM relay on %s", l.Addr())
	if err := r.Serve(l); err != nil && !strings.Contains(err.Error(), "closed") {
		log.Fatal(err)
	}
}
