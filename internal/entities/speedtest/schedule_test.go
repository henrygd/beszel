package speedtest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeSchedule(t *testing.T) {
	assert.Equal(t, "0 */6 * * *", NormalizeSchedule("  0 \t*/6  * * *\n"))
	assert.Equal(t, "@hourly", NormalizeSchedule(" @hourly "))
}

func TestValidateSchedule(t *testing.T) {
	valid := []string{
		"*/15 * * * *",
		"0 * * * *",
		"@hourly",
		"@daily",
		"@yearly",
		"0 */6 * * *",
		"30 3 * * 1-5",
		"0,30 * * * *",
		"0 0 29 2 *", // leap day only
		" 0  3 * * * ",
		"0 0 1 * *",
	}
	for _, expr := range valid {
		assert.NoError(t, ValidateSchedule(expr), expr)
	}

	invalid := map[string]string{
		"":             "",
		"0 * * *":      "",
		"60 * * * *":   "",
		"* * * * *":    "at least 15 minutes apart",
		"*/14 * * * *": "at least 15 minutes apart",
		"0,10 * * * *": "at least 15 minutes apart",
		// 23:55 and 00:05 the next day are 10 minutes apart.
		"5,55 0,23 * * *": "at least 15 minutes apart",
		"0 0 30 2 *":      "never runs",
		// PocketBase requires both the date and the weekday to match.
		"0 0 31 4 *": "never runs",
	}
	for expr, want := range invalid {
		err := ValidateSchedule(expr)
		require.Error(t, err, expr)
		assert.Contains(t, err.Error(), want, expr)
	}
}
