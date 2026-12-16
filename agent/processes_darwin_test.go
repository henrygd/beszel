//go:build darwin

package agent

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParsePsStates(t *testing.T) {
	out := []byte("Ss  \nR+  \nS   \nI   \nT   \nZ   \nU   \n?   \n\n")
	counts, total := parsePsStates(out)
	require.Equal(t, 8, total)
	require.Equal(t, [6]uint32{1, 3, 0, 1, 1, 1}, counts)

	counts, total = parsePsStates(nil)
	require.Zero(t, total)
	require.Equal(t, [6]uint32{}, counts)
}

func TestGetProcessCountsDarwin(t *testing.T) {
	counts, err := getProcessCounts()
	require.NoError(t, err)
	var sum uint32
	for _, c := range counts {
		sum += c
	}
	// This test process and its parents are always listed.
	require.NotZero(t, sum)
}
