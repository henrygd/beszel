package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/monitor"
)

// certCheckInterval is how often a certificate is re-read, so renewals show up
// within the hour.
const certCheckInterval = time.Hour

// certChecker fetches the leaf certificate a monitor's target presents.
type certChecker func(ctx context.Context, config monitor.Config) (monitor.CertInfo, error)

// certCheckEnabled reports whether a monitor's certificate is checked, which is
// the case for every HTTP monitor with an https target and every TCP monitor
// with a TLS mode.
func certCheckEnabled(config monitor.Config) bool {
	switch config.Protocol {
	case "http":
		return len(config.Target) > 8 && strings.EqualFold(config.Target[:8], "https://")
	case "tcp":
		return config.TLSMode != monitor.TLSModeNone
	default:
		return false
	}
}

// checkCert reads the leaf certificate presented by a monitor's target. The
// chain is not verified, so expired or self-signed certificates are still
// reported. It connects over the monitor's IP version, since each family may
// reach a different server.
func checkCert(ctx context.Context, config monitor.Config) (monitor.CertInfo, error) {
	if config.Protocol == "tcp" {
		state, _, err := handshakeMonitorTLS(ctx, config, false)
		if err != nil {
			return monitor.CertInfo{}, err
		}
		return leafCertInfo(state.PeerCertificates)
	}
	return checkHTTPSCert(ctx, config.Target, config.IPVersion)
}

// checkHTTPSCert reads the leaf certificate presented by an HTTPS target.
func checkHTTPSCert(ctx context.Context, target string, ipVersion uint8) (monitor.CertInfo, error) {
	address, host, err := certAddress(target)
	if err != nil {
		return monitor.CertInfo{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, monitor.MaxProbeTimeout)
	defer cancel()
	dialer := tls.Dialer{Config: &tls.Config{ServerName: host, InsecureSkipVerify: true}}
	conn, err := dialer.DialContext(ctx, monitor.Network("tcp", ipVersion), address)
	if err != nil {
		return monitor.CertInfo{}, lookupError(err, ipVersion, host)
	}
	defer conn.Close()
	return leafCertInfo(conn.(*tls.Conn).ConnectionState().PeerCertificates)
}

// leafCertInfo returns the expiry and issuer of the first (leaf) certificate.
func leafCertInfo(certs []*x509.Certificate) (monitor.CertInfo, error) {
	if len(certs) == 0 {
		return monitor.CertInfo{}, errors.New("no peer certificates")
	}
	leaf := certs[0]
	return monitor.CertInfo{
		Expires: leaf.NotAfter.UnixMilli(),
		Issuer:  leaf.Issuer.CommonName,
	}, nil
}

// certAddress returns the dial address and server name for an HTTPS URL.
func certAddress(target string) (address, host string, err error) {
	u, err := url.Parse(target)
	if err != nil {
		return "", "", err
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", "", fmt.Errorf("certificate check requires an https target: %s", target)
	}
	host = u.Hostname()
	if host == "" {
		return "", "", fmt.Errorf("missing host in target: %s", target)
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(host, port), host, nil
}
