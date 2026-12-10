package adguard

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewClientRequiresBasicAuth(t *testing.T) {
	_, err := NewClient(Config{URL: "http://127.0.0.1"})
	assert.Error(t, err)
	_, err = NewClient(Config{URL: "not a url", Username: "a", Password: "b"})
	assert.Error(t, err)
}

func TestClientReadsV107StatusStatsAndQueryLog(t *testing.T) {
	var gotAuth string
	var gotOlder string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/control/status":
			_, _ = io.WriteString(w, `{"protection_enabled":true,"running":true,"version":"v0.107.61"}`)
		case "/control/stats":
			_, _ = io.WriteString(w, `{"num_dns_queries":5,"num_blocked_filtering":1,"num_replaced_safebrowsing":0,"num_replaced_parental":0,"avg_processing_time":0.12}`)
		case "/control/querylog":
			gotOlder = r.URL.Query().Get("older_than")
			_, _ = io.WriteString(w, `{"data":[{"client":"172.23.0.1","client_info":{"name":"dns"},"elapsedMs":"116.5","reason":"FilteredBlackList","upstream":"","time":"2026-12-10T20:24:26.863433374Z","question":{"name":"adult.example"}}],"oldest":"2026-12-10T20:24:26.480560987Z"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewClient(Config{URL: server.URL + "/", Username: "beszel", Password: "secret"})
	require.NoError(t, err)
	status, err := client.Status(context.Background())
	require.NoError(t, err)
	assert.True(t, status.ProtectionEnabled)
	assert.Equal(t, "v0.107.61", status.Version)
	assert.True(t, len(gotAuth) > 6)

	stats, err := client.Stats(context.Background())
	require.NoError(t, err)
	assert.Equal(t, uint64(5), stats.NumDNSQueries)
	assert.Equal(t, uint64(1), stats.NumBlockedFiltering)

	page, err := client.QueryLog(context.Background(), "2026-12-10T20:24:26.480560987Z")
	require.NoError(t, err)
	assert.Equal(t, "2026-12-10T20:24:26.480560987Z", gotOlder)
	require.Len(t, page.Data, 1)
	assert.Equal(t, "FilteredBlackList", page.Data[0].Reason)
	assert.Equal(t, "116.5", page.Data[0].ElapsedMs)
	assert.Empty(t, page.Data[0].Upstream)
	assert.Equal(t, "dns", page.Data[0].ClientInfo.Name)
	assert.Equal(t, "2026-12-10T20:24:26.480560987Z", page.Oldest)
}

func TestClientUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	defer server.Close()
	client, err := NewClient(Config{URL: server.URL, Username: "beszel", Password: "bad"})
	require.NoError(t, err)
	_, err = client.Status(context.Background())
	assert.ErrorIs(t, err, ErrUnauthorized)
}
