//go:build testing && !windows

package agent

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsSafeUpdateDataDirForEuid(t *testing.T) {
	tempDir := t.TempDir()

	// Non-root updaters keep their normal data directory choice.
	assert.True(t, isSafeUpdateDataDirForEuid(tempDir, 1000))

	// When invoked as root, a directory owned by a non-root user must be rejected.
	if os.Geteuid() != 0 {
		assert.False(t, isSafeUpdateDataDirForEuid(tempDir, 0))
	} else {
		assert.True(t, isSafeUpdateDataDirForEuid(tempDir, 0))
	}

	assert.False(t, isSafeUpdateDataDirForEuid(tempDir+"/does-not-exist", 0))
}
