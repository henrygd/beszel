// Package adguard is a minimal client for the AdGuard Home HTTP API (v0.107.61).
package adguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	requestTimeout   = 8 * time.Second
	maxResponseBytes = 8 << 20
	queryPageLimit   = 100
)

// ErrUnauthorized is returned for HTTP 401 and 403.
var ErrUnauthorized = errors.New("adguard unauthorized")

// Status is GET /control/status on AdGuard Home v0.107.61.
type Status struct {
	ProtectionEnabled bool   `json:"protection_enabled"`
	Running           bool   `json:"running"`
	Version           string `json:"version"`
}

// Stats is the counter subset of GET /control/stats.
type Stats struct {
	NumDNSQueries           uint64  `json:"num_dns_queries"`
	NumBlockedFiltering     uint64  `json:"num_blocked_filtering"`
	NumReplacedSafeBrowsing uint64  `json:"num_replaced_safebrowsing"`
	NumReplacedParental     uint64  `json:"num_replaced_parental"`
	AvgProcessingTime       float64 `json:"avg_processing_time"`
}

// QueryLog is one page of GET /control/querylog.
// Oldest is the time of the oldest row in the page and the cursor for the next page.
type QueryLog struct {
	Data   []Query `json:"data"`
	Oldest string  `json:"oldest"`
}

// Query is one journal row. ElapsedMs is a decimal string of milliseconds for the
// whole lookup. Upstream is empty when the query was answered locally (a block).
type Query struct {
	Client     string     `json:"client"`
	ClientInfo ClientInfo `json:"client_info"`
	ElapsedMs  string     `json:"elapsedMs"`
	Reason     string     `json:"reason"`
	Upstream   string     `json:"upstream"`
	Time       string     `json:"time"`
	Question   Question   `json:"question"`
}

// ClientInfo carries the hostname AdGuard already knows. Name is empty when it has none.
type ClientInfo struct {
	Name string `json:"name"`
}

// Question is the asked name.
type Question struct {
	Name string `json:"name"`
}

// Config is how to reach AdGuard Home.
type Config struct {
	URL      string
	Username string
	Password string
}

// Client calls the control API with HTTP Basic auth.
type Client struct {
	baseURL string
	user    string
	pass    string
	http    *http.Client
}

// NewClient checks cfg and does not contact the API.
func NewClient(cfg Config) (*Client, error) {
	raw := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if raw == "" {
		return nil, errors.New("adguard url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid adguard url %q", cfg.URL)
	}
	if strings.TrimSpace(cfg.Username) == "" || cfg.Password == "" {
		return nil, errors.New("adguard username and password are required")
	}
	return &Client{
		baseURL: raw,
		user:    cfg.Username,
		pass:    cfg.Password,
		http:    &http.Client{Timeout: requestTimeout},
	}, nil
}

// Status fetches /control/status.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var out Status
	err := c.get(ctx, "/control/status", &out)
	return out, err
}

// Stats fetches /control/stats.
func (c *Client) Stats(ctx context.Context) (Stats, error) {
	var out Stats
	err := c.get(ctx, "/control/stats", &out)
	return out, err
}

// QueryLog fetches one page. olderThan is the previous page's Oldest value, or empty for the newest page.
func (c *Client) QueryLog(ctx context.Context, olderThan string) (QueryLog, error) {
	path := fmt.Sprintf("/control/querylog?limit=%d", queryPageLimit)
	if olderThan != "" {
		path += "&older_than=" + url.QueryEscape(olderThan)
	}
	var out QueryLog
	err := c.get(ctx, path, &out)
	return out, err
}

func (c *Client) get(ctx context.Context, path string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.user, c.pass)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w: %s", ErrUnauthorized, resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("adguard %s: %s", path, resp.Status)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("adguard %s: %w", path, err)
	}
	return nil
}
