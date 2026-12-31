//go:build testing

package agent

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseWindowsUpdates(t *testing.T) {
	out := "\ufeff" + `[
  {"title":"2026-12 Kumulatives Update für Windows 11 Version 25H2 für x64-basierte Systeme (KB5072033)","kb":"5072033","severity":"Critical","cats":["0FA1201D-4330-4FA8-8AE9-B877473B6441"]},
  {"title":"2026-11 .NET 9.0.11 Update for x64 Client (KB5068861)","kb":"5068861","severity":"","cats":["cd5ffd1e-e932-4e3a-bf74-18bf0b1bbd83"]},
  {"title":"Security Intelligence Update for Microsoft Defender Antivirus - KB2267602 (Version 1.441.207.0)","kb":"2267602","severity":"","cats":["e0789628-ce08-4437-be74-2495b842f43b","8c3fcc84-7410-4a95-8b89-a166a0190486"]},
  {"title":"Windows Malicious Software Removal Tool x64 - v5.138 (KB890830)","kb":"KB890830","severity":"","cats":["28bc880e-0592-4cbf-8f95-c79b17911d5f"]},
  {"title":"Feature update without article","kb":"","severity":"","cats":[]},
  {"title":"   ","kb":"1","severity":"","cats":[]}
]` + "\r\n"
	packages, err := parseWindowsUpdates(out)
	require.NoError(t, err)
	require.Len(t, packages, 4, "definition update and blank title are skipped")

	cumulative := findPackage(t, packages, "2026-12 Kumulatives Update für Windows 11 Version 25H2 für x64-basierte Systeme (KB5072033)")
	assert.Equal(t, "KB5072033", cumulative.Available)
	assert.True(t, cumulative.Security)
	assert.Empty(t, cumulative.Current)

	dotnet := findPackage(t, packages, "2026-11 .NET 9.0.11 Update for x64 Client (KB5068861)")
	assert.Equal(t, "KB5068861", dotnet.Available)
	assert.False(t, dotnet.Security)

	assert.Equal(t, "KB890830", findPackage(t, packages, "Windows Malicious Software Removal Tool x64 - v5.138 (KB890830)").Available, "KB prefix is not doubled")
	assert.Equal(t, "-", findPackage(t, packages, "Feature update without article").Available)
	assert.EqualValues(t, 1, countSecurity(packages))
}

// TestParseWindowsUpdatesRealOutput uses the output of a German Windows 11 24H2
// system. MsrcSeverity is empty there, so only the category marks security updates.
func TestParseWindowsUpdatesRealOutput(t *testing.T) {
	out := `[{"title":"Windows-Tool zum Entfernen bösartiger Software x64 - v5.148 (KB890830)","kb":"890830","severity":"","cats":["4ea8aeaf-1d28-463e-8179-af9829f81212","28bc880e-0592-4cbf-8f95-c79b17911d5f","f702a48c-919b-45d6-9aef-ca4248d50397","21210d67-50bc-4254-a695-281765e10665"]},{"title":"Update für Windows Security platform - KB5007651 (Version 10.0.29700.1004)","kb":"5007651","severity":"","cats":["e0789628-ce08-4437-be74-2495b842f43b","2d2a68ab-50ca-4d80-b96c-757bc32024c7"]},{"title":"Security Intelligence-Update für Microsoft Defender Antivirus - KB2267602 (Version 1.465.20.0) - Aktueller Kanal (Allgemein)","kb":"2267602","severity":"","cats":["e0789628-ce08-4437-be74-2495b842f43b","8c3fcc84-7410-4a95-8b89-a166a0190486"]},{"title":"2026-12 .NET Framework Sicherheitsupdate (KB5137282)","kb":"5137282","severity":"","cats":["0fa1201d-4330-4fa8-8ae9-b877473b6441"]},{"title":"2026-12 Sicherheitsupdate (KB5134635) (26100.34029)","kb":"5134635","severity":"","cats":["0fa1201d-4330-4fa8-8ae9-b877473b6441"]}]`
	packages, err := parseWindowsUpdates(out)
	require.NoError(t, err)
	require.Len(t, packages, 3, "both Defender updates are in the Definition Updates category")
	assert.EqualValues(t, 2, countSecurity(packages))
	assert.False(t, findPackage(t, packages, "Windows-Tool zum Entfernen bösartiger Software x64 - v5.148 (KB890830)").Security)
	assert.True(t, findPackage(t, packages, "2026-12 Sicherheitsupdate (KB5134635) (26100.34029)").Security)
	assert.Equal(t, "KB5137282", findPackage(t, packages, "2026-12 .NET Framework Sicherheitsupdate (KB5137282)").Available)
}

func TestParseWindowsUpdatesSecurityBySeverityOnly(t *testing.T) {
	packages, err := parseWindowsUpdates(`[{"title":"Update","kb":"1","severity":"Important","cats":null}]`)
	require.NoError(t, err)
	require.Len(t, packages, 1)
	assert.True(t, packages[0].Security)
}

func TestParseWindowsUpdatesEmpty(t *testing.T) {
	for _, out := range []string{"", "  \r\n", "[]", "[\r\n\r\n]", "\ufeff[]"} {
		packages, err := parseWindowsUpdates(out)
		require.NoError(t, err, "%q", out)
		assert.Empty(t, packages, "%q", out)
	}
}

func TestParseWindowsUpdatesInvalid(t *testing.T) {
	_, err := parseWindowsUpdates("Exception calling Search")
	assert.Error(t, err)
}

func TestNewPackageUpdatesManagerWindows(t *testing.T) {
	if runningInContainer() {
		t.Skip("package update checks are off in containers")
	}
	pm := newPackageUpdatesManagerFor("windows", t.TempDir())
	require.NotNil(t, pm)
	assert.Equal(t, "windows update", pm.name)
	assert.Equal(t, defaultWindowsUpdatesInterval, pm.interval)

	t.Setenv("PACKAGE_UPDATES_INTERVAL", "90m")
	pm = newPackageUpdatesManagerFor("windows", t.TempDir())
	require.NotNil(t, pm)
	assert.Equal(t, 90*time.Minute, pm.interval)

	t.Setenv("PACKAGE_UPDATES_INTERVAL", "0")
	assert.Nil(t, newPackageUpdatesManagerFor("windows", t.TempDir()))

	assert.Nil(t, newPackageUpdatesManagerFor("darwin", t.TempDir()))
}
