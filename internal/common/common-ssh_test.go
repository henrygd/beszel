//go:build testing

package common

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

// handshake runs an SSH handshake over loopback TCP with the given key exchanges
// on each side and returns the negotiated key exchange.
func handshake(t *testing.T, clientKex, serverKex []string) (string, error) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(priv)
	require.NoError(t, err)

	serverConf := &ssh.ServerConfig{
		NoClientAuth: true,
		Config:       ssh.Config{KeyExchanges: serverKex, Ciphers: DefaultCiphers, MACs: DefaultMACs},
	}
	serverConf.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	serverErr := make(chan error, 1)
	go func() {
		c2, err := ln.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer c2.Close()
		conn, _, _, err := ssh.NewServerConn(c2, serverConf)
		if err == nil {
			conn.Close()
		}
		serverErr <- err
	}()

	clientConf := &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Config:          ssh.Config{KeyExchanges: clientKex, Ciphers: DefaultCiphers, MACs: DefaultMACs},
	}
	c1, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer c1.Close()
	conn, _, _, err := ssh.NewClientConn(c1, ln.Addr().String(), clientConf)
	if err != nil {
		c1.Close()
		<-serverErr
		return "", err
	}
	kex := conn.(ssh.AlgorithmsConnMetadata).Algorithms().KeyExchange
	conn.Close()
	return kex, <-serverErr
}

func TestDefaultKeyExchangesPreferHybridPQ(t *testing.T) {
	require.Equal(t, ssh.KeyExchangeMLKEM768X25519, DefaultKeyExchanges[0])
	require.Contains(t, DefaultKeyExchanges, ssh.KeyExchangeCurve25519)
}

func TestDefaultKeyExchangesInterop(t *testing.T) {
	classicalOnly := []string{ssh.KeyExchangeCurve25519}

	tests := []struct {
		name      string
		clientKex []string
		serverKex []string
		want      string
	}{
		{"new hub and new agent", DefaultKeyExchanges, DefaultKeyExchanges, ssh.KeyExchangeMLKEM768X25519},
		{"older hub and new agent", classicalOnly, DefaultKeyExchanges, ssh.KeyExchangeCurve25519},
		{"new hub and older agent", DefaultKeyExchanges, classicalOnly, ssh.KeyExchangeCurve25519},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kex, err := handshake(t, tt.clientKex, tt.serverKex)
			require.NoError(t, err)
			require.Equal(t, tt.want, kex)
		})
	}

	// Sanity check: the harness does fail when there is no common exchange.
	_, err := handshake(t, classicalOnly, []string{ssh.KeyExchangeMLKEM768X25519})
	require.Error(t, err)
}
