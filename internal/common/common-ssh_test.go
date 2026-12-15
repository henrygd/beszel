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

func TestDefaultKeyExchanges(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(key)
	require.NoError(t, err)

	older := []string{ssh.KeyExchangeCurve25519}
	tests := []struct {
		name       string
		hub, agent []string
		want       string
	}{
		{"new hub and new agent", DefaultKeyExchanges, DefaultKeyExchanges, ssh.KeyExchangeMLKEM768X25519},
		{"older hub and new agent", older, DefaultKeyExchanges, ssh.KeyExchangeCurve25519},
		{"new hub and older agent", DefaultKeyExchanges, older, ssh.KeyExchangeCurve25519},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			defer ln.Close()

			go func() {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				config := &ssh.ServerConfig{NoClientAuth: true, Config: ssh.Config{KeyExchanges: tt.agent}}
				config.AddHostKey(signer)
				if server, _, _, err := ssh.NewServerConn(conn, config); err == nil {
					_ = server.Wait()
				}
			}()

			client, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
				HostKeyCallback: ssh.InsecureIgnoreHostKey(),
				Config:          ssh.Config{KeyExchanges: tt.hub},
			})
			require.NoError(t, err)
			defer client.Close()
			require.Equal(t, tt.want, client.Conn.(ssh.AlgorithmsConnMetadata).Algorithms().KeyExchange)
		})
	}
}
