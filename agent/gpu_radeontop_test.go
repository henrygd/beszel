package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestParseRadeontopUsage pins which radeontop dump lines yield a utilization value.
func TestParseRadeontopUsage(t *testing.T) {
	tests := []struct {
		name string
		line string
		want float64
		ok   bool
	}{
		{"idle line", "1796449703.622845: bus 04, gpu 0.00%, ee 0.00%, vgt 0.00%, ta 0.00%, sx 0.00%, sh 0.00%, vram 39.35% 15.82mb, sclk 30.77% 0.400ghz", 0, true},
		{"busy line", "1647208054.622845: bus 05, gpu 83.50%, ee 0.00%, sc 0.83%, cb 0.83%", 83.5, true},
		{"full load", "1.5: bus 04, gpu 100.00%, ee 0.00%", 100, true},
		{"integer value", "1.5: bus 04, gpu 7%, ee 0.00%", 7, true},
		{"header line", "Dumping to -, line limit 0.", 0, false},
		{"empty line", "", 0, false},
		{"out of range", "1.5: bus 04, gpu 250.00%, ee 0.00%", 0, false},
		{"other blocks only", "1.5: bus 04, ee 5.00%, vgt 1.00%", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseRadeontopUsage(tt.line)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}
