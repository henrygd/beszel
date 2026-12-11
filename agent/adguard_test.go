package agent

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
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

	cursor := m.state.Cursor
	status.Store(http.StatusUnauthorized)
	m.lastPoll = time.Time{}
	m.authLog = false
	assert.Nil(t, m.Poll(context.Background()))
	assert.True(t, m.authLog)
	assert.Equal(t, uint64(1), m.state.Baseline.Queries)
	assert.Equal(t, cursor, m.state.Cursor, "401 must not move the query log cursor")
	m.lastPoll = time.Time{}
	assert.Nil(t, m.Poll(context.Background()))
	assert.True(t, m.authLog)

	status.Store(http.StatusForbidden)
	m.lastPoll = time.Time{}
	assert.Nil(t, m.Poll(context.Background()))
	assert.Equal(t, cursor, m.state.Cursor)
	assert.Equal(t, uint64(1), m.state.Baseline.Queries)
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

func TestAdguardRestartRestoresBaselineAndOutageKeepsTheDelta(t *testing.T) {
	var queries atomic.Int64
	var status atomic.Int64
	var logBody atomic.Value
	queries.Store(20)
	status.Store(http.StatusOK)
	logBody.Store(`{"data":[],"oldest":""}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status.Load() != http.StatusOK {
			http.Error(w, "down", int(status.Load()))
			return
		}
		switch r.URL.Path {
		case "/control/stats":
			_, _ = w.Write([]byte(`{"num_dns_queries":` + strconv.FormatInt(queries.Load(), 10) + `,"num_blocked_filtering":0,"num_replaced_safebrowsing":0,"num_replaced_parental":0}`))
		case "/control/status":
			_, _ = w.Write([]byte(`{"protection_enabled":false,"running":true}`))
		case "/control/querylog":
			if r.URL.Query().Get("older_than") != "" {
				_, _ = w.Write([]byte(`{"data":[],"oldest":""}`))
				return
			}
			_, _ = w.Write([]byte(logBody.Load().(string)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("ADGUARD_URL", server.URL)
	t.Setenv("ADGUARD_USERNAME", "beszel")
	t.Setenv("ADGUARD_PASSWORD", "secret")

	dir := t.TempDir()
	m := newAdguardManager(dir)
	require.NotNil(t, m)
	m.now = func() time.Time { return time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC) }
	require.Nil(t, m.Poll(context.Background()))

	queries.Store(25)
	m.lastPoll = time.Time{}
	first := m.Poll(context.Background())
	require.NotNil(t, first)
	assert.Equal(t, uint64(5), first.Queries)
	assert.Equal(t, uint16(1), first.OffMinutes)
	assert.False(t, first.ProtectionEnabled)
	m.lastPoll = time.Time{}
	require.Equal(t, first.ID, m.Poll(context.Background()).ID)

	restarted := newAdguardManager(dir)
	require.NotNil(t, restarted)
	restarted.now = m.now
	assert.Equal(t, uint64(25), restarted.state.Baseline.Queries)
	assert.True(t, restarted.state.HasCursor)

	cursor := restarted.state.Cursor
	status.Store(http.StatusServiceUnavailable)
	for range 3 {
		restarted.lastPoll = time.Time{}
		assert.Nil(t, restarted.Poll(context.Background()))
	}
	assert.Equal(t, uint64(25), restarted.state.Baseline.Queries)
	assert.Equal(t, cursor, restarted.state.Cursor)

	queries.Store(33)
	logBody.Store(`{"data":[{"client":"10.0.0.8","client_info":{"name":"one"},"elapsedMs":"10","reason":"NotFilteredNotFound","upstream":"1.1.1.1","time":"2026-12-10T21:05:00.1Z","question":{"name":"example.org"}},{"client":"10.0.0.8","client_info":{"name":"two"},"elapsedMs":"30","reason":"FilteredBlackList","upstream":"","time":"2026-12-10T21:05:01.1Z","question":{"name":"ads.example"}}],"oldest":"2026-12-10T21:05:00.1Z"}`)
	status.Store(http.StatusOK)
	restarted.lastPoll = time.Time{}
	caughtUp := restarted.Poll(context.Background())
	require.NotNil(t, caughtUp)
	assert.Equal(t, uint64(8), caughtUp.Queries)
	require.Len(t, caughtUp.Clients, 1)
	assert.Equal(t, "10.0.0.8", caughtUp.Clients[0].IP)
	assert.Equal(t, uint64(2), caughtUp.Clients[0].Queries)
	assert.Equal(t, "two", caughtUp.Clients[0].Hostname)
	assert.Equal(t, uint64(1), caughtUp.UpstreamCount)
	assert.InDelta(t, 10, caughtUp.UpstreamMs, 0.001)
	assert.Equal(t, "ads.example", caughtUp.BlockedDomains[0].Name)
}

func TestAdguardLivePhase(t *testing.T) {
	phase := os.Getenv("ADGUARD_PHASE")
	if phase == "" || os.Getenv("ADGUARD_URL") == "" {
		t.Skip("set ADGUARD_PHASE and ADGUARD_URL")
	}
	dir := os.Getenv("ADGUARD_STATE_DIR")
	require.NotEmpty(t, dir)
	m := newAdguardManager(dir)
	require.NotNil(t, m)
	ctx := context.Background()
	switch phase {
	case "baseline":
		require.Nil(t, m.Poll(ctx))
		t.Logf("baseline queries=%d", m.state.Baseline.Queries)
	case "delta":
		lookupAdguard(t, "phase.example.org")
		m.lastPoll = time.Time{}
		sample := m.Poll(ctx)
		require.NotNil(t, sample)
		require.Greater(t, sample.Queries, uint64(0))
		m.lastPoll = time.Time{}
		again := m.Poll(ctx)
		require.NotNil(t, again)
		require.Equal(t, sample.ID, again.ID)
		t.Logf("delta queries=%d baseline=%d", sample.Queries, m.state.Baseline.Queries)
	case "after-restart":
		before := m.state.Baseline.Queries
		m.lastPoll = time.Time{}
		sample := m.Poll(ctx)
		if sample == nil {
			t.Logf("no delta after restart; baseline %d -> %d", before, m.state.Baseline.Queries)
			return
		}
		require.Less(t, sample.Queries, before+1000, "a reset window must not wrap into a huge delta")
		t.Logf("delta after restart queries=%d baseline=%d", sample.Queries, m.state.Baseline.Queries)
	default:
		t.Fatalf("unknown phase %s", phase)
	}
}

func TestAdguardLiveOutage(t *testing.T) {
	if os.Getenv("ADGUARD_LIVE") != "outage" {
		t.Skip("set ADGUARD_LIVE=outage")
	}
	upstream := os.Getenv("ADGUARD_URL")
	var blocked atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blocked.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		req, err := http.NewRequest(r.Method, upstream+r.URL.RequestURI(), r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req.Header = r.Header.Clone()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for key, values := range resp.Header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer proxy.Close()
	t.Setenv("ADGUARD_URL", proxy.URL)

	m := newAdguardManager(t.TempDir())
	require.NotNil(t, m)
	require.Nil(t, m.Poll(context.Background()))
	baseline := m.state.Baseline.Queries
	cursor := m.state.Cursor

	// lookupAdguard uses LookupHost, which sends both A and AAAA. The counter
	// therefore moves by about two per call, while the domain top stays at one name.
	blocked.Store(true)
	deadline := time.Now().Add(5 * time.Minute)
	sent := 0
	for time.Now().Before(deadline) {
		m.lastPoll = time.Time{}
		assert.Nil(t, m.Poll(context.Background()))
		lookupAdguard(t, fmt.Sprintf("outage-%d.example.org", sent))
		sent++
		time.Sleep(20 * time.Second)
	}
	assert.Equal(t, baseline, m.state.Baseline.Queries)
	assert.Equal(t, cursor, m.state.Cursor)
	assert.GreaterOrEqual(t, sent, 10)

	blocked.Store(false)
	m.lastPoll = time.Time{}
	sample := m.Poll(context.Background())
	require.NotNil(t, sample)
	assert.Greater(t, sample.Queries, uint64(0))
	found := false
	for _, domain := range sample.Domains {
		if len(domain.Name) >= 7 && domain.Name[:7] == "outage-" {
			found = true
		}
	}
	assert.True(t, found, "query log catch-up should include a name from the outage")
	t.Logf("outage sent=%d delta queries=%d domains=%d", sent, sample.Queries, len(sample.Domains))
}

func TestAdguardLiveProtection(t *testing.T) {
	if os.Getenv("ADGUARD_LIVE") != "protection" {
		t.Skip("set ADGUARD_LIVE=protection")
	}
	base := os.Getenv("ADGUARD_URL")
	user := os.Getenv("ADGUARD_USERNAME")
	pass := os.Getenv("ADGUARD_PASSWORD")
	setProtection := func(enabled bool) {
		t.Helper()
		body := []byte(`{"enabled":false}`)
		if enabled {
			body = []byte(`{"enabled":true}`)
		}
		req, err := http.NewRequest(http.MethodPost, base+"/control/protection", bytes.NewReader(body))
		require.NoError(t, err)
		req.SetBasicAuth(user, pass)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(raw))
	}
	t.Cleanup(func() { setProtection(true) })

	m := newAdguardManager(t.TempDir())
	require.NotNil(t, m)
	require.Nil(t, m.Poll(context.Background()))
	setProtection(false)
	for i := range 2 {
		lookupAdguard(t, fmt.Sprintf("off-%d.example.org", i))
		time.Sleep(time.Second)
		m.lastPoll = time.Time{}
		sample := m.Poll(context.Background())
		require.NotNil(t, sample)
		assert.False(t, sample.ProtectionEnabled)
		assert.Equal(t, uint16(1), sample.OffMinutes)
		m.lastPoll = time.Time{}
		again := m.Poll(context.Background())
		require.NotNil(t, again)
		require.Equal(t, sample.ID, again.ID)
	}
}

func TestAdguardLiveQueryAccounting(t *testing.T) {
	if os.Getenv("ADGUARD_LIVE") != "account" {
		t.Skip("set ADGUARD_LIVE=account")
	}
	base := os.Getenv("ADGUARD_URL")
	user := os.Getenv("ADGUARD_USERNAME")
	pass := os.Getenv("ADGUARD_PASSWORD")
	readStats := func() uint64 {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+"/control/stats", nil)
		require.NoError(t, err)
		req.SetBasicAuth(user, pass)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		var stats struct {
			Queries uint64 `json:"num_dns_queries"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&stats))
		return stats.Queries
	}
	type row struct {
		Question struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"question"`
	}
	readLog := func() []row {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+"/control/querylog?limit=200", nil)
		require.NoError(t, err)
		req.SetBasicAuth(user, pass)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		var page struct {
			Data []row `json:"data"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&page))
		return page.Data
	}
	count := func(rows []row, suffix string) (rowsN, domains int, types map[string]int) {
		types = map[string]int{}
		seen := map[string]bool{}
		for _, item := range rows {
			name := strings.TrimSuffix(item.Question.Name, ".")
			if !strings.HasSuffix(name, suffix) {
				continue
			}
			rowsN++
			types[item.Question.Type]++
			if !seen[name] {
				seen[name] = true
				domains++
			}
		}
		return rowsN, domains, types
	}

	before := readStats()
	for i := range 8 {
		require.NoError(t, dnsQuestion(fmt.Sprintf("a-%d.account.test", i), 1))
	}
	for i := range 4 {
		require.NoError(t, dnsQuestion(fmt.Sprintf("aaaa-%d.account.test", i), 28))
	}
	time.Sleep(time.Second)
	delta := readStats() - before
	rowsN, domains, types := count(readLog(), ".account.test")
	t.Logf("controlled A=8 AAAA=4 statsDelta=%d logRows=%d uniqueDomains=%d types=%v", delta, rowsN, domains, types)
	require.Equal(t, uint64(12), delta)
	require.Equal(t, 12, rowsN)
	require.Equal(t, 12, domains)
	require.Equal(t, 8, types["A"])
	require.Equal(t, 4, types["AAAA"])

	hostBefore := readStats()
	lookupAdguard(t, "host-0.lookup.test")
	lookupAdguard(t, "host-1.lookup.test")
	time.Sleep(time.Second)
	hostDelta := readStats() - hostBefore
	hostRows, hostDomains, hostTypes := count(readLog(), ".lookup.test")
	t.Logf("LookupHost calls=2 statsDelta=%d logRows=%d uniqueDomains=%d types=%v", hostDelta, hostRows, hostDomains, hostTypes)
	require.Equal(t, hostDelta, uint64(hostRows))
	require.Equal(t, 2, hostDomains)
}

func dnsQuestion(name string, qtype uint16) error {
	host := os.Getenv("ADGUARD_DNS_HOST")
	if host == "" {
		host = "127.0.0.1:53"
	}
	conn, err := net.Dial("udp", host)
	if err != nil {
		return err
	}
	defer conn.Close()
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, uint16(0x1234))
	_ = binary.Write(&buf, binary.BigEndian, uint16(0x0100))
	_ = binary.Write(&buf, binary.BigEndian, uint16(1))
	for range 3 {
		_ = binary.Write(&buf, binary.BigEndian, uint16(0))
	}
	for _, label := range strings.Split(name, ".") {
		buf.WriteByte(byte(len(label)))
		buf.WriteString(label)
	}
	buf.WriteByte(0)
	_ = binary.Write(&buf, binary.BigEndian, qtype)
	_ = binary.Write(&buf, binary.BigEndian, uint16(1))
	if _, err = conn.Write(buf.Bytes()); err != nil {
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	reply := make([]byte, 512)
	_, err = conn.Read(reply)
	return err
}

func lookupAdguard(t *testing.T, name string) {
	t.Helper()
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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = resolver.LookupHost(ctx, name)
}
