//go:build testing

package agent

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/agent/health"
	"github.com/henrygd/beszel/internal/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gossh "golang.org/x/crypto/ssh"
)

func createTestAgent(t *testing.T) *Agent {
	dataDir := t.TempDir()
	agent, err := NewAgent(dataDir)
	require.NoError(t, err)
	return agent
}

func createTestServerOptions(t *testing.T) ServerOptions {
	// Generate test key pair
	_, privKey, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	sshPubKey, err := gossh.NewPublicKey(privKey.Public().(ed25519.PublicKey))
	require.NoError(t, err)

	// Find available port
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()

	return ServerOptions{
		Network: "tcp",
		Addr:    fmt.Sprintf("127.0.0.1:%d", port),
		Keys:    []gossh.PublicKey{sshPubKey},
	}
}

func newTestSigner(t *testing.T) gossh.Signer {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	signer, err := gossh.NewSignerFromKey(privateKey)
	require.NoError(t, err)
	return signer
}

// useTempHealthFile points the health package at a file in a test directory,
// so no test reads or writes the host-wide health file.
func useTempHealthFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "health")
	t.Cleanup(health.SetPathsForTest(path))
	return path
}

// runningAgent is an agent whose Start runs in the background.
type runningAgent struct {
	*Agent
	addr    string
	cancel  context.CancelFunc
	done    <-chan error  // receives Start's result
	stopped chan struct{} // closed once Start has returned
}

// runTestAgent calls Start in the background with the given options, using a
// temporary health file. Cleanup cancels it and waits for it to return.
func runTestAgent(t *testing.T, opts ServerOptions) *runningAgent {
	t.Helper()
	useTempHealthFile(t)
	a := createTestAgent(t)
	ctx, cancel := context.WithCancel(t.Context())
	errc := make(chan error, 1)
	stopped := make(chan struct{})
	go func() {
		errc <- a.Start(ctx, opts)
		close(stopped)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-stopped:
		case <-time.After(30 * time.Second):
			t.Error("agent did not stop during cleanup")
		}
	})
	return &runningAgent{Agent: a, addr: opts.Addr, cancel: cancel, done: errc, stopped: stopped}
}

// startTestAgent runs Start on an ephemeral local port with the given keys and
// waits until the SSH server accepts connections.
func startTestAgent(t *testing.T, keys ...gossh.PublicKey) *runningAgent {
	t.Helper()
	opts := createTestServerOptions(t)
	opts.Keys = keys
	ra := runTestAgent(t, opts)
	require.Eventually(t, func() bool {
		select {
		case <-ra.stopped:
			return true
		default:
		}
		return health.Check() == nil && dialable(opts.Addr)
	}, 5*time.Second, 10*time.Millisecond, "agent did not start listening")
	select {
	case <-ra.stopped:
		t.Fatalf("Start returned before serving: %v", <-ra.done)
	default:
	}
	return ra
}

