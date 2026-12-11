//go:build testing

package pve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testToken = "beszel@pve!monitor=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(Config{URL: server.URL, Token: testToken, InsecureTLS: true})
	require.NoError(t, err)
	return client
}

func TestNormalizeURL(t *testing.T) {
	tests := []struct {
		in, want string
		wantErr  bool
	}{
		{"", "https://localhost:8006/api2/json", false},
		{"https://10.0.0.2:8006", "https://10.0.0.2:8006/api2/json", false},
		{"https://10.0.0.2:8006/", "https://10.0.0.2:8006/api2/json", false},
		{"https://10.0.0.2:8006/api2/json", "https://10.0.0.2:8006/api2/json", false},
		{"https://10.0.0.2:8006/api2/json/", "https://10.0.0.2:8006/api2/json", false},
		{"pve.lan:8006", "https://pve.lan:8006/api2/json", false},
		{"https://proxy.lan/pve", "https://proxy.lan/pve/api2/json", false},
		{"  http://pve:8006  ", "http://pve:8006/api2/json", false},
		{"ftp://pve:8006", "", true},
		{"https://", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := NormalizeURL(tt.in)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNewClientToken(t *testing.T) {
	valid := []string{
		testToken,
		"PVEAPIToken=" + testToken,
		"  root@pam!beszel=secret  ",
		"user.name@my-realm!tok_1.a-b=secret",
	}
	for _, token := range valid {
		_, err := NewClient(Config{Token: token})
		assert.NoError(t, err, token)
	}
	invalid := []string{
		"",
		"root@pam",
		"root@pam!beszel",
		"root@pam!beszel=",
		"root!beszel=secret",
		"root@pam!1bad=secret",
		"root@pam=secret",
	}
	for _, token := range invalid {
		_, err := NewClient(Config{Token: token})
		assert.Error(t, err, token)
	}
}

func TestResources(t *testing.T) {
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api2/json/cluster/resources", r.URL.Path)
		assert.Equal(t, "PVEAPIToken="+testToken, r.Header.Get("Authorization"))
		w.Write([]byte(`{"data":[
			{"id":"qemu/100","type":"qemu","node":"pve","status":"running","name":"vm","vmid":100,"template":0,
			 "cpu":0.25,"maxcpu":4,"mem":1073741824,"maxmem":4294967296,"disk":0,"maxdisk":34359738368,
			 "netin":1000,"netout":2000,"diskread":3000,"diskwrite":4000,"uptime":3600,"tags":"a;b","hastate":"started"},
			{"id":"lxc/101","type":"lxc","node":"pve","status":"stopped","name":"ct","vmid":"101","template":"",
			 "cpu":"0.5","maxcpu":"1.5","mem":null,"netin":-1},
			{"id":"node/pve","type":"node","node":"pve","status":"online","maxcpu":16,"cpu":0.1},
			{"id":"storage/pve/local","type":"storage","node":"pve","status":"available"}
		]}`))
	})

	resources, err := client.Resources(context.Background())
	require.NoError(t, err)
	require.Len(t, resources, 4)

	vm := resources[0]
	assert.True(t, vm.IsGuest())
	assert.Equal(t, FlexUint(100), vm.VMID)
	assert.Equal(t, FlexFloat(0.25), vm.CPU)
	assert.Equal(t, FlexFloat(4), vm.MaxCPU)
	assert.Equal(t, FlexUint(1073741824), vm.Mem)
	assert.Equal(t, FlexUint(2000), vm.NetOut)
	assert.Equal(t, FlexUint(4000), vm.DiskWrite)
	assert.Equal(t, "a;b", vm.Tags)
	assert.Equal(t, "started", vm.HAState)

	ct := resources[1]
	assert.True(t, ct.IsGuest())
	assert.Equal(t, FlexUint(101), ct.VMID, "string vmid")
	assert.Equal(t, FlexUint(0), ct.Template, "empty string template")
	assert.Equal(t, FlexFloat(0.5), ct.CPU, "string cpu")
	assert.Equal(t, FlexFloat(1.5), ct.MaxCPU, "fractional cpulimit")
	assert.Equal(t, FlexUint(0), ct.Mem, "null")
	assert.Equal(t, FlexUint(0), ct.NetIn, "negative")

	assert.False(t, resources[2].IsGuest())
	assert.Equal(t, FlexFloat(16), resources[2].MaxCPU)
	assert.False(t, resources[3].IsGuest())
}

func TestFlexNumbers(t *testing.T) {
	var v struct {
		A FlexUint  `json:"a"`
		B FlexUint  `json:"b"`
		C FlexFloat `json:"c"`
		D FlexFloat `json:"d"`
		E FlexUint  `json:"e"`
	}
	require.NoError(t, json.Unmarshal([]byte(`{"a":"18446744073709551615","b":1.9e3,"c":"bogus","d":true,"e":{}}`), &v))
	assert.Equal(t, FlexUint(18446744073709551615), v.A)
	assert.Equal(t, FlexUint(1900), v.B)
	assert.Zero(t, v.C)
	assert.Zero(t, v.D)
	assert.Zero(t, v.E)
}

func TestAPIErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantMsg string
		notMsg  string
	}{
		{"unauthorized", http.StatusUnauthorized, ``, "check PROXMOX_TOKEN", "PVEAuditor"},
		{"audit privilege missing", http.StatusForbidden, `{"data":null,"message":"Permission check failed (/, Sys.Audit)\n"}`,
			"Permission check failed (/, Sys.Audit) (the token needs the PVEAuditor role on /)", "PROXMOX_TOKEN"},
		{"other privilege missing", http.StatusForbidden, `{"data":null,"message":"Permission check failed (/vms/102, VM.Config.Options)\n"}`,
			"Permission check failed (/vms/102, VM.Config.Options)", "PVEAuditor"},
		{"server error", http.StatusInternalServerError, `not json`, "500", "PVEAuditor"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				w.Write([]byte(tt.body))
			})
			_, err := client.Resources(context.Background())
			require.Error(t, err)
			assert.True(t, IsStatus(err, tt.status))
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.NotContains(t, err.Error(), tt.notMsg)
		})
	}
}

