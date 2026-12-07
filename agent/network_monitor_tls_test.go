//go:build testing

package agent

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestTLSCert returns a self-signed certificate from an httptest TLS server.
func newTestTLSCert(t *testing.T) (tls.Certificate, *x509.Certificate) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(server.Close)
	return server.TLS.Certificates[0], server.Certificate()
}

// serveTLS accepts connections on a local listener and completes a TLS handshake
// on each. It returns the listener's port.
func serveTLS(t *testing.T, cert tls.Certificate) uint16 {
	t.Helper()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.(*tls.Conn).Handshake()
			conn.Close()
		}
	}()
	return uint16(listener.Addr().(*net.TCPAddr).Port)
}

// serveSMTP runs a minimal SMTP server that offers STARTTLS when cert is set.
// The commands it receives are sent to the returned channel.
func serveSMTP(t *testing.T, cert *tls.Certificate) (uint16, <-chan string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	commands := make(chan string, 32)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			handleSMTP(conn, cert, commands)
		}
	}()
	return uint16(listener.Addr().(*net.TCPAddr).Port), commands
}

func handleSMTP(conn net.Conn, cert *tls.Certificate, commands chan<- string) {
	defer func() { conn.Close() }()
	reader := bufio.NewReader(conn)
	write := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	write("220 test.local ESMTP")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		command := strings.ToUpper(strings.Fields(line)[0])
		commands <- command
		switch command {
		case "EHLO":
			if _, isTLS := conn.(*tls.Conn); cert != nil && !isTLS {
				write("250-test.local")
				write("250 STARTTLS")
			} else {
				write("250 test.local")
			}
		case "STARTTLS":
			write("220 Ready to start TLS")
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*cert}})
			if tlsConn.Handshake() != nil {
				return
			}
			conn = tlsConn
			reader = bufio.NewReader(conn)
		case "QUIT":
			write("221 Bye")
			return
		default:
			write("502 Command not implemented")
		}
	}
}

func drain(commands <-chan string) []string {
	var got []string
	for {
		select {
		case command := <-commands:
			got = append(got, command)
		default:
			return got
		}
	}
}

func TestMonitorTCPTLS(t *testing.T) {
	cert, leaf := newTestTLSCert(t)
	port := serveTLS(t, cert)
	config := monitor.Config{Protocol: "tcp", Target: "127.0.0.1", Port: port, TLSMode: monitor.TLSModeTLS}
	probe := networkMonitorProbe(nil)

	t.Run("self-signed certificate fails verification", func(t *testing.T) {
		responseUs, err := probe(t.Context(), config)
		assert.Equal(t, int64(-1), responseUs)
		require.ErrorContains(t, err, "TLS handshake failed")
	})

	t.Run("skip verification", func(t *testing.T) {
		config := config
		config.SkipTLSVerify = true
		responseUs, err := probe(t.Context(), config)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, responseUs, int64(0))
	})

	t.Run("certificate is read without verification", func(t *testing.T) {
		info, err := checkCert(t.Context(), config)
		require.NoError(t, err)
		assert.Equal(t, leaf.NotAfter.UnixMilli(), info.Expires)
		assert.Equal(t, leaf.Issuer.CommonName, info.Issuer)
	})

	t.Run("plain TCP server fails the handshake", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		defer listener.Close()
		go func() {
			conn, err := listener.Accept()
			if err == nil {
				_, _ = conn.Write([]byte("SSH-2.0-OpenSSH\r\n"))
				conn.Close()
			}
		}()
		config := config
		config.Port = uint16(listener.Addr().(*net.TCPAddr).Port)
		config.SkipTLSVerify = true
		responseUs, err := probe(t.Context(), config)
		assert.Equal(t, int64(-1), responseUs)
		require.ErrorContains(t, err, "TLS handshake failed")
	})
}

func TestMonitorTCPSTARTTLS(t *testing.T) {
	cert, leaf := newTestTLSCert(t)
	probe := networkMonitorProbe(nil)

	t.Run("upgrades and quits", func(t *testing.T) {
		port, commands := serveSMTP(t, &cert)
		config := monitor.Config{Protocol: "tcp", Target: "127.0.0.1", Port: port, TLSMode: monitor.TLSModeSTARTTLS, SkipTLSVerify: true}
		responseUs, err := probe(t.Context(), config)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, responseUs, int64(0))
		assert.Eventually(t, func() bool { return len(commands) == 4 }, 2*time.Second, 10*time.Millisecond)
		assert.Equal(t, []string{"EHLO", "STARTTLS", "EHLO", "QUIT"}, drain(commands))
	})

	t.Run("self-signed certificate fails verification", func(t *testing.T) {
		port, _ := serveSMTP(t, &cert)
		config := monitor.Config{Protocol: "tcp", Target: "127.0.0.1", Port: port, TLSMode: monitor.TLSModeSTARTTLS}
		responseUs, err := probe(t.Context(), config)
		assert.Equal(t, int64(-1), responseUs)
		require.ErrorContains(t, err, "SMTP STARTTLS failed")
	})

	t.Run("certificate is read without verification", func(t *testing.T) {
		port, _ := serveSMTP(t, &cert)
		config := monitor.Config{Protocol: "tcp", Target: "127.0.0.1", Port: port, TLSMode: monitor.TLSModeSTARTTLS}
		info, err := checkCert(t.Context(), config)
		require.NoError(t, err)
		assert.Equal(t, leaf.NotAfter.UnixMilli(), info.Expires)
	})

	t.Run("server without STARTTLS", func(t *testing.T) {
		port, _ := serveSMTP(t, nil)
		config := monitor.Config{Protocol: "tcp", Target: "127.0.0.1", Port: port, TLSMode: monitor.TLSModeSTARTTLS, SkipTLSVerify: true}
		responseUs, err := probe(t.Context(), config)
		assert.Equal(t, int64(-1), responseUs)
		require.EqualError(t, err, "SMTP server does not offer STARTTLS")
	})

	t.Run("non-SMTP server", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		defer listener.Close()
		go func() {
			conn, err := listener.Accept()
			if err == nil {
				_, _ = conn.Write([]byte("SSH-2.0-OpenSSH\r\n"))
				conn.Close()
			}
		}()
		port := uint16(listener.Addr().(*net.TCPAddr).Port)
		config := monitor.Config{Protocol: "tcp", Target: "127.0.0.1", Port: port, TLSMode: monitor.TLSModeSTARTTLS, SkipTLSVerify: true}
		responseUs, err := probe(t.Context(), config)
		assert.Equal(t, int64(-1), responseUs)
		require.ErrorContains(t, err, "SMTP greeting failed")
	})
}

func TestMonitorTCPTLSUnknownMode(t *testing.T) {
	config := monitor.Config{Protocol: "tcp", Target: "127.0.0.1", Port: 1, TLSMode: "ssl"}
	responseUs, err := networkMonitorProbe(nil)(context.Background(), config)
	assert.Equal(t, int64(-1), responseUs)
	require.EqualError(t, err, "unknown monitor TLS mode: ssl")
}
