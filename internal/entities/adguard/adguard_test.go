package adguard

import "testing"

func TestShareAndUpstreamAverage(t *testing.T) {
	if _, ok := Share(1, 0); ok {
		t.Fatal("zero total should not be a share")
	}
	got, ok := Share(1, 4)
	if !ok || got != 0.25 {
		t.Fatalf("share = %v %v", got, ok)
	}
	if _, ok := UpstreamAverageMs(10, 0); ok {
		t.Fatal("zero count")
	}
	avg, ok := UpstreamAverageMs(10, 4)
	if !ok || avg != 2.5 {
		t.Fatalf("avg = %v", avg)
	}
}

func TestSumSamplesMergesClientsByIP(t *testing.T) {
	sum := SumSamples([]Sample{
		{
			Queries: 4, BlockedFiltering: 1, ProtectionEnabled: true, OffMinutes: 0,
			UpstreamMs: 10, UpstreamCount: 2,
			Clients: []Client{{IP: "10.0.0.2", Hostname: "a", Queries: 3}, {IP: "10.0.0.3", Queries: 1}},
			Domains: []NameCount{{Name: "example.com", Count: 3}},
		},
		{
			Queries: 2, BlockedSafeBrowsing: 1, ProtectionEnabled: false, OffMinutes: 1,
			UpstreamMs: 5, UpstreamCount: 1,
			Clients:        []Client{{IP: "10.0.0.2", Hostname: "renamed", Queries: 2}},
			BlockedDomains: []NameCount{{Name: "bad.test", Count: 1}},
		},
	})
	if sum.Queries != 6 || sum.BlockedFiltering != 1 || sum.BlockedSafeBrowsing != 1 || sum.OffMinutes != 1 || sum.ProtectionEnabled {
		t.Fatalf("totals = %+v", sum)
	}
	if sum.UpstreamCount != 3 || sum.UpstreamMs != 15 {
		t.Fatalf("upstream = %v %v", sum.UpstreamMs, sum.UpstreamCount)
	}
	if len(sum.Clients) != 2 || sum.Clients[0].IP != "10.0.0.2" || sum.Clients[0].Queries != 5 || sum.Clients[0].Hostname != "renamed" {
		t.Fatalf("clients = %+v", sum.Clients)
	}
	if _, ok := UpstreamAverageMs(sum.UpstreamMs, sum.UpstreamCount); !ok {
		t.Fatal("average")
	}
}