func TestLocalNode(t *testing.T) {
	t.Run("cluster", func(t *testing.T) {
		client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/api2/json/cluster/status", r.URL.Path)
			w.Write([]byte(`{"data":[
				{"type":"cluster","name":"lab","quorate":1},
				{"type":"node","name":"pve1","local":0},
				{"type":"node","name":"pve2","local":1}
			]}`))
		})
		node, err := client.LocalNode(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "pve2", node)
	})
	t.Run("no local entry", func(t *testing.T) {
		client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"data":[{"type":"node","name":"pve1","local":0}]}`))
		})
		_, err := client.LocalNode(context.Background())
		assert.ErrorIs(t, err, ErrNoLocalNode)
	})
}

func TestGuestStatusAndConfig(t *testing.T) {
	var paths []string
	client := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/api2/json/nodes/pve/lxc/101/status/current":
			w.Write([]byte(`{"data":{"status":"running","cpus":2}}`))
		case "/api2/json/nodes/pve/lxc/101/config":
			w.Write([]byte(`{"data":{"hostname":"ct","cores":2}}`))
		default:
			w.WriteHeader(http.StatusNotImplemented)
		}
	})
	status, err := client.GuestStatus(context.Background(), "pve", "lxc", 101)
	require.NoError(t, err)
	assert.JSONEq(t, `{"status":"running","cpus":2}`, string(status))
	config, err := client.GuestConfig(context.Background(), "pve", "lxc", 101)
	require.NoError(t, err)
	assert.JSONEq(t, `{"hostname":"ct","cores":2}`, string(config))
	assert.Len(t, paths, 2)

	_, err = client.GuestStatus(context.Background(), "pve", "storage", 101)
	assert.Error(t, err)
	_, err = client.GuestConfig(context.Background(), "pve", "storage", 101)
	assert.Error(t, err)
}

func TestVMDiskSize(t *testing.T) {
	size, complete, err := VMDiskSize(json.RawMessage(`{
		"scsi0":"local-lvm:vm-100-disk-0,iothread=1,size=32G",
		"virtio1":"/dev/disk/by-id/ata-disk,size=1953514584K",
		"sata0":"local:iso/boot.iso,media=disk,size=96M",
		"ide2":"none,media=cdrom",
		"ide0":"cdrom,media=cdrom",
		"scsi2":"nfs:100/vm-100-disk-1.qcow2,size=1.5G",
		"scsi3":"local-lvm:vm-100-disk-2,size=4096",
		"efidisk0":"local-lvm:vm-100-disk-3,size=4M",
		"tpmstate0":"local-lvm:vm-100-disk-4,size=4M",
		"unused0":"local-lvm:vm-100-disk-5",
		"sockets":1
	}`))
	require.NoError(t, err)
	assert.Equal(t, uint64(32<<30+1953514584<<10+3<<29+4096), size)
	assert.True(t, complete)

	size, complete, err = VMDiskSize(json.RawMessage(`{"scsi0":"/dev/disk/by-id/ata-disk,discard=on","scsi1":"local-lvm:vm-100-disk-0,size=32G"}`))
	require.NoError(t, err)
	assert.Equal(t, uint64(32<<30), size)
	assert.False(t, complete, "a disk has no size")

	_, _, err = VMDiskSize(json.RawMessage(`[]`))
	assert.Error(t, err)

	for in, want := range map[string]uint64{"": 0, "10": 10, "2k": 2048, "1T": 1 << 40, "x": 0, "-1G": 0} {
		assert.Equal(t, want, parseDiskSize(in), in)
	}
}
