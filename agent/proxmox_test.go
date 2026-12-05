//go:build testing

package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/agent/pve"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/proxmox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeProxmox serves /cluster/status and /cluster/resources from mutable state.
type fakeProxmox struct {
	mu             sync.Mutex
	resources      string
	statusCode     int // response code for /cluster/status (0 = 200)
	resourcesCode  int // response code for /cluster/resources (0 = 200)
	statusCalls    int
	resourcesCalls int
	configs        map[string]string // config responses by path, overriding the defaults
	configCalls    map[string]int
}

func (f *fakeProxmox) setConfig(path, config string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.configs == nil {
		f.configs = make(map[string]string)
	}
	f.configs[path] = config
}

func (f *fakeProxmox) configCallCount(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configCalls[path]
}

func (f *fakeProxmox) setResources(resources string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resources = resources
}

func (f *fakeProxmox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasSuffix(r.URL.Path, "/config") {
		if f.configCalls == nil {
			f.configCalls = make(map[string]int)
		}
		f.configCalls[r.URL.Path]++
		if config, ok := f.configs[r.URL.Path]; ok {
			fmt.Fprintf(w, `{"data":%s}`, config)
			return
		}
	}
	switch r.URL.Path {
	case "/api2/json/cluster/status":
		f.statusCalls++
		if f.statusCode != 0 {
			w.WriteHeader(f.statusCode)
			return
		}
		fmt.Fprint(w, `{"data":[{"type":"node","name":"pve","local":1},{"type":"node","name":"other","local":0}]}`)
	case "/api2/json/cluster/resources":
		f.resourcesCalls++
		if f.resourcesCode != 0 {
			w.WriteHeader(f.resourcesCode)
			return
		}
		fmt.Fprintf(w, `{"data":[%s]}`, f.resources)
	case "/api2/json/nodes/pve/qemu/100/status/current":
		fmt.Fprint(w, `{"data":{"status":"running","qmpstatus":"running"}}`)
	case "/api2/json/nodes/pve/qemu/100/config":
		fmt.Fprint(w, `{"data":{"name":"web","cores":4}}`)
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestProxmoxManager(t *testing.T, fake *fakeProxmox, node string) (*proxmoxManager, *fakeClock) {
	t.Helper()
	server := httptest.NewTLSServer(fake)
	t.Cleanup(server.Close)
	client, err := pve.NewClient(pve.Config{URL: server.URL, Token: "root@pam!test=secret", InsecureTLS: true})
	require.NoError(t, err)
	pm := newProxmoxManagerWithClient(client, node)
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	pm.now = clock.now
	pm.hostname = func() (string, error) { return "pve.example.com", nil }
	return pm, clock
}

const nodeResource = `{"id":"node/pve","type":"node","node":"pve","status":"online","maxcpu":8}`

func vmResource(vmid int, node, status string, netOut, netIn, read, write, uptime uint64) string {
	return fmt.Sprintf(`{"id":"qemu/%[1]d","type":"qemu","vmid":%[1]d,"name":"vm%[1]d","node":%[2]q,"status":%[3]q,`+
		`"cpu":0.5,"maxcpu":4,"mem":2097152,"maxmem":4194304,"maxdisk":1000,`+
		`"netout":%[4]d,"netin":%[5]d,"diskread":%[6]d,"diskwrite":%[7]d,"uptime":%[8]d}`,
		vmid, node, status, netOut, netIn, read, write, uptime)
}

func findGuest(guests []*proxmox.Guest, vmid uint32) *proxmox.Guest {
	for _, g := range guests {
		if g.VMID == vmid {
			return g
		}
	}
	return nil
}

func TestNewProxmoxManagerEnv(t *testing.T) {
	t.Run("unset", func(t *testing.T) {
		t.Setenv("PROXMOX_TOKEN", "")
		assert.Nil(t, newProxmoxManager())
	})
	t.Run("malformed", func(t *testing.T) {
		t.Setenv("PROXMOX_TOKEN", "not-a-token")
		assert.Nil(t, newProxmoxManager())
	})
	t.Run("invalid url", func(t *testing.T) {
		t.Setenv("PROXMOX_TOKEN", "root@pam!beszel=secret")
		t.Setenv("PROXMOX_URL", "ftp://pve")
		assert.Nil(t, newProxmoxManager())
	})
	t.Run("valid with prefix and node", func(t *testing.T) {
		t.Setenv("BESZEL_AGENT_PROXMOX_TOKEN", "root@pam!beszel=secret")
		t.Setenv("PROXMOX_NODE", " pve2 ")
		pm := newProxmoxManager()
		require.NotNil(t, pm)
		assert.Equal(t, "pve2", pm.nodeOverride)
	})
}

func TestProxmoxDefaultInsecureTLS(t *testing.T) {
	for raw, want := range map[string]bool{
		"":                        true,
		"https://localhost:8006":  true,
		"127.0.0.1:8006":          true,
		"https://[::1]:8006":      true,
		"https://pve.example.com": false,
		"192.168.1.10:8006":       false,
		"ftp://pve":               false,
	} {
		assert.Equal(t, want, proxmoxDefaultInsecureTLS(raw), raw)
	}
}

func TestProxmoxGetGuests(t *testing.T) {
	fake := &fakeProxmox{}
	fake.setResources(nodeResource + "," +
		vmResource(100, "pve", "running", 0, 0, 0, 0, 100) + "," +
		vmResource(101, "pve", "stopped", 0, 0, 0, 0, 0) + "," +
		vmResource(102, "other", "running", 0, 0, 0, 0, 100) + "," +
		`{"id":"qemu/9000","type":"qemu","vmid":9000,"name":"tmpl","node":"pve","status":"stopped","template":1},` +
		`{"id":"lxc/103","type":"lxc","vmid":103,"node":"pve","status":"running","cpu":0.5,"maxcpu":8,"mem":1048576,"disk":500,"maxdisk":1000,"tags":"web;prod"}`)
	pm, _ := newTestProxmoxManager(t, fake, "")

	guests, err := pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Equal(t, "pve", pm.node, "node from /cluster/status")
	require.Len(t, guests, 3, "other node and template excluded")

	vm := findGuest(guests, 100)
	require.NotNil(t, vm)
	assert.Equal(t, "vm100", vm.Name)
	assert.Equal(t, proxmox.TypeQemu, vm.Type)
	// 0.5 of 4 vCPUs on an 8 thread host = 25%
	assert.Equal(t, 25.0, vm.Cpu)
	assert.Equal(t, 4.0, vm.MaxCpu)
	assert.Equal(t, uint64(2097152), vm.Mem)
	assert.Equal(t, uint64(4194304), vm.MaxMem)
	assert.Equal(t, uint64(100), vm.Uptime)

	stopped := findGuest(guests, 101)
	require.NotNil(t, stopped)
	assert.Equal(t, "stopped", stopped.Status)
	assert.Zero(t, stopped.Cpu)
	assert.Zero(t, stopped.Mem, "stopped guests report no usage")
	assert.Equal(t, uint64(4194304), stopped.MaxMem)

	ct := findGuest(guests, 103)
	require.NotNil(t, ct)
	assert.Equal(t, "lxc 103", ct.Name, "fallback name")
	assert.Equal(t, 50.0, ct.Cpu)
	assert.Equal(t, uint64(500), ct.Disk)
	assert.Equal(t, "web;prod", ct.Tags)

	assert.Equal(t, []uint16{3, 2}, proxmoxGuestCounts(guests))
}

func TestProxmoxCpuWithoutNodeEntry(t *testing.T) {
	fake := &fakeProxmox{}
	fake.setResources(vmResource(100, "pve", "running", 0, 0, 0, 0, 100))
	pm, _ := newTestProxmoxManager(t, fake, "pve")

	guests, err := pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	require.Len(t, guests, 1)
	want := min(100, 0.5*4/float64(runtime.NumCPU())*100)
	assert.InDelta(t, want, guests[0].Cpu, 0.01)
	assert.True(t, pm.warned["node"])
}

func TestProxmoxRates(t *testing.T) {
	fake := &fakeProxmox{}
	fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", 1000, 2000, 3000, 4000, 100))
	pm, clock := newTestProxmoxManager(t, fake, "pve")

	const rtCache = uint16(1000)
	get := func(cacheTime uint16) *proxmox.Guest {
		t.Helper()
		guests, err := pm.getGuests(cacheTime)
		require.NoError(t, err)
		require.Len(t, guests, 1)
		return guests[0]
	}

	// first samples establish baselines
	g := get(defaultDataCacheTimeMs)
	assert.Zero(t, g.NetIO)
	g = get(rtCache)
	assert.Zero(t, g.DiskIO)

	// counters advance after 10 seconds
	clock.advance(10 * time.Second)
	fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", 11000, 22000, 33000, 44000, 110))
	g = get(rtCache)
	assert.Equal(t, [2]uint64{1000, 2000}, g.NetIO)
	assert.Equal(t, [2]uint64{3000, 4000}, g.DiskIO)

	// cached response within TTL is reused and the rate is held
	clock.advance(1 * time.Second)
	g = get(rtCache)
	assert.Equal(t, [2]uint64{1000, 2000}, g.NetIO)
	assert.Equal(t, 2, fake.resourcesCalls, "resources reused within TTL")

	// stale stats (uptime unchanged) keep the last rate within the hold window
	clock.advance(5 * time.Second)
	g = get(rtCache)
	assert.Equal(t, [2]uint64{1000, 2000}, g.NetIO)
	assert.Equal(t, 3, fake.resourcesCalls)

	// and drop to zero after it
	clock.advance(20 * time.Second)
	g = get(rtCache)
	assert.Zero(t, g.NetIO)
	assert.Zero(t, g.DiskIO)

	// the 60s interval is tracked separately: 60s since its baseline
	clock.advance(24 * time.Second)
	fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", 61000, 62000, 63000, 64000, 160))
	g = get(defaultDataCacheTimeMs)
	assert.Equal(t, [2]uint64{1000, 1000}, g.NetIO)
	assert.Equal(t, [2]uint64{1000, 1000}, g.DiskIO)

	// a restart (uptime and counters reset) re-baselines instead of reporting a huge delta
	clock.advance(60 * time.Second)
	fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", 10, 10, 10, 10, 5))
	g = get(defaultDataCacheTimeMs)
	assert.Zero(t, g.NetIO)
	assert.Zero(t, g.DiskIO)

	// stopped guests drop their rate state
	clock.advance(10 * time.Second)
	fake.setResources(nodeResource + "," + vmResource(100, "pve", "stopped", 0, 0, 0, 0, 0))
	get(defaultDataCacheTimeMs)
	assert.Empty(t, pm.rates[defaultDataCacheTimeMs])
}

func TestProxmoxRatesSampleTiming(t *testing.T) {
	setup := func(t *testing.T) (poll func(wait time.Duration, counter, uptime uint64) *proxmox.Guest) {
		fake := &fakeProxmox{}
		pm, clock := newTestProxmoxManager(t, fake, "pve")
		return func(wait time.Duration, counter, uptime uint64) *proxmox.Guest {
			t.Helper()
			clock.advance(wait)
			fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", counter, counter, counter, counter, uptime))
			guests, err := pm.getGuests(defaultDataCacheTimeMs)
			require.NoError(t, err)
			require.Len(t, guests, 1)
			return guests[0]
		}
	}
	assertRate := func(t *testing.T, want uint64, g *proxmox.Guest) {
		t.Helper()
		assert.Equal(t, [2]uint64{want, want}, g.NetIO)
		assert.Equal(t, [2]uint64{want, want}, g.DiskIO)
	}

	t.Run("burst after idle is not averaged over the idle period", func(t *testing.T) {
		poll := setup(t)
		uptime := uint64(100)
		poll(0, 1000, uptime)
		for range 30 {
			uptime += 60
			assertRate(t, 0, poll(time.Minute, 1000, uptime))
		}
		assertRate(t, 10_000_000, poll(time.Minute, 1000+600_000_000, uptime+60))
	})

	t.Run("idle sample drops the rate to zero without waiting for the hold", func(t *testing.T) {
		poll := setup(t)
		poll(0, 0, 100)
		assertRate(t, 1000, poll(10*time.Second, 10_000, 110))
		assertRate(t, 0, poll(10*time.Second, 10_000, 120))
	})

	t.Run("stalled stats do not cause a spike on recovery", func(t *testing.T) {
		poll := setup(t)
		poll(0, 0, 100)
		assertRate(t, 1000, poll(time.Minute, 60_000, 160))
		for range 5 {
			assertRate(t, 0, poll(time.Minute, 60_000, 160))
		}
		// six minutes of I/O at 1000 B/s arrives at once
		assertRate(t, 1000, poll(time.Minute, 420_000, 520))
	})

	t.Run("elapsed time comes from uptime", func(t *testing.T) {
		poll := setup(t)
		poll(0, 0, 100)
		// the samples are 10s apart, but the second is seen 14s after the first
		assertRate(t, 1000, poll(14*time.Second, 10_000, 110))
	})

	t.Run("clock is used when uptime is not reported", func(t *testing.T) {
		poll := setup(t)
		poll(0, 0, 0)
		assertRate(t, 1000, poll(time.Minute, 60_000, 0))
	})
}

func TestProxmoxNodeResolution(t *testing.T) {
	t.Run("override skips cluster status", func(t *testing.T) {
		fake := &fakeProxmox{}
		pm, _ := newTestProxmoxManager(t, fake, "pve2")
		_, err := pm.getGuests(defaultDataCacheTimeMs)
		require.NoError(t, err)
		assert.Equal(t, "pve2", pm.node)
		assert.Zero(t, fake.statusCalls)
	})
	t.Run("hostname fallback without Sys.Audit", func(t *testing.T) {
		fake := &fakeProxmox{statusCode: http.StatusForbidden}
		pm, _ := newTestProxmoxManager(t, fake, "")
		_, err := pm.getGuests(defaultDataCacheTimeMs)
		require.NoError(t, err)
		assert.Equal(t, "pve", pm.node, "short hostname")
	})
	t.Run("bad token does not fall back", func(t *testing.T) {
		fake := &fakeProxmox{statusCode: http.StatusUnauthorized}
		pm, _ := newTestProxmoxManager(t, fake, "")
		_, err := pm.getGuests(defaultDataCacheTimeMs)
		require.Error(t, err)
		assert.True(t, pve.IsStatus(err, http.StatusUnauthorized))
		assert.Empty(t, pm.node)
	})
}

func TestProxmoxRetryBackoff(t *testing.T) {
	fake := &fakeProxmox{resourcesCode: http.StatusInternalServerError}
	pm, clock := newTestProxmoxManager(t, fake, "pve")

	_, err := pm.getGuests(defaultDataCacheTimeMs)
	require.Error(t, err)
	assert.Equal(t, 1, fake.resourcesCalls)

	// further requests within the retry interval return the cached error
	clock.advance(10 * time.Second)
	_, err2 := pm.getGuests(defaultDataCacheTimeMs)
	assert.Equal(t, err, err2)
	assert.Equal(t, 1, fake.resourcesCalls)

	// after the retry interval the API is queried again
	fake.mu.Lock()
	fake.resourcesCode = 0
	fake.resources = nodeResource
	fake.mu.Unlock()
	clock.advance(proxmoxRetryInterval)
	guests, err := pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Empty(t, guests)
	assert.NotNil(t, guests, "successful empty poll returns an empty slice")
	assert.Equal(t, 2, fake.resourcesCalls)
	assert.Equal(t, []uint16{0, 0}, proxmoxGuestCounts(guests))
}

func TestGatherStatsProxmoxConfigured(t *testing.T) {
	t.Setenv("PROXMOX_TOKEN", "")
	t.Setenv("BESZEL_AGENT_PROXMOX_TOKEN", "")
	agent := createTestAgent(t)
	info := agent.gatherStats(common.DataRequestOptions{CacheTimeMs: 1000}).Info
	assert.False(t, info.ProxmoxConfigured)
	assert.Nil(t, info.Proxmox)

	// use a different cache interval for each request to skip the stats cache
	fake := &fakeProxmox{resourcesCode: http.StatusInternalServerError}
	pm, clock := newTestProxmoxManager(t, fake, "pve")
	agent.proxmoxManager = pm
	info = agent.gatherStats(common.DataRequestOptions{CacheTimeMs: 1001}).Info
	assert.True(t, info.ProxmoxConfigured, "set when the poll fails")
	assert.Nil(t, info.Proxmox, "a failed poll has no counts")

	fake.mu.Lock()
	fake.resourcesCode = 0
	fake.mu.Unlock()
	fake.setResources(nodeResource)
	clock.advance(proxmoxRetryInterval)
	info = agent.gatherStats(common.DataRequestOptions{CacheTimeMs: 1002}).Info
	assert.True(t, info.ProxmoxConfigured)
	assert.Equal(t, []uint16{0, 0}, info.Proxmox)
}

func TestProxmoxGuestDetails(t *testing.T) {
	fake := &fakeProxmox{}
	fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", 0, 0, 0, 0, 1))
	pm, _ := newTestProxmoxManager(t, fake, "pve")

	details, err := pm.guestDetails(100)
	require.NoError(t, err)
	assert.Equal(t, "qemu", details.Type)
	assert.JSONEq(t, `{"status":"running","qmpstatus":"running"}`, string(details.Status))
	assert.JSONEq(t, `{"name":"web","cores":4}`, string(details.Config))

	_, err = pm.guestDetails(555)
	assert.Error(t, err)

	// options that often contain credentials are removed
	fake.setConfig("/api2/json/nodes/pve/qemu/100/config", `{"cores":4,"env":"KEY=secret","args":"secret","lxc":[["lxc.environment","KEY=secret"]]}`)
	details, err = pm.guestDetails(100)
	require.NoError(t, err)
	assert.JSONEq(t, `{"cores":4}`, string(details.Config))
}

// newConfigErrorManager returns a manager for a fake API that returns an error
// with the given status code for VM 100's config.
func newConfigErrorManager(t *testing.T, code int) *proxmoxManager {
	t.Helper()
	fake := &fakeProxmox{}
	fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", 0, 0, 0, 0, 1))
	mux := http.NewServeMux()
	mux.Handle("/", fake)
	mux.HandleFunc("/api2/json/nodes/pve/qemu/100/config", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		fmt.Fprint(w, `{"message":"Permission check failed (/vms/100, VM.Config.Options)\n"}`)
	})
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	client, err := pve.NewClient(pve.Config{URL: server.URL, Token: "root@pam!test=secret", InsecureTLS: true})
	require.NoError(t, err)
	return newProxmoxManagerWithClient(client, "pve")
}

func TestProxmoxGuestDetailsErrors(t *testing.T) {
	newManager := func(t *testing.T, statusHandler http.HandlerFunc) (*proxmoxManager, *httptest.Server) {
		t.Helper()
		fake := &fakeProxmox{}
		fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", 0, 0, 0, 0, 1))
		mux := http.NewServeMux()
		mux.Handle("/", fake)
		mux.HandleFunc("/api2/json/nodes/pve/qemu/100/status/current", statusHandler)
		server := httptest.NewTLSServer(mux)
		t.Cleanup(server.Close)
		client, err := pve.NewClient(pve.Config{URL: server.URL, Token: "root@pam!test=secret", InsecureTLS: true})
		require.NoError(t, err)
		return newProxmoxManagerWithClient(client, "pve"), server
	}

	t.Run("api error keeps the setup hint", func(t *testing.T) {
		pm, _ := newManager(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"message":"Permission check failed (/vms/100, VM.Audit)"}`)
		})
		_, err := pm.guestDetails(100)
		assert.ErrorContains(t, proxmoxUserError(err), "PVEAuditor")
	})

	t.Run("status is kept when the config is forbidden", func(t *testing.T) {
		pm := newConfigErrorManager(t, http.StatusForbidden)
		details, err := pm.guestDetails(100)
		require.NoError(t, err)

		// as received by the hub and sent to the browser
		encoded, err := cbor.Marshal(details)
		require.NoError(t, err)
		var decoded proxmox.GuestDetails
		require.NoError(t, cbor.Unmarshal(encoded, &decoded))
		body, err := json.Marshal(decoded)
		require.NoError(t, err)
		assert.JSONEq(t, `{"type":"qemu","status":{"status":"running","qmpstatus":"running"},"config":null,
			"configError":"proxmox api /nodes/pve/qemu/100/config: 403 Permission check failed (/vms/100, VM.Config.Options)"}`, string(body))
	})

	t.Run("other config errors fail the request", func(t *testing.T) {
		pm := newConfigErrorManager(t, http.StatusInternalServerError)
		_, err := pm.guestDetails(100)
		assert.True(t, pve.IsStatus(err, http.StatusInternalServerError))
	})

	t.Run("slow api times out", func(t *testing.T) {
		defer func(d time.Duration) { proxmoxDetailsTimeout = d }(proxmoxDetailsTimeout)
		pm, _ := newManager(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		_, err := pm.getGuests(defaultDataCacheTimeMs)
		require.NoError(t, err)

		proxmoxDetailsTimeout = 100 * time.Millisecond
		start := time.Now()
		_, err = pm.guestDetails(100)
		assert.Less(t, time.Since(start), 3*time.Second)
		assert.EqualError(t, proxmoxUserError(err), "the Proxmox API did not respond in time")
	})

	t.Run("network error hides the address", func(t *testing.T) {
		pm, server := newManager(t, func(http.ResponseWriter, *http.Request) {})
		_, err := pm.getGuests(defaultDataCacheTimeMs)
		require.NoError(t, err)

		server.Close()
		_, err = pm.guestDetails(100)
		require.ErrorContains(t, err, "127.0.0.1")
		assert.EqualError(t, proxmoxUserError(err), "cannot reach the Proxmox API (see the agent logs)")
	})
}

func TestProxmoxRunningStats(t *testing.T) {
	fake := &fakeProxmox{}
	fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", 0, 0, 0, 0, 1))
	pm, _ := newTestProxmoxManager(t, fake, "pve")

	guests, err := pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	stats := proxmox.RunningStats(guests)
	require.Len(t, stats, 1)
	assert.Equal(t, uint32(100), stats[0].VMID)
	assert.Equal(t, 2.0, stats[0].Mem, "MB")
}

func TestProxmoxVMDiskSizes(t *testing.T) {
	const vmConfig = "/api2/json/nodes/pve/qemu/107/config"
	const ctConfig = "/api2/json/nodes/pve/lxc/103/config"
	fake := &fakeProxmox{}
	// Proxmox reports only the boot disk (96M) as maxdisk
	fake.setResources(nodeResource + "," +
		`{"id":"qemu/107","type":"qemu","vmid":107,"node":"pve","status":"running","maxdisk":100663296},` +
		`{"id":"qemu/108","type":"qemu","vmid":108,"node":"pve","status":"stopped","maxdisk":5000},` +
		`{"id":"lxc/103","type":"lxc","vmid":103,"node":"pve","status":"running","disk":500,"maxdisk":1000}`)
	fake.setConfig(vmConfig, `{
		"sata0":"local:iso/opencore.iso,cache=unsafe,media=disk,size=96M",
		"sata2":"local:iso/recovery.iso,cache=unsafe,media=disk,size=1450M",
		"virtio0":"local-lvm:vm-107-disk-1,cache=none,discard=on,size=128G",
		"scsi1":"local-lvm:vm-107-disk-2,size=1T",
		"ide2":"local:iso/debian.iso,media=cdrom,size=600M",
		"efidisk0":"local-lvm:vm-107-disk-0,efitype=4m,size=4M",
		"unused0":"local-lvm:vm-107-disk-3",
		"cores":4
	}`)
	pm, clock := newTestProxmoxManager(t, fake, "pve")

	guests, err := pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Equal(t, uint64(128<<30+1<<40), findGuest(guests, 107).MaxDisk, "sum of VM disks, excluding ISOs and EFI")
	assert.Equal(t, uint64(5000), findGuest(guests, 108).MaxDisk, "falls back to maxdisk when the config is unavailable")
	assert.Equal(t, uint64(1000), findGuest(guests, 103).MaxDisk, "containers keep the root disk size")
	assert.Zero(t, fake.configCallCount(ctConfig), "container configs are not read")
	assert.Equal(t, 1, fake.configCallCount(vmConfig))

	// configs are reused until the TTL passes
	clock.advance(proxmoxResourcesTTL)
	_, err = pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Equal(t, 1, fake.configCallCount(vmConfig))

	// a resized disk is picked up after the TTL
	fake.setConfig(vmConfig, `{"virtio0":"local-lvm:vm-107-disk-1,size=256G"}`)
	clock.advance(proxmoxDiskSizeTTL)
	guests, err = pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Equal(t, uint64(256<<30), findGuest(guests, 107).MaxDisk)
	assert.Equal(t, 2, fake.configCallCount(vmConfig))

	// a change in the reported boot disk size triggers a reread
	fake.setResources(nodeResource + "," +
		`{"id":"qemu/107","type":"qemu","vmid":107,"node":"pve","status":"running","maxdisk":200000000}`)
	fake.setConfig(vmConfig, `{"virtio0":"local-lvm:vm-107-disk-1,size=300G"}`)
	clock.advance(proxmoxResourcesTTL)
	guests, err = pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Equal(t, uint64(300<<30), findGuest(guests, 107).MaxDisk)
	assert.Equal(t, 3, fake.configCallCount(vmConfig))
	assert.NotContains(t, pm.vmDisks, uint32(108), "state for removed VMs is dropped")
}

func TestProxmoxVMDiskSizeUnknown(t *testing.T) {
	for name, tc := range map[string]struct {
		config string
		want   uint64
	}{
		"no known sizes uses maxdisk":            {`{"scsi0":"/dev/disk/by-id/ata-disk"}`, 1000},
		"maxdisk larger than known sizes":        {`{"scsi0":"/dev/disk/by-id/ata-disk","scsi1":"lvm:vm-100-disk-0,size=500"}`, 1000},
		"known sizes larger than maxdisk":        {`{"scsi0":"/dev/disk/by-id/ata-disk","scsi1":"lvm:vm-100-disk-0,size=5000"}`, 5000},
		"boot ISO larger than disks is not used": {`{"sata0":"local:iso/boot.iso,media=disk,size=1000","scsi0":"lvm:vm-100-disk-0,size=500"}`, 500},
		"boot ISO without disks is not used":     {`{"ide2":"local:iso/boot.iso,media=cdrom,size=1000"}`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeProxmox{}
			fake.setResources(nodeResource + "," + vmResource(100, "pve", "running", 0, 0, 0, 0, 1))
			fake.setConfig("/api2/json/nodes/pve/qemu/100/config", tc.config)
			pm, _ := newTestProxmoxManager(t, fake, "pve")
			guests, err := pm.getGuests(defaultDataCacheTimeMs)
			require.NoError(t, err)
			require.Len(t, guests, 1)
			assert.Equal(t, tc.want, guests[0].MaxDisk)
		})
	}
}

func TestProxmoxVMDiskSizeRetry(t *testing.T) {
	const vmConfig = "/api2/json/nodes/pve/qemu/107/config"
	fake := &fakeProxmox{}
	fake.setResources(nodeResource + "," + vmResource(107, "pve", "running", 0, 0, 0, 0, 1))
	pm, clock := newTestProxmoxManager(t, fake, "pve")

	guests, err := pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err, "a config failure doesn't fail the poll")
	assert.Equal(t, uint64(1000), findGuest(guests, 107).MaxDisk)
	assert.True(t, pm.warned["vmconfig"], "failure is logged at the default level")

	fake.setConfig(vmConfig, `{"virtio0":"local-lvm:vm-107-disk-1,size=128G"}`)
	clock.advance(proxmoxResourcesTTL)
	_, err = pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Equal(t, 1, fake.configCallCount(vmConfig), "not retried before the retry interval")

	clock.advance(proxmoxRetryInterval)
	guests, err = pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Equal(t, uint64(128<<30), findGuest(guests, 107).MaxDisk)

	// a later failure keeps the known size
	fake.setConfig(vmConfig, `[]`)
	clock.advance(proxmoxDiskSizeTTL)
	guests, err = pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Equal(t, 3, fake.configCallCount(vmConfig))
	assert.Equal(t, uint64(128<<30), findGuest(guests, 107).MaxDisk)
}

func TestProxmoxVMDiskSizeSlowConfig(t *testing.T) {
	// VM 100's config never responds in time; VM 107 must still be read.
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/cluster/resources":
			fmt.Fprintf(w, `{"data":[%s,%s,%s]}`, nodeResource,
				vmResource(100, "pve", "running", 0, 0, 0, 0, 1), vmResource(107, "pve", "running", 0, 0, 0, 0, 1))
		case "/api2/json/nodes/pve/qemu/100/config":
			<-r.Context().Done()
		case "/api2/json/nodes/pve/qemu/107/config":
			fmt.Fprint(w, `{"data":{"virtio0":"local-lvm:vm-107-disk-1,size=128G"}}`)
		}
	}))
	t.Cleanup(server.Close)
	client, err := pve.NewClient(pve.Config{URL: server.URL, Token: "root@pam!test=secret", InsecureTLS: true})
	require.NoError(t, err)
	pm := newProxmoxManagerWithClient(client, "pve")
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	pm.now = clock.now

	_, err = pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	clock.advance(proxmoxResourcesTTL)
	guests, err := pm.getGuests(defaultDataCacheTimeMs)
	require.NoError(t, err)
	assert.Equal(t, uint64(1000), findGuest(guests, 100).MaxDisk)
	assert.Equal(t, uint64(128<<30), findGuest(guests, 107).MaxDisk)
}
