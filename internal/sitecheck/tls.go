package sitecheck

import (
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"time"

	"twinfm/internal/maldoc"
)

var versions = []struct {
	v    uint16
	name string
}{{tls.VersionTLS10, "TLS 1.0"}, {tls.VersionTLS11, "TLS 1.1"}, {tls.VersionTLS12, "TLS 1.2"}, {tls.VersionTLS13, "TLS 1.3"}}

// weakSuites are tried over TLS 1.2, a group at a time.
var weakSuites = []struct {
	name   string
	suites []uint16
}{
	{"RC4", []uint16{tls.TLS_RSA_WITH_RC4_128_SHA, tls.TLS_ECDHE_RSA_WITH_RC4_128_SHA, tls.TLS_ECDHE_ECDSA_WITH_RC4_128_SHA}},
	{"3DES", []uint16{tls.TLS_RSA_WITH_3DES_EDE_CBC_SHA, tls.TLS_ECDHE_RSA_WITH_3DES_EDE_CBC_SHA}},
	{"RSA", []uint16{tls.TLS_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_RSA_WITH_AES_256_GCM_SHA384, tls.TLS_RSA_WITH_AES_128_CBC_SHA, tls.TLS_RSA_WITH_AES_256_CBC_SHA, tls.TLS_RSA_WITH_AES_128_CBC_SHA256}},
}

func dial(ctx context.Context, addr string, cfg *tls.Config, timeout time.Duration) (*tls.Conn, error) {
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: timeout}, Config: cfg}
	conn, err := d.DialContext(c, "tcp", addr)
	if err != nil {
		return nil, err
	}
	return conn.(*tls.Conn), nil
}

func (r *Report) certificate(ctx context.Context, addr, host string, o Options) (*tls.ConnectionState, error) {
	s := r.section("Certificate")
	// the chain is read as sent and checked below, to tell what is wrong
	conn, err := dial(ctx, addr, &tls.Config{ServerName: host, InsecureSkipVerify: true}, o.Timeout)
	if err != nil {
		return nil, err
	}
	cs := conn.ConnectionState()
	conn.Close()
	chain := cs.PeerCertificates
	if len(chain) == 0 {
		return nil, errors.New("the server sent no certificate")
	}
	leaf := chain[0]
	inter := x509.NewCertPool()
	for _, c := range chain[1:] {
		inter.AddCert(c)
	}
	_, verr := leaf.Verify(x509.VerifyOptions{Roots: o.Roots, Intermediates: inter, DNSName: host})
	names := strings.Join(append(append([]string{}, leaf.DNSNames...), ipNames(leaf)...), ", ")
	var he x509.HostnameError
	var ce x509.CertificateInvalidError
	var ue x509.UnknownAuthorityError
	switch {
	case verr == nil:
		s.add(maldoc.Info, "", "the certificate is valid for %s, from %s", host, issuer(leaf))
	case errors.As(verr, &he):
		s.add(maldoc.Bad, verr.Error(), "the certificate is not for %s: it names %s — browsers warn every visitor", host, names)
	case errors.As(verr, &ce) && ce.Reason == x509.Expired:
		if time.Now().Before(leaf.NotBefore) {
			s.add(maldoc.Bad, verr.Error(), "the certificate is not valid yet: from %s", leaf.NotBefore.Format("2006-01-02"))
		} else {
			s.add(maldoc.Bad, verr.Error(), "the certificate expired on %s — browsers warn every visitor", leaf.NotAfter.Format("2006-01-02"))
		}
	case errors.As(verr, &ue):
		switch {
		case len(chain) == 1 && leaf.Subject.String() == leaf.Issuer.String():
			s.add(maldoc.Bad, verr.Error(), "the certificate is signed by itself: browsers warn every visitor")
		case len(chain) == 1:
			s.add(maldoc.Bad, verr.Error(), "the server sends the certificate without its intermediate (%s): some browsers manage, programs and phones fail; send the full chain (fullchain.pem)", issuer(leaf))
		default:
			s.add(maldoc.Bad, verr.Error(), "the certificate is not from an authority browsers trust (%s)", issuer(leaf))
		}
	default:
		s.add(maldoc.Bad, verr.Error(), "the certificate does not hold: %s", verr.Error())
	}
	days := int(time.Until(leaf.NotAfter).Hours() / 24)
	if verr == nil || !errors.As(verr, &ce) {
		switch {
		case days <= 7:
			s.add(maldoc.Bad, "", "the certificate ends in %d days, on %s", days, leaf.NotAfter.Format("2006-01-02"))
		case days <= 20:
			s.add(maldoc.Warn, "", "the certificate ends in %d days, on %s: renewal usually comes 30 days before, so it may be failing", days, leaf.NotAfter.Format("2006-01-02"))
		default:
			s.add(maldoc.Info, "", "the certificate ends in %d days, on %s", days, leaf.NotAfter.Format("2006-01-02"))
		}
	}
	if k, ok := leaf.PublicKey.(*rsa.PublicKey); ok && k.N.BitLen() < 2048 {
		s.add(maldoc.Bad, "", "the certificate's key has %d bits: 2048 at least is needed", k.N.BitLen())
	}
	for i, c := range chain {
		if c.Subject.String() == c.Issuer.String() && i > 0 {
			continue
		}
		switch c.SignatureAlgorithm {
		case x509.SHA1WithRSA, x509.ECDSAWithSHA1, x509.MD5WithRSA, x509.MD2WithRSA, x509.DSAWithSHA1:
			s.add(maldoc.Bad, "", "a certificate of the chain is signed with %s, which browsers refuse: %s", c.SignatureAlgorithm.String(), c.Subject.CommonName)
		}
	}
	return &cs, nil
}

