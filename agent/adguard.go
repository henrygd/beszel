package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/henrygd/beszel/agent/adguard"
	"github.com/henrygd/beszel/agent/utils"
	ent "github.com/henrygd/beszel/internal/entities/adguard"
)

const (
	adguardPollInterval = time.Minute
	adguardMaxPages     = 5
)

// adguardManager polls AdGuard Home when ADGUARD_URL is set.
type adguardManager struct {
	client   *adguard.Client
	path     string
	state    adguardState
	lastPoll time.Time
	authLog  bool
	now      func() time.Time
}

type adguardCounters struct {
	Queries      uint64 `json:"queries"`
	Filtering    uint64 `json:"filtering"`
	SafeBrowsing uint64 `json:"safebrowsing"`
	Parental     uint64 `json:"parental"`
}

type adguardState struct {
	Baseline    adguardCounters `json:"baseline"`
	HasBaseline bool            `json:"hasBaseline"`
	Cursor      time.Time       `json:"cursor"`
	HasCursor   bool            `json:"hasCursor"`
	Pending     *ent.Sample     `json:"pending,omitempty"`
}

// newAdguardManager returns nil unless ADGUARD_URL, username and password are set.
func newAdguardManager(dataDir string) *adguardManager {
	rawURL, ok := utils.GetEnv("ADGUARD_URL")
	if !ok || strings.TrimSpace(rawURL) == "" {
		return nil
	}
	user, _ := utils.GetEnv("ADGUARD_USERNAME")
	pass, _ := utils.GetEnv("ADGUARD_PASSWORD")
	client, err := adguard.NewClient(adguard.Config{URL: rawURL, Username: user, Password: pass})
	if err != nil {
		slog.Warn("AdGuard disabled", "err", err)
		return nil
	}
	m := &adguardManager{
		client: client,
		path:   filepath.Join(dataDir, "adguard-state.json"),
		now:    time.Now,
	}
	if err := m.load(); err != nil {
		slog.Warn("AdGuard state reset", "err", err)
	}
	slog.Info("AdGuard Home enabled")
	return m
}

// Poll returns a sample at most once a minute. A sample saved but not yet
// returned is sent again before a new delta is computed.
func (m *adguardManager) Poll(ctx context.Context) *ent.Sample {
	if m.state.Pending != nil {
		sample := m.state.Pending
		m.state.Pending = nil
		if err := m.save(); err != nil {
			m.state.Pending = sample
			slog.Warn("AdGuard state save failed", "err", err)
		}
		return sample
	}
	if !m.lastPoll.IsZero() && m.now().Sub(m.lastPoll) < adguardPollInterval {
		return nil
	}
	m.lastPoll = m.now()

	stats, status, err := m.readStats(ctx)
	if err != nil {
		m.noteErr(err)
		return nil
	}
	if m.authLog {
		m.authLog = false
	}
	if !m.state.HasBaseline {
		m.state.Baseline = countersFrom(stats)
		m.state.HasBaseline = true
		m.state.Cursor = m.now().UTC()
		m.state.HasCursor = true
		_ = m.save()
		return nil
	}
	current := countersFrom(stats)
	if decreased(m.state.Baseline, current) {
		m.state.Baseline = current
		m.state.Cursor = m.now().UTC()
		_ = m.save()
		return nil
	}
	delta := subtract(current, m.state.Baseline)

	var tops adguardTops
	cursor := m.state.Cursor
	if m.state.HasCursor {
		var logErr error
		tops, cursor, logErr = m.readLog(ctx, m.state.Cursor)
		if logErr != nil {
			slog.Debug("AdGuard query log", "err", logErr)
			cursor = m.state.Cursor
			tops = adguardTops{}
		}
	}

	sample := ent.Sample{
		Queries:             delta.Queries,
		BlockedFiltering:    delta.Filtering,
		BlockedSafeBrowsing: delta.SafeBrowsing,
		BlockedParental:     delta.Parental,
		UpstreamMs:          tops.upstreamMs,
		UpstreamCount:       tops.upstreamCount,
		ProtectionEnabled:   status.ProtectionEnabled,
		Clients:             tops.clients,
		Domains:             tops.domains,
		BlockedDomains:      tops.blocked,
	}
	if !sample.ProtectionEnabled {
		sample.OffMinutes = 1
	}
	sample.ID = sampleID(sample, cursor)

	m.state.Baseline = current
	m.state.Cursor = cursor
	m.state.HasCursor = true
	m.state.Pending = &sample
	if err := m.save(); err != nil {
		m.state.Pending = nil
		m.state.Baseline = subtract(current, delta)
		slog.Warn("AdGuard state save failed", "err", err)
		return nil
	}
	return &sample
}

func (m *adguardManager) readStats(ctx context.Context) (adguard.Stats, adguard.Status, error) {
	stats, err := m.client.Stats(ctx)
	if err != nil {
		return adguard.Stats{}, adguard.Status{}, err
	}
	status, err := m.client.Status(ctx)
	if err != nil {
		return adguard.Stats{}, adguard.Status{}, err
	}
	return stats, status, nil
}

