package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"time"

	"github.com/henrygd/beszel/internal/entities/monitor"
)

// monitorTCPTLS measures the time to connect to a TCP target and negotiate TLS
// as config.TLSMode requires, excluding DNS resolution. The certificate is
// verified unless config.SkipTLSVerify is set.
// Returns -1 and an error on failure.
func monitorTCPTLS(ctx context.Context, config monitor.Config) (int64, error) {
	_, responseUs, err := handshakeMonitorTLS(ctx, config, !config.SkipTLSVerify)
	if err != nil {
		return -1, err
	}
	return responseUs, nil
}

// handshakeMonitorTLS connects to a TCP monitor's target and negotiates TLS as
// its TLSMode requires. It returns the TLS connection state and the time from
// the start of the connection to the finished handshake, excluding DNS
// resolution. For STARTTLS the time also covers the SMTP greeting and EHLO
// exchanges. If verify is false, the certificate chain is not verified, so an
// expired or self-signed certificate can still be read.
func handshakeMonitorTLS(ctx context.Context, config monitor.Config, verify bool) (tls.ConnectionState, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, monitor.MaxProbeTimeout)
	defer cancel()

	conn, start, err := dialMonitorTCP(ctx, config.Target, config.Port, config.IPVersion)
	if err != nil {
		return tls.ConnectionState{}, -1, err
	}
	defer conn.Close()
	// net/smtp takes no context, so bound every read and write by the probe
	// deadline, and close the connection early if the monitor is stopped.
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	tlsConfig := &tls.Config{ServerName: config.Target, InsecureSkipVerify: !verify}
	switch config.TLSMode {
	case monitor.TLSModeTLS:
		tlsConn := tls.Client(conn, tlsConfig)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return tls.ConnectionState{}, -1, fmt.Errorf("TLS handshake failed: %w", err)
		}
		responseUs := time.Since(start).Microseconds()
		return tlsConn.ConnectionState(), responseUs, nil
	case monitor.TLSModeSTARTTLS:
		return smtpStartTLS(conn, start, config.Target, tlsConfig)
	default:
		return tls.ConnectionState{}, -1, fmt.Errorf("unknown monitor TLS mode: %s", config.TLSMode)
	}
}

// smtpHelloName is the name the agent gives in EHLO. It is the net/smtp default;
// servers that are picky about the name reject later commands, not EHLO itself.
const smtpHelloName = "localhost"

// smtpStartTLS speaks SMTP over conn: it reads the greeting, sends EHLO,
// upgrades the connection with STARTTLS (which repeats EHLO over TLS) and ends
// the session with QUIT. The response time is taken once the server has
// answered EHLO over TLS, so a slow or missing QUIT reply does not count.
func smtpStartTLS(conn net.Conn, start time.Time, host string, tlsConfig *tls.Config) (tls.ConnectionState, int64, error) {
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return tls.ConnectionState{}, -1, fmt.Errorf("SMTP greeting failed: %w", err)
	}
	defer client.Close()
	if err := client.Hello(smtpHelloName); err != nil {
		return tls.ConnectionState{}, -1, fmt.Errorf("SMTP EHLO failed: %w", err)
	}
	if ok, _ := client.Extension("STARTTLS"); !ok {
		return tls.ConnectionState{}, -1, errors.New("SMTP server does not offer STARTTLS")
	}
	if err := client.StartTLS(tlsConfig); err != nil {
		return tls.ConnectionState{}, -1, fmt.Errorf("SMTP STARTTLS failed: %w", err)
	}
	responseUs := time.Since(start).Microseconds()
	state, _ := client.TLSConnectionState()
	// QUIT is a courtesy: the server has already answered EHLO over TLS.
	_ = client.Quit()
	return state, responseUs, nil
}
