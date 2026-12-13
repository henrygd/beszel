//go:build testing

package systems

import (
	"encoding/json"
	"testing"

	"github.com/henrygd/beszel/internal/entities/proxmox"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMarshalRealtimeDataProxmox(t *testing.T) {
	data := &system.CombinedData{
		Info: system.Info{Proxmox: []uint16{2, 1}},
		Proxmox: []*proxmox.Guest{
			{VMID: 100, Name: "web", Status: "running", Cpu: 10, Mem: 1 << 20, NetIO: [2]uint64{1, 2}, DiskIO: [2]uint64{3, 4}, MaxMem: 99},
			{VMID: 101, Name: "off", Status: "stopped"},
		},
	}
	b, err := marshalRealtimeData(data)
	require.NoError(t, err)

	var payload struct {
		Info struct {
			Proxmox []uint16 `json:"pve"`
		} `json:"info"`
		Pve      []map[string]any `json:"pve"`
		Monitors any              `json:"Monitors"`
	}
	require.NoError(t, json.Unmarshal(b, &payload))
	assert.Equal(t, []uint16{2, 1}, payload.Info.Proxmox)
	require.Len(t, payload.Pve, 1, "only running guests")
	assert.Equal(t, map[string]any{"i": 100.0, "n": "web", "c": 10.0, "m": 1.0, "b": []any{1.0, 2.0}, "d": []any{3.0, 4.0}}, payload.Pve[0])
	assert.Nil(t, payload.Monitors)

	// without guests the field is omitted
	b, err = marshalRealtimeData(&system.CombinedData{})
	require.NoError(t, err)
	assert.NotContains(t, string(b), `"pve":[`)
}
