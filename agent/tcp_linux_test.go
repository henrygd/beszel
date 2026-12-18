//go:build linux && testing

package agent

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const tcpFixtureDir = "test-data/proc_net"

func TestReadTcpConnections(t *testing.T) {
	counts, err := readTcpConnections(tcpFixtureDir)
	require.NoError(t, err)
	// CurrEstab 22, tw 4, inuse 19 + inuse6 20 + tw 4
	assert.Equal(t, [3]uint32{22, 4, 43}, counts)
}

func TestReadTcpConnectionsWithoutIPv6(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, dir, "sockstat")
	copyFixture(t, dir, "snmp")
	counts, err := readTcpConnections(dir)
	require.NoError(t, err)
	assert.Equal(t, [3]uint32{22, 4, 23}, counts)
}

func TestReadTcpConnectionsErrors(t *testing.T) {
	t.Run("missing sockstat", func(t *testing.T) {
		dir := t.TempDir()
		copyFixture(t, dir, "snmp")
		counts, err := readTcpConnections(dir)
		assert.Error(t, err)
		assert.Zero(t, counts)
	})
	t.Run("missing snmp", func(t *testing.T) {
		dir := t.TempDir()
		copyFixture(t, dir, "sockstat")
		counts, err := readTcpConnections(dir)
		assert.Error(t, err)
		assert.Zero(t, counts)
	})
	t.Run("no tcp line in sockstat", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "sockstat"), "sockets: used 5\nUDP: inuse 1 mem 0\n")
		copyFixture(t, dir, "snmp")
		counts, err := readTcpConnections(dir)
		assert.Error(t, err)
		assert.Zero(t, counts)
	})
	t.Run("no tcp lines in snmp", func(t *testing.T) {
		dir := t.TempDir()
		copyFixture(t, dir, "sockstat")
		writeFile(t, filepath.Join(dir, "snmp"), "Udp: InDatagrams NoPorts\nUdp: 1 2\n")
		counts, err := readTcpConnections(dir)
		assert.Error(t, err)
		assert.Zero(t, counts)
	})
}

func TestProcKeyValue(t *testing.T) {
	data := []byte("sockets: used 1146\nTCP: inuse 19 orphan 0 tw 4 alloc 49 mem 1586\nTCP6: inuse 20\n")
	tests := []struct {
		prefix, key string
		want        uint32
		ok          bool
	}{
		{"TCP:", "inuse", 19, true},
		{"TCP:", "tw", 4, true},
		{"TCP:", "mem", 1586, true},
		{"TCP6:", "inuse", 20, true}, // "TCP:" must not match the TCP6 line
		{"TCP:", "missing", 0, false},
		{"UDP:", "inuse", 0, false},
	}
	for _, tt := range tests {
		got, ok := procKeyValue(data, tt.prefix, tt.key)
		assert.Equal(t, tt.ok, ok, "%s %s", tt.prefix, tt.key)
		assert.Equal(t, tt.want, got, "%s %s", tt.prefix, tt.key)
	}
	// a key without a value or with a non-numeric one fails
	_, ok := procKeyValue([]byte("TCP: inuse"), "TCP:", "inuse")
	assert.False(t, ok)
	_, ok = procKeyValue([]byte("TCP: inuse x"), "TCP:", "inuse")
	assert.False(t, ok)
}

func TestSnmpValue(t *testing.T) {
	data := []byte("Ip: Forwarding DefaultTTL\nIp: 1 64\n" +
		"Tcp: RtoAlgorithm MaxConn CurrEstab InSegs\nTcp: 1 -1 22 38517077\n" +
		"Udp: InDatagrams\nUdp: 5\n")
	got, ok := snmpValue(data, "Tcp:", "CurrEstab")
	assert.True(t, ok)
	assert.Equal(t, uint32(22), got)
	// negative values don't parse
	_, ok = snmpValue(data, "Tcp:", "MaxConn")
	assert.False(t, ok)
	_, ok = snmpValue(data, "Tcp:", "Missing")
	assert.False(t, ok)
	// header without a value line
	_, ok = snmpValue([]byte("Tcp: CurrEstab\n"), "Tcp:", "CurrEstab")
	assert.False(t, ok)
	// value line shorter than the header
	_, ok = snmpValue([]byte("Tcp: A CurrEstab\nTcp: 1\n"), "Tcp:", "CurrEstab")
	assert.False(t, ok)
}

func TestParseUint32(t *testing.T) {
	for in, want := range map[string]uint32{"0": 0, "22": 22, "4294967295": 1<<32 - 1} {
		got, ok := parseUint32([]byte(in))
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "-1", "1.5", "4294967296", "99999999999999999999999"} {
		_, ok := parseUint32([]byte(in))
		assert.False(t, ok, in)
	}
}

// TestGetTcpConnectionsLive reads the real counters and checks that an open
// listener and connection are counted.
func TestGetTcpConnectionsLive(t *testing.T) {
	if _, err := os.Stat("/proc/net/sockstat"); err != nil {
		t.Skip("no /proc/net/sockstat")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	c, err := net.Dial("tcp4", l.Addr().String())
	require.NoError(t, err)
	defer c.Close()
	s, err := l.Accept()
	require.NoError(t, err)
	defer s.Close()

	t.Setenv("HOST_PROC", "/proc")
	counts := getTcpConnections()
	assert.GreaterOrEqual(t, counts[0], uint32(2), "established")
	assert.GreaterOrEqual(t, counts[2], counts[0]+counts[1]+1, "total includes established, time_wait and the listener")
}

func BenchmarkGetTcpConnections(b *testing.B) {
	for b.Loop() {
		getTcpConnections()
	}
}

func copyFixture(t *testing.T, dir, name string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(tcpFixtureDir, name))
	require.NoError(t, err)
	writeFile(t, filepath.Join(dir, name), string(data))
}
