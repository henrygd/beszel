package battery

import (
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"howett.net/plist"
)

func TestPrimarySelection(t *testing.T) {
	tests := []struct {
		name string
		bats []Battery
		want string
	}{
		{"largest reported capacity", []Battery{{Name: "Small", FullChargeCapacity: 20, HasFullChargeCapacity: true, System: true}, {Name: "Large", FullChargeCapacity: 80, HasFullChargeCapacity: true}}, "Large"},
		{"reported ranks over missing", []Battery{{Name: "Unknown", System: true}, {Name: "Known", FullChargeCapacity: 1, HasFullChargeCapacity: true}}, "Known"},
		{"system wins capacity tie", []Battery{{Name: "Peripheral", FullChargeCapacity: 50, HasFullChargeCapacity: true}, {Name: "System", FullChargeCapacity: 50, HasFullChargeCapacity: true, System: true}}, "System"},
		{"name resolves final tie", []Battery{{Name: "Zed"}, {Name: "Alpha"}}, "Alpha"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Primary(tt.bats)
			require.True(t, ok)
			assert.Equal(t, tt.want, got.Name)
		})
	}
	_, ok := Primary(nil)
	assert.False(t, ok)
}

func TestNormalizeBatteriesFallbackNames(t *testing.T) {
	bats := normalizeBatteries([]Battery{{}, {}, {Name: "Mouse"}, {Name: "Mouse"}})
	assert.Equal(t, []string{"Battery 1", "Battery 2", "Mouse", "Mouse (2)"}, []string{bats[0].Name, bats[1].Name, bats[2].Name, bats[3].Name})
}

func TestNormalizeBatteriesStripsInvalidUTF8(t *testing.T) {
	// Firmware occasionally reports names that are not valid UTF-8 (a ThinkPad
	// reporting "LNV-5B11K63024@\xd0" in model_name is a real example).
	bats := normalizeBatteries([]Battery{{Name: "LNV-5B11K63024@\xd0"}, {Name: "\xff\xfe"}})
	assert.Equal(t, "LNV-5B11K63024@", bats[0].Name)
	// A name made up entirely of invalid bytes falls back to the generic name.
	assert.Equal(t, "Battery 2", bats[1].Name)
	for _, b := range bats {
		assert.True(t, utf8.ValidString(b.Name))
	}
}

func TestSanitizeXML(t *testing.T) {
	valid := []byte("<a>\ttext é ✓\r\n</a>")
	assert.Equal(t, valid, sanitizeXML(valid))

	// C0 controls other than tab, LF and CR are not valid XML 1.0 chars.
	assert.Equal(t, []byte("ab"), sanitizeXML([]byte{'a', 0x00, 0x07, 0x0B, 0x1F, 'b'}))
	assert.Equal(t, []byte("\t\r\n"), sanitizeXML([]byte{'\t', '\r', '\n'}))

	// Invalid UTF-8 sequences are dropped; valid multi-byte runes survive.
	assert.Equal(t, []byte("xéy"), sanitizeXML([]byte{'x', 0xFF, 0xC3, 0xA9, 0xD0, 'y'}))

	// U+FFFE (EF BF BE) and U+FFFF (EF BF BF) are excluded by the XML 1.0
	// Char production even though they are valid UTF-8.
	assert.Equal(t, []byte("-"), sanitizeXML([]byte{0x2D, 0xEF, 0xBF, 0xBE, 0xEF, 0xBF, 0xBF}))
}

// A charger reporting a SerialString with invalid XML bytes must not sink the
// whole ioreg plist decode (https://github.com/henrygd/beszel/issues/3016).
func TestSanitizeXMLPlistWithBadSerial(t *testing.T) {
	doc := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<array>
	<dict>
		<key>AdapterDetails</key>
		<dict>
			<key>SerialString</key>
			<string>PD` + "\x07\x00\xff" + `Adapter</string>
		</dict>
		<key>CurrentCapacity</key>
		<integer>83</integer>
		<key>ExternalConnected</key>
		<true/>
		<key>MaxCapacity</key>
		<integer>100</integer>
	</dict>
</array>
</plist>`)

	var decoded []struct {
		CurrentCapacity   int  `plist:"CurrentCapacity"`
		ExternalConnected bool `plist:"ExternalConnected"`
		MaxCapacity       int  `plist:"MaxCapacity"`
	}
	_, err := plist.Unmarshal(doc, &decoded)
	require.Error(t, err)

	_, err = plist.Unmarshal(sanitizeXML(doc), &decoded)
	require.NoError(t, err)
	require.Len(t, decoded, 1)
	assert.Equal(t, 83, decoded[0].CurrentCapacity)
	assert.Equal(t, 100, decoded[0].MaxCapacity)
	assert.True(t, decoded[0].ExternalConnected)
}
