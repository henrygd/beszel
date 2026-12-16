// Package pve is a minimal read-only client for the Proxmox VE HTTP API.
package pve

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultURL is the API address of a Proxmox VE node reached from the node itself.
	DefaultURL = "https://localhost:8006"
	// requestTimeout bounds each API request. Proxmox delays 401 responses by
	// about three seconds, so this needs headroom above that.
	requestTimeout = 5 * time.Second
	// maxResponseBytes caps how much of a response body is read.
	maxResponseBytes = 32 << 20
	apiPath          = "/api2/json"
)

// ErrNoLocalNode is returned by LocalNode when /cluster/status has no local node entry.
var ErrNoLocalNode = errors.New("proxmox api /cluster/status: no local node")

// tokenPattern matches an API token in the form USER@REALM!TOKENID=SECRET.
var tokenPattern = regexp.MustCompile(`^[^\s@!=]+@[^\s@!=]+![A-Za-z][A-Za-z0-9._-]*=\S+$`)

// Config holds the settings needed to reach the API.
type Config struct {
	URL         string // base URL, with or without the /api2/json suffix
	Token       string // USER@REALM!TOKENID=SECRET
	InsecureTLS bool   // skip TLS certificate verification
}

// Client queries the Proxmox VE API with an API token.
type Client struct {
	baseURL    string
	authHeader string
	http       *http.Client
}

// NewClient validates cfg and returns a client. It does not contact the API.
func NewClient(cfg Config) (*Client, error) {
	token, err := normalizeToken(cfg.Token)
	if err != nil {
		return nil, err
	}
	baseURL, err := NormalizeURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: cfg.InsecureTLS}
	return &Client{
		baseURL:    baseURL,
		authHeader: "PVEAPIToken=" + token,
		http:       &http.Client{Timeout: requestTimeout, Transport: transport},
	}, nil
}

// normalizeToken trims the token and strips a pasted "PVEAPIToken=" prefix.
func normalizeToken(token string) (string, error) {
	token = strings.TrimSpace(token)
	token = strings.TrimPrefix(token, "PVEAPIToken=")
	if !tokenPattern.MatchString(token) {
		return "", errors.New("invalid Proxmox API token: expected USER@REALM!TOKENID=SECRET")
	}
	return token, nil
}

// NormalizeURL returns the API base URL (ending in /api2/json) for raw. An empty
// value uses DefaultURL and a missing scheme defaults to https.
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = DefaultURL
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid Proxmox URL: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", fmt.Errorf("invalid Proxmox URL scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("invalid Proxmox URL: missing host")
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), apiPath) + apiPath
	u.RawQuery, u.Fragment, u.RawPath = "", "", ""
	return u.String(), nil
}

// APIError is a non-success response from the API.
type APIError struct {
	Path       string
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	var hint string
	switch e.StatusCode {
	case http.StatusUnauthorized:
		hint = " (check PROXMOX_TOKEN)"
	case http.StatusForbidden:
		// PVEAuditor only grants audit privileges, such as VM.Audit, so it
		// doesn't help if another privilege is missing.
		if strings.Contains(e.Message, ".Audit") {
			hint = " (the token needs the PVEAuditor role on /)"
		}
	}
	return fmt.Sprintf("proxmox api %s: %d %s%s", e.Path, e.StatusCode, e.Message, hint)
}

// IsStatus reports whether err is an APIError with the given status code.
func IsStatus(err error, code int) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == code
}

// get requests path and decodes the response's "data" field into out.
func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", c.authHeader)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, maxResponseBytes)

	if resp.StatusCode != http.StatusOK {
		return &APIError{Path: path, StatusCode: resp.StatusCode, Message: errorMessage(resp, body)}
	}

	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(body).Decode(&envelope); err != nil {
		return fmt.Errorf("proxmox api %s: decode response: %w", path, err)
	}
	if raw, ok := out.(*json.RawMessage); ok {
		*raw = envelope.Data
		return nil
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("proxmox api %s: decode data: %w", path, err)
	}
	return nil
}

// errorMessage extracts a human readable reason from an error response. Proxmox
// puts the reason in the status line and, in newer versions, a "message" field.
func errorMessage(resp *http.Response, body io.Reader) string {
	var payload struct {
		Message string `json:"message"`
	}
	if b, err := io.ReadAll(io.LimitReader(body, 4096)); err == nil && json.Unmarshal(b, &payload) == nil {
		if msg := strings.TrimSpace(payload.Message); msg != "" {
			return msg
		}
	}
	if _, reason, ok := strings.Cut(resp.Status, " "); ok && reason != "" {
		return reason
	}
	return http.StatusText(resp.StatusCode)
}

// Resources returns all cluster resources visible to the token: guests, nodes,
// storage, and so on. Entries the token lacks permission for are omitted.
func (c *Client) Resources(ctx context.Context) ([]Resource, error) {
	var resources []Resource
	err := c.get(ctx, "/cluster/resources", &resources)
	return resources, err
}

// LocalNode returns the name of the node serving the API, from /cluster/status.
// This requires Sys.Audit on /.
func (c *Client) LocalNode(ctx context.Context) (string, error) {
	var entries []clusterStatusEntry
	if err := c.get(ctx, "/cluster/status", &entries); err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.Type == "node" && e.Local == 1 && e.Name != "" {
			return e.Name, nil
		}
	}
	return "", ErrNoLocalNode
}

// GuestStatus returns the live status of a guest.
func (c *Client) GuestStatus(ctx context.Context, node, guestType string, vmid uint32) (json.RawMessage, error) {
	base, err := guestPath(node, guestType, vmid)
	if err != nil {
		return nil, err
	}
	var status json.RawMessage
	err = c.get(ctx, base+"/status/current", &status)
	return status, err
}

// GuestConfig returns the configuration of a guest.
func (c *Client) GuestConfig(ctx context.Context, node, guestType string, vmid uint32) (json.RawMessage, error) {
	base, err := guestPath(node, guestType, vmid)
	if err != nil {
		return nil, err
	}
	var config json.RawMessage
	err = c.get(ctx, base+"/config", &config)
	return config, err
}

func guestPath(node, guestType string, vmid uint32) (string, error) {
	if guestType != "qemu" && guestType != "lxc" {
		return "", fmt.Errorf("invalid guest type %q", guestType)
	}
	return "/nodes/" + url.PathEscape(node) + "/" + guestType + "/" + strconv.FormatUint(uint64(vmid), 10), nil
}