func (m *adguardManager) noteErr(err error) {
	if errors.Is(err, adguard.ErrUnauthorized) {
		if !m.authLog {
			slog.Error("AdGuard authorization failed", "err", err)
			m.authLog = true
		}
		return
	}
	slog.Debug("AdGuard unavailable", "err", err)
}

type adguardTops struct {
	clients       []ent.Client
	domains       []ent.NameCount
	blocked       []ent.NameCount
	upstreamMs    float64
	upstreamCount uint64
}

func (m *adguardManager) readLog(ctx context.Context, cursor time.Time) (adguardTops, time.Time, error) {
	clients := map[string]*ent.Client{}
	domains := map[string]uint64{}
	blocked := map[string]uint64{}
	var upstreamMs float64
	var upstreamCount uint64
	newest := cursor
	olderThan := ""
	for page := 0; page < adguardMaxPages; page++ {
		logPage, err := m.client.QueryLog(ctx, olderThan)
		if err != nil {
			return adguardTops{}, cursor, err
		}
		if len(logPage.Data) == 0 {
			break
		}
		stop := false
		for _, row := range logPage.Data {
			when, err := time.Parse(time.RFC3339Nano, row.Time)
			if err != nil {
				continue
			}
			if !when.After(cursor) {
				stop = true
				continue
			}
			if when.After(newest) {
				newest = when
			}
			addQuery(clients, domains, blocked, row)
			if row.Upstream != "" {
				if ms, err := strconv.ParseFloat(row.ElapsedMs, 64); err == nil && ms >= 0 {
					upstreamMs += ms
					upstreamCount++
				}
			}
		}
		if stop || logPage.Oldest == "" || logPage.Oldest == olderThan {
			break
		}
		olderThan = logPage.Oldest
	}
	return adguardTops{
		clients:       mapClients(clients),
		domains:       mapNames(domains),
		blocked:       mapNames(blocked),
		upstreamMs:    upstreamMs,
		upstreamCount: upstreamCount,
	}, newest, nil
}

func addQuery(clients map[string]*ent.Client, domains, blocked map[string]uint64, row adguard.Query) {
	ip := strings.TrimSpace(row.Client)
	if ip != "" {
		got, ok := clients[ip]
		if !ok {
			got = &ent.Client{IP: ip}
			clients[ip] = got
		}
		got.Queries++
		if name := strings.TrimSpace(row.ClientInfo.Name); name != "" && name != ip && !isIP(name) {
			got.Hostname = name
		}
	}
	domain := strings.TrimSuffix(strings.TrimSpace(row.Question.Name), ".")
	if domain != "" {
		domains[domain]++
		if isBlockedReason(row.Reason) {
			blocked[domain]++
		}
	}
}

func isBlockedReason(reason string) bool {
	switch reason {
	case "FilteredBlackList", "FilteredBlockedService", "FilteredSafeSearch", "FilteredInvalid", "FilteredSafeBrowsing", "FilteredParental":
		return true
	default:
		return strings.HasPrefix(reason, "Filtered")
	}
}

func isIP(s string) bool {
	return net.ParseIP(s) != nil
}

func mapClients(in map[string]*ent.Client) []ent.Client {
	out := make([]ent.Client, 0, len(in))
	for _, c := range in {
		out = append(out, *c)
	}
	return ent.SumSamples([]ent.Sample{{Clients: out}}).Clients
}

func mapNames(in map[string]uint64) []ent.NameCount {
	list := make([]ent.NameCount, 0, len(in))
	for name, count := range in {
		list = append(list, ent.NameCount{Name: name, Count: count})
	}
	return ent.SumSamples([]ent.Sample{{Domains: list}}).Domains
}

func countersFrom(s adguard.Stats) adguardCounters {
	return adguardCounters{
		Queries:      s.NumDNSQueries,
		Filtering:    s.NumBlockedFiltering,
		SafeBrowsing: s.NumReplacedSafeBrowsing,
		Parental:     s.NumReplacedParental,
	}
}

func decreased(base, cur adguardCounters) bool {
	return cur.Queries < base.Queries || cur.Filtering < base.Filtering || cur.SafeBrowsing < base.SafeBrowsing || cur.Parental < base.Parental
}

func subtract(cur, base adguardCounters) adguardCounters {
	return adguardCounters{
		Queries:      cur.Queries - base.Queries,
		Filtering:    cur.Filtering - base.Filtering,
		SafeBrowsing: cur.SafeBrowsing - base.SafeBrowsing,
		Parental:     cur.Parental - base.Parental,
	}
}

func sampleID(s ent.Sample, cursor time.Time) string {
	raw := strings.Join([]string{
		strconv.FormatUint(s.Queries, 10),
		strconv.FormatUint(s.BlockedFiltering, 10),
		strconv.FormatUint(s.BlockedSafeBrowsing, 10),
		strconv.FormatUint(s.BlockedParental, 10),
		cursor.UTC().Format(time.RFC3339Nano),
	}, "|")
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:8])
}

func (m *adguardManager) load() error {
	body, err := os.ReadFile(m.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return json.Unmarshal(body, &m.state)
}

func (m *adguardManager) save() error {
	if m.path == "" {
		return nil
	}
	body, err := json.Marshal(m.state)
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.path); err != nil {
		_ = os.Remove(m.path)
		return os.Rename(tmp, m.path)
	}
	return nil
}
