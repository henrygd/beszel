//go:build testing

package agent

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAgentCancellationReleasesListener(t *testing.T) {
	t.Setenv("BESZEL_AGENT_HUB_URL", "")
	opts := createTestServerOptions(t)
	for range 2 {
		a := createTestAgent(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- a.Start(ctx, opts) }()
		require.Eventually(t, func() bool {
			conn, err := net.DialTimeout("tcp", opts.Addr, 20*time.Millisecond)
			if err != nil {
				return false
			}
			conn.Close()
			return true
		}, 2*time.Second, 10*time.Millisecond)
		cancel()
		requireAgentStopped(t, done, "agent did not stop after cancellation")
		requirePortReleased(t, opts.Addr)
	}
}

// requireAgentStopped waits for Start to return after the context is cancelled.
// The window is a liveness bound, not a performance assertion: `go test ./...`
// runs packages in parallel, and on a loaded machine shutdown can take several
// seconds, which made a 2s wait flake.
func requireAgentStopped(t *testing.T, done <-chan error, msg string) {
	t.Helper()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal(msg)
	}
}

// requirePortReleased fails unless addr becomes bindable again. The kernel can
// hold the port for a moment after the agent closes its listener, so a single
// immediate bind flakes with "address already in use".
func requirePortReleased(t *testing.T, addr string) {
	t.Helper()
	require.Eventually(t, func() bool {
		listener, err := net.Listen("tcp", addr)
		if err != nil {
			return false
		}
		_ = listener.Close()
		return true
	}, 2*time.Second, 10*time.Millisecond, "stopped agent must release its listening port %s", addr)
}
