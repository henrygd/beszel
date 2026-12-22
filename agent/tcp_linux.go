//go:build linux

package agent

import (
	"bytes"
	"cmp"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
)

// getTcpConnections returns [established, time_wait, total] TCP socket counts
// of the agent's network namespace, or zeros if the counters can't be read.
func getTcpConnections() [3]uint32 {
	counts, err := readTcpConnections(filepath.Join(cmp.Or(os.Getenv("HOST_PROC"), "/proc"), "net"))
	if err != nil {
		slog.Debug("Error getting tcp connections", "err", err)
	}
	return counts
}

// readTcpConnections reads TCP socket counts from the kernel's summary
// counters in netDir (/proc/net), at a fixed cost however many sockets exist.
// All counts cover IPv4 and IPv6:
//
//   - established: CurrEstab of the Tcp lines in snmp, which counts sockets in
//     ESTABLISHED and CLOSE_WAIT.
//   - time_wait: tw of the TCP line in sockstat. TIME_WAIT sockets, plus
//     orphaned FIN_WAIT2 sockets, which the kernel also keeps as timewait sockets.
//   - total: inuse of sockstat (IPv4) + inuse of sockstat6 (IPv6) + tw. inuse
//     counts hashed sockets in every state but TIME_WAIT (listeners included),
//     so the total matches the number of entries in /proc/net/tcp and tcp6,
//     except for half-open SYN_RECV entries, which aren't full sockets yet and
//     aren't in inuse. Sockets that are only bound aren't counted, nor listed.
//
// sockstat6 is missing when IPv6 is disabled, in which case it counts as zero.
func readTcpConnections(netDir string) ([3]uint32, error) {
	var counts [3]uint32
	sockstat, err := os.ReadFile(filepath.Join(netDir, "sockstat"))
	if err != nil {
		return counts, err
	}
	inuse, ok4 := procKeyValue(sockstat, "TCP:", "inuse")
	tw, okTw := procKeyValue(sockstat, "TCP:", "tw")
	if !ok4 || !okTw {
		return counts, errors.New("no tcp counters in sockstat")
	}
	var inuse6 uint32
	if sockstat6, err := os.ReadFile(filepath.Join(netDir, "sockstat6")); err == nil {
		inuse6, _ = procKeyValue(sockstat6, "TCP6:", "inuse")
	}
	snmp, err := os.ReadFile(filepath.Join(netDir, "snmp"))
	if err != nil {
		return counts, err
	}
	established, ok := snmpValue(snmp, "Tcp:", "CurrEstab")
	if !ok {
		return counts, errors.New("no CurrEstab in snmp")
	}
	counts[0] = established
	counts[1] = tw
	counts[2] = inuse + inuse6 + tw
	return counts, nil
}

// procKeyValue returns the value following key on the line starting with
// prefix, for lines like "TCP: inuse 19 orphan 0 tw 2 alloc 49 mem 1330".
func procKeyValue(data []byte, prefix, key string) (uint32, bool) {
	line, _, ok := procLine(data, prefix)
	if !ok {
		return 0, false
	}
	for {
		var name, value []byte
		name, line = nextField(line)
		value, line = nextField(line)
		if len(name) == 0 {
			return 0, false
		}
		if string(name) == key {
			return parseUint32(value)
		}
	}
}

// snmpValue returns the value of a named column from the header and value
// line pair starting with prefix, for /proc/net/snmp lines like
// "Tcp: RtoAlgorithm ... CurrEstab ..." followed by "Tcp: 1 ... 22 ...".
func snmpValue(data []byte, prefix, key string) (uint32, bool) {
	header, data, ok := procLine(data, prefix)
	if !ok {
		return 0, false
	}
	values, _, ok := procLine(data, prefix)
	if !ok {
		return 0, false
	}
	for {
		var name, value []byte
		name, header = nextField(header)
		value, values = nextField(values)
		if len(name) == 0 {
			return 0, false
		}
		if string(name) == key {
			return parseUint32(value)
		}
	}
}

// procLine returns the rest of the first line of data that starts with prefix,
// and the data after that line.
func procLine(data []byte, prefix string) (line, after []byte, ok bool) {
	for len(data) > 0 {
		line, data, _ = bytes.Cut(data, []byte{'\n'})
		if rest, ok := bytes.CutPrefix(line, []byte(prefix)); ok {
			return rest, data, true
		}
	}
	return nil, nil, false
}

// nextField returns the first space-separated field of s and the remainder.
func nextField(s []byte) (field, rest []byte) {
	s = bytes.TrimLeft(s, " ")
	if i := bytes.IndexByte(s, ' '); i >= 0 {
		return s[:i], s[i:]
	}
	return s, nil
}

// parseUint32 parses a decimal number, failing on anything else or overflow.
func parseUint32(b []byte) (uint32, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
		if n > 1<<32-1 {
			return 0, false
		}
	}
	return uint32(n), true
}
