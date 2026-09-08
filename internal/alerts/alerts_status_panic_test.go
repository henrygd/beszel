//go:build testing

package alerts

import (
	"bytes"
	"log"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// lockedBuffer collects log output written from the timer goroutine.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureSlog sends slog output to a buffer for the rest of the test.
// slog.SetDefault also redirects the log package, which restoring the previous
// default does not undo, so that is restored separately.
func captureSlog(t *testing.T) *lockedBuffer {
	t.Helper()
	logs := &lockedBuffer{}
	previous, writer, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	return logs
}

// A pending status alert fires from its own timer goroutine, so a panic while
// processing it must be recovered rather than take the hub down.
func TestPendingStatusAlertSurvivesPanic(t *testing.T) {
	logs := captureSlog(t)

	// Without an alerts cache, processing the pending alert dereferences nil.
	am := &AlertManager{}
	require.True(t, am.schedulePendingStatusAlert("system", CachedAlertData{Id: "alert-1", SystemID: "system-1"}, time.Millisecond))

	require.Eventually(t, func() bool {
		return strings.Contains(logs.String(), `task="status alert"`)
	}, 5*time.Second, 5*time.Millisecond, "the panic in the timer should be recovered and logged")
}
