package agent

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdguardPollBaselineResetEmptyLogAndAuth(t *testing.T) {
	var queries atomic.Int64
	var filtering atomic.Int64
	var status atomic.Int64
	queries.Store(10)
	filtering.Store(2)
	status.Store(http.StatusOK)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status.Load() != http.StatusOK {
			http.Error(w, "no", int(status.Load()))
			return
		}
		switch r.URL.Path {
		case "/control/stats":
			_, _ = w.Write([]byte(`{"num_dns_queries":` + strconv.FormatInt(queries.Load(), 10) + `,"num_blocked_filtering":` + strconv.FormatInt(filtering.Load(), 10) + `,"num_replaced_safebrowsing":0,"num_replaced_parental":0}`))
		case "/control/status":
			_, _ = w.Write([]byte(`{"protection_enabled":true,"running":true,"version":"v0.107.61"}`))
		case "/control/querylog":
			_, _ = w.Write([]byte(`{"data":[],"oldest":""}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("ADGUARD_URL", server.URL)
	t.Setenv("ADGUARD_USERNAME", "beszel")
	t.Setenv("ADGUARD_PASSWORD", "secret")

	m := newAdguardManager(t.TempDir())
	require.NotNil(t, m)
	m.now = func() time.Time { return time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC) }

	assert.Nil(t, m.Poll(context.Background()), "first poll only stores the baseline")

	queries.Store(14)
	filtering.Store(3)
	m.lastPoll = time.Time{}
	sample := m.Poll(context.Background())
	require.NotNil(t, sample)
	assert.Equal(t, uint64(4), sample.Queries)
	assert.Equal(t, uint64(1), sample.BlockedFiltering)
	assert.Empty(t, sample.Domains)
	assert.NotEmpty(t, sample.ID)

	// The next poll resends the unconfirmed sample and does not take a new delta.
	m.lastPoll = time.Time{}
	again := m.Poll(context.Background())
	require.NotNil(t, again)
	assert.Equal(t, sample.ID, again.ID)

	// One counter falling resets the whole window and writes no delta.
	m.lastPoll = time.Time{}
	queries.Store(1)
	filtering.Store(9)
	assert.Nil(t, m.Poll(context.Background()))
	assert.Equal(t, uint64(1), m.state.Baseline.Queries)
	assert.Equal(t, uint64(9), m.state.Baseline.Filtering)

	status.Store(http.StatusUnauthorized)
	m.lastPoll = time.Time{}
	m.authLog = false
	assert.Nil(t, m.Poll(context.Background()))
	assert.True(t, m.authLog)
	assert.Equal(t, uint64(1), m.state.Baseline.Queries)
	m.lastPoll = time.Time{}
	assert.Nil(t, m.Poll(context.Background()))
	assert.True(t, m.authLog)
}

func TestAdguardLiveDelta(t *testing.T) {
	if os.Getenv("ADGUARD_URL") == "" {
		t.Skip("set ADGUARD_URL to poll a real AdGuard Home")
	}
	m := newAdguardManager(t.TempDir())
	require.NotNil(t, m)
	require.Nil(t, m.Poll(context.Background()))

	host := os.Getenv("ADGUARD_DNS_HOST")
	if host == "" {
		host = "127.0.0.1:53"
	}
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "udp", host)
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = resolver.LookupHost(ctx, "example.org")

	m.lastPoll = time.Time{}
	sample := m.Poll(context.Background())
	require.NotNil(t, sample)
	assert.Greater(t, sample.Queries, uint64(0))
	m.lastPoll = time.Time{}
	again := m.Poll(context.Background())
	require.NotNil(t, again)
	assert.Equal(t, sample.ID, again.ID)
}