func dialable(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// sshRequest sends one CBOR request the way the hub's SSH transport does and
// returns the single response.
func sshRequest(t *testing.T, addr string, signer gossh.Signer, action common.WebSocketAction) common.AgentResponse {
	t.Helper()
	client, err := gossh.Dial("tcp", addr, &gossh.ClientConfig{
		User:            "hub",
		Auth:            []gossh.AuthMethod{gossh.PublicKeys(signer)},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(),
		Timeout:         4 * time.Second,
		ClientVersion:   "SSH-2.0-beszel_0.21.2",
	})
	require.NoError(t, err)
	defer client.Close()
	session, err := client.NewSession()
	require.NoError(t, err)
	defer session.Close()
	stdout, err := session.StdoutPipe()
	require.NoError(t, err)
	stdin, err := session.StdinPipe()
	require.NoError(t, err)
	require.NoError(t, session.Shell())
	require.NoError(t, cbor.NewEncoder(stdin).Encode(common.HubRequest[any]{Action: action}))
	require.NoError(t, stdin.Close())

	output := waitSessionOutput(t, func() ([]byte, error) { return io.ReadAll(stdout) })
	var resp common.AgentResponse
	require.NoError(t, cbor.Unmarshal(output, &resp), "response must be a single CBOR AgentResponse")
	return resp
}

func TestStartServesSSHAndStops(t *testing.T) {
	signer := newTestSigner(t)
	ra := startTestAgent(t, signer.PublicKey())

	resp := sshRequest(t, ra.addr, signer, common.GetData)
	assert.Empty(t, resp.Error)
	require.NotNil(t, resp.SystemData, "GetData must answer system data")

	ra.cancel()
	requireAgentStopped(t, ra.done, "agent did not stop after cancellation")
	requirePortReleased(t, ra.addr)
}

func TestUnknownKeyRefused(t *testing.T) {
	authorized := newTestSigner(t)
	ra := startTestAgent(t, authorized.PublicKey())

	client, err := gossh.Dial("tcp", ra.addr, &gossh.ClientConfig{
		User:            "hub",
		Auth:            []gossh.AuthMethod{gossh.PublicKeys(newTestSigner(t))},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(),
		Timeout:         4 * time.Second,
	})
	if client != nil {
		_ = client.Close()
	}
	require.Error(t, err, "a key that is not in KEY must be refused")
	assert.Contains(t, err.Error(), "unable to authenticate")
}

func TestFingerprintAndMonitorsUnsupported(t *testing.T) {
	signer := newTestSigner(t)
	ra := startTestAgent(t, signer.PublicKey())

	for _, action := range []common.WebSocketAction{common.CheckFingerprint, common.SyncNetworkMonitors} {
		resp := sshRequest(t, ra.addr, signer, action)
		assert.Equal(t, "unsupported", resp.Error, "action %d", action)
	}
}

func TestHealthFileRefreshed(t *testing.T) {
	previous := healthRefreshInterval
	healthRefreshInterval = 20 * time.Millisecond
	t.Cleanup(func() { healthRefreshInterval = previous })

	signer := newTestSigner(t)
	ra := startTestAgent(t, signer.PublicKey())
	require.NoError(t, health.Check(), "health check must pass while serving")

	// Remove the file: only the periodic refresh can bring it back.
	require.NoError(t, health.CleanUp())
	require.Error(t, health.Check())
	require.Eventually(t, func() bool { return health.Check() == nil },
		5*time.Second, 10*time.Millisecond, "health file was not refreshed while serving")

	ra.cancel()
	requireAgentStopped(t, ra.done, "agent did not stop after cancellation")
	require.Error(t, health.Check(), "health check must fail once the agent stopped")
}

func TestStopServerIsACleanStop(t *testing.T) {
	signer := newTestSigner(t)
	ra := startTestAgent(t, signer.PublicKey())

	require.NoError(t, ra.StopServer())
	requireAgentStopped(t, ra.done, "agent did not return after StopServer")
	require.Error(t, health.Check(), "health check must fail once the agent stopped")
}

func TestStartFailsWhenAddressInUse(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer busy.Close()

	opts := createTestServerOptions(t)
	opts.Addr = busy.Addr().String()
	ra := runTestAgent(t, opts)
	select {
	case err := <-ra.done:
		require.Error(t, err, "Start must fail when the address is in use")
	case <-time.After(10 * time.Second):
		t.Fatal("Start did not return although the address is in use")
	}
	require.Error(t, health.Check(), "health check must fail when the agent could not listen")
}

func TestDisableSSHIgnored(t *testing.T) {
	t.Setenv("BESZEL_AGENT_DISABLE_SSH", "true")
	signer := newTestSigner(t)
	ra := startTestAgent(t, signer.PublicKey())

	resp := sshRequest(t, ra.addr, signer, common.GetData)
	assert.Empty(t, resp.Error)
	require.NotNil(t, resp.SystemData, "the SSH server must serve despite DISABLE_SSH")
}

func TestIgnoredSettings(t *testing.T) {
	for _, name := range []string{"HUB_URL", "TOKEN", "DISABLE_SSH"} {
		t.Setenv(name, "")
		t.Setenv("BESZEL_AGENT_"+name, "")
	}
	assert.Empty(t, ignoredSettings())

	t.Setenv("BESZEL_AGENT_HUB_URL", "http://hub.example")
	t.Setenv("BESZEL_AGENT_TOKEN", "token")
	t.Setenv("DISABLE_SSH", "true")
	assert.Equal(t, []string{"HUB_URL", "TOKEN"}, ignoredSettings(), "the prefixed empty value wins")
	t.Setenv("BESZEL_AGENT_DISABLE_SSH", "true")
	assert.Equal(t, []string{"HUB_URL", "TOKEN", "DISABLE_SSH"}, ignoredSettings())
}
