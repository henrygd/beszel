//go:build testing

package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHasOtherPid(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   bool
	}{
		{"no processes", "", false},
		{"only the updater", "123\n", false},
		{"agent and updater", "456 123\n", true},
		{"only the agent", "456\n", true},
		{"pid containing the updater pid", "1234\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, hasOtherPid(tt.output, 123))
		})
	}
}
