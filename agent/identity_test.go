//go:build testing

package agent

import (
	"testing"

	"github.com/henrygd/beszel"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionConstants(t *testing.T) {
	assert.Equal(t, "infrarr-agent", beszel.AppName)
	assert.Equal(t, "0.1.0", beszel.Version)
	assert.Equal(t, "0.21.2", beszel.ProtocolVersion)
}

func TestServerIdentification(t *testing.T) {
	assert.Equal(t, "SSH-2.0-infrarr-agent_0.1.0", newSSHServerConfig(nil).ServerVersion)

	// The identification a connecting client actually receives.
	client := dialTestAgentClient(t, "SSH-2.0-beszel_0.21.2")
	assert.Equal(t, "SSH-2.0-infrarr-agent_0.1.0", string(client.ServerVersion()))
}

func TestCallerVersionParsedFromBeszelIdent(t *testing.T) {
	version, err := extractHubVersion("SSH-2.0-beszel_0.21.2")
	require.NoError(t, err)
	assert.Equal(t, "0.21.2", version.String())

	agent, err := NewAgent(t.TempDir())
	require.NoError(t, err)
	ctx := &mockSSHContext{sessionID: "ident", clientVersion: "SSH-2.0-beszel_0.21.2"}
	assert.Equal(t, "0.21.2", agent.getHubVersion(ctx).String())
	// A current caller must not be served the legacy one-shot payload.
	assert.False(t, agent.getHubVersion(ctx).LT(beszel.MinVersionAgentResponse))
}
