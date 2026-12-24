//go:build testing

package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSyspatchCheck(t *testing.T) {
	packages := parseSyspatchCheck("008_xserver\n009_unwind\n\n")
	require.Len(t, packages, 2)
	assert.Equal(t, "syspatch 008_xserver", packages[0].Name)
	assert.Equal(t, "008_xserver", packages[0].Available)
	assert.True(t, packages[0].Security)
	assert.Equal(t, uint16(2), countSecurity(packages))
}

func TestParsePkgAddUpdates(t *testing.T) {
	out := `quirks-7.227->7.227 signed on 2026-11-20T10:11:12Z
haproxy-3.2.20->3.2.23: ok
vim-9.1.1-no_x11->9.1.2-no_x11: ok
haproxy-3.2.20->3.2.23: ok
Read shared items: ok
`
	packages := parsePkgAddUpdates(out)
	require.Len(t, packages, 2)
	assert.Equal(t, "haproxy", packages[0].Name)
	assert.Equal(t, "3.2.20", packages[0].Current)
	assert.Equal(t, "3.2.23", packages[0].Available)
	assert.False(t, packages[0].Security)
	assert.Equal(t, "vim", packages[1].Name)
	assert.Equal(t, "9.1.1-no_x11", packages[1].Current)
	assert.Equal(t, "9.1.2-no_x11", packages[1].Available)
}
