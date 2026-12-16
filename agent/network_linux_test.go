//go:build linux && testing

package agent

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestListTcpConnectionsSkipsProcesses verifies that sockets are listed without
// walking process fds, in which case our own listener would have a PID.
func TestListTcpConnectionsSkipsProcesses(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	port := uint32(l.Addr().(*net.TCPAddr).Port)

	conns, err := listTcpConnections()
	require.NoError(t, err)

	found := false
	for _, conn := range conns {
		assert.Zero(t, conn.Pid)
		if conn.Laddr.Port == port && conn.Status == "LISTEN" {
			found = true
		}
	}
	assert.True(t, found, "listener not found")
}

func BenchmarkListTcpConnections(b *testing.B) {
	for b.Loop() {
		if _, err := listTcpConnections(); err != nil {
			b.Fatal(err)
		}
	}
}
