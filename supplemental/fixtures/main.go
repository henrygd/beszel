//go:build fixtures

// Command fixtures prints sample answers of the agent's SSH server, one per
// line as "name hex", for the tests of callers that decode them. Every answer
// is built from the agent's own types and encoded by the agent's own SSH
// response code; the content is invented.
//
//	go run -tags fixtures ./supplemental/fixtures/
package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"time"

	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/agent"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"
)

// at returns a fixed time of 2026-12-01 (UTC) as Unix milliseconds.
func at(hour, minute int) int64 {
	return time.Date(2026, time.December, 1, hour, minute, 0, 0, time.UTC).UnixMilli()
}

func cronAnswer() common.CronAnswer {
	return common.CronAnswer{
		Entries: []common.CronEntry{
			{Source: "/etc/crontab", Command: "SHELL=/bin/sh", Line: 7, Env: true},
			{Source: "/etc/crontab", User: "root", Schedule: "17 * * * *", Command: "cd / && run-parts --report /etc/cron.hourly", Line: 12},
			{Source: "/etc/cron.d/example-backup", Command: "BACKUP_TOKEN=<hidden>", Line: 2, Env: true},
			{Source: "/etc/cron.d/example-backup", User: "backup", Schedule: "30 2 * * *", Command: "/usr/local/bin/example-backup --quiet", Line: 3},
			{Source: "/var/spool/cron/crontabs/alice", User: "alice", Schedule: "*/15 * * * *", Command: "/home/alice/bin/sync-notes", Line: 4},
			{Source: "/var/spool/cron/crontabs/alice", User: "alice", Schedule: "0 9 * * 1-5", Command: "/home/alice/bin/weekly-report", Line: 5, Disabled: true},
			{Source: "/etc/cron.daily", User: "root", Schedule: "@daily", Command: "/etc/cron.daily/logrotate"},
			{Source: "/etc/cron.daily", User: "root", Schedule: "@daily", Command: "/etc/cron.daily/old-cleanup.sh", Disabled: true},
		},
		Unreadable: []string{"/etc/cron.d/example-link"},
		Truncated:  false,
	}
}

func cronEmpty() common.CronAnswer {
	return common.CronAnswer{Entries: []common.CronEntry{}, Unreadable: []string{}}
}

func timersAnswer() common.TimersAnswer {
	return common.TimersAnswer{
		Timers: []common.Timer{
			{Name: "example-backup.timer", Activates: "example-backup.service", Next: at(2, 30) + 24*3600*1000, Last: at(2, 30), Result: "success", State: "active", Description: "Nightly example backup"},
			{Name: "example-cleanup.timer", Activates: "example-cleanup.service", Next: at(23, 0), Last: 0, Result: "success", State: "active", Description: "Weekly cleanup of old files"},
			{Name: "example-report.timer", Activates: "example-report.service", Next: at(18, 0), Last: at(6, 0), Result: "exit-code", State: "active", Description: "Daily example report"},
		},
	}
}

func getDataServices() *system.CombinedData {
	return &system.CombinedData{
		Stats: system.Stats{Cpu: 3.5, MemPct: 41.2, DiskTotal: 100, DiskUsed: 37},
		Info: system.Info{
			Uptime:         86400,
			Cpu:            3.5,
			MemPct:         41.2,
			DiskPct:        37,
			AgentVersion:   beszel.Version,
			LoadAvg:        [3]float64{0.12, 0.2, 0.18},
			ConnectionType: system.ConnectionTypeSSH,
			Services:       []uint16{3, 1},
		},
		SystemdServices: []*systemd.Service{
			{Name: "example-web", State: systemd.StatusActive, Sub: systemd.SubStateRunning, Cpu: 1.5, CpuPeak: 4.25, Mem: 52428800, MemPeak: 73400320},
			{Name: "example-backup", State: systemd.StatusInactive, Sub: systemd.SubStateDead},
			{Name: "example-report", State: systemd.StatusFailed, Sub: systemd.SubStateFailed},
		},
		SystemdServicesUpdated: true,
	}
}

// serviceDetail is an answer to request 5 for example-web.service. Its keys
// are systemd unit properties; the agent encodes this map without sorting,
// so the key order of the bytes changes from one run to the next.
func serviceDetail() systemd.ServiceDetails {
	return systemd.ServiceDetails{
		"Id":                   "example-web.service",
		"Description":          "Example web server",
		"LoadState":            "loaded",
		"ActiveState":          "active",
		"SubState":             "running",
		"UnitFileState":        "enabled",
		"FragmentPath":         "/etc/systemd/system/example-web.service",
		"ActiveEnterTimestamp": uint64(at(8, 0) * 1000),
		"Wants":                []string{"network-online.target"},
		"After":                []string{"network-online.target", "basic.target"},
		"MainPID":              uint32(1234),
		"MemoryCurrent":        uint64(52428800),
		"MemoryLimit":          nil,
		"NRestarts":            uint32(0),
		"Result":               "success",
	}
}

func serviceLogs() string {
	return "2026-12-01T08:00:00+00:00 example-host systemd[1]: Started example-web.service - Example web server.\n" +
		"2026-12-01T08:00:01+00:00 example-host example-web[1234]: listening on port 8080\n" +
		"2026-12-01T09:15:42+00:00 example-host example-web[1234]: GET /health 200\n"
}

func main() {
	// Request 101 answers its error when cron is turned off by setting.
	if err := os.Setenv("INFRARR_AGENT_SKIP_CRON", "true"); err != nil {
		fail("error-101", err)
	}

	answers := []struct {
		name string
		data any
	}{
		{"cron-answer", cronAnswer()},
		{"cron-empty", cronEmpty()},
		{"timers-answer", timersAnswer()},
		{"getdata-services", getDataServices()},
		{"service-detail", serviceDetail()},
		{"service-logs", serviceLogs()},
	}
	for _, a := range answers {
		b, err := agent.FixtureAnswer(a.data)
		if err != nil {
			fail(a.name, err)
		}
		fmt.Println(a.name, hex.EncodeToString(b))
	}

	b, err := agent.FixtureRequest(common.GetCronJobs, nil)
	if err != nil {
		fail("error-101", err)
	}
	fmt.Println("error-101", hex.EncodeToString(b))
}

func fail(name string, err error) {
	fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
	os.Exit(1)
}
