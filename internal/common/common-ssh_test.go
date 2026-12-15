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

// handshake runs an in-memory SSH handshake with the given key exchanges on
// each side and reports whether it succeeded.
func handshake(t *testing.T, clientKex, serverKex []string) error {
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
		return err
	}
	conn.Close()
	return <-serverErr
}

func TestDefaultKeyExchangesPreferHybridPQ(t *testing.T) {
	require.Equal(t, ssh.KeyExchangeMLKEM768X25519, DefaultKeyExchanges[0])
	require.Contains(t, DefaultKeyExchanges, ssh.KeyExchangeCurve25519)
}

func TestDefaultKeyExchangesInterop(t *testing.T) {
	pqOnly := []string{ssh.KeyExchangeMLKEM768X25519}
	classicalOnly := []string{ssh.KeyExchangeCurve25519}

	// New hub and new agent can agree on the hybrid exchange.
	require.NoError(t, handshake(t, DefaultKeyExchanges, pqOnly))
	require.NoError(t, handshake(t, pqOnly, DefaultKeyExchanges))
	// Older hubs/agents that only offer curve25519 keep working.
	require.NoError(t, handshake(t, classicalOnly, DefaultKeyExchanges))
	require.NoError(t, handshake(t, DefaultKeyExchanges, classicalOnly))
	// Sanity check: the harness does fail when there is no common exchange.
	require.Error(t, handshake(t, classicalOnly, pqOnly))
}