func issuer(c *x509.Certificate) string {
	if c.Issuer.CommonName != "" {
		if len(c.Issuer.Organization) > 0 {
			return c.Issuer.Organization[0] + " / " + c.Issuer.CommonName
		}
		return c.Issuer.CommonName
	}
	if len(c.Issuer.Organization) > 0 {
		return c.Issuer.Organization[0]
	}
	return c.Issuer.String()
}

func ipNames(c *x509.Certificate) []string {
	var out []string
	for _, ip := range c.IPAddresses {
		out = append(out, ip.String())
	}
	return out
}

func (r *Report) tlsVersions(ctx context.Context, addr, host string, o Options) {
	s := r.section("TLS")
	ok := map[string]bool{}
	var yes []string
	for _, v := range versions {
		conn, err := dial(ctx, addr, &tls.Config{ServerName: host, MinVersion: v.v, MaxVersion: v.v, InsecureSkipVerify: true}, o.Timeout)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		conn.Close()
		ok[v.name] = true
		yes = append(yes, v.name)
	}
	if len(yes) == 0 {
		s.add(maldoc.Bad, "", "no TLS version from 1.0 to 1.3 could be agreed on")
		return
	}
	s.add(maldoc.Info, "", "TLS versions accepted: %s", strings.Join(yes, ", "))
	if ok["TLS 1.0"] || ok["TLS 1.1"] {
		s.add(maldoc.Warn, "", "it still accepts TLS 1.0 or 1.1, retired in 2021 (RFC 8996): turn them off (nginx: ssl_protocols TLSv1.2 TLSv1.3;)")
	}
	if !ok["TLS 1.2"] && !ok["TLS 1.3"] {
		s.add(maldoc.Bad, "", "only retired TLS versions: browsers refuse the site")
	}
	if !ok["TLS 1.3"] {
		s.add(maldoc.Info, "", "TLS 1.3 is not offered: it is faster and leaves out the old ciphers")
	}
	if !ok["TLS 1.2"] && !ok["TLS 1.0"] && !ok["TLS 1.1"] {
		return // the old ciphers are only in TLS 1.2 and before
	}
	for _, w := range weakSuites {
		conn, err := dial(ctx, addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS12, CipherSuites: w.suites, InsecureSkipVerify: true}, o.Timeout)
		if err != nil {
			continue
		}
		name := tls.CipherSuiteName(conn.ConnectionState().CipherSuite)
		conn.Close()
		switch w.name {
		case "RC4":
			s.add(maldoc.Bad, name, "it accepts RC4, a broken cipher: %s", name)
		case "3DES":
			s.add(maldoc.Warn, name, "it accepts 3DES, open to the Sweet32 attack: %s", name)
		case "RSA":
			s.add(maldoc.Info, name, "it accepts ciphers without forward secrecy (RSA key exchange, %s): whoever gets the key later can read recorded traffic", name)
		}
	}
}
