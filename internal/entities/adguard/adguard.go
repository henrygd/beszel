// Package adguard is the AdGuard Home sample exchanged by the agent and the hub.
package adguard

// Sample is one poll of AdGuard Home. Counts are deltas since the previous
// baseline, except when a stats window reset produced no delta.
type Sample struct {
	ID                  string      `json:"id" cbor:"0,keyasint"`
	Queries             uint64      `json:"q" cbor:"1,keyasint"`
	BlockedFiltering    uint64      `json:"bf" cbor:"2,keyasint"`
	BlockedSafeBrowsing uint64      `json:"bs" cbor:"3,keyasint"`
	BlockedParental     uint64      `json:"bp" cbor:"4,keyasint"`
	UpstreamMs          float64     `json:"ums" cbor:"5,keyasint"`
	UpstreamCount       uint64      `json:"uc" cbor:"6,keyasint"`
	ProtectionEnabled   bool        `json:"pe" cbor:"7,keyasint"`
	OffMinutes          uint16      `json:"off,omitempty" cbor:"8,keyasint,omitempty"`
	Clients             []Client    `json:"cl,omitempty" cbor:"9,keyasint,omitempty"`
	Domains             []NameCount `json:"dm,omitempty" cbor:"10,keyasint,omitempty"`
	BlockedDomains      []NameCount `json:"bd,omitempty" cbor:"11,keyasint,omitempty"`
}

// Client is one IP in a top list. Hostname is a label, not part of the key.
type Client struct {
	IP       string `json:"ip" cbor:"0,keyasint"`
	Hostname string `json:"hn,omitempty" cbor:"1,keyasint,omitempty"`
	Queries  uint64 `json:"q" cbor:"2,keyasint"`
}

// NameCount is a domain and how many times it was queried or blocked.
type NameCount struct {
	Name  string `json:"n" cbor:"0,keyasint"`
	Count uint64 `json:"c" cbor:"1,keyasint"`
}

// Blocked is the sum of the three block categories.
func (s Sample) Blocked() uint64 {
	return s.BlockedFiltering + s.BlockedSafeBrowsing + s.BlockedParental
}

// Share is part/total, or false when total is zero.
func Share(part, total uint64) (float64, bool) {
	if total == 0 {
		return 0, false
	}
	return float64(part) / float64(total), true
}

// UpstreamAverageMs is the mean upstream time, or false when no forwarded query was counted.
func UpstreamAverageMs(ms float64, count uint64) (float64, bool) {
	if count == 0 {
		return 0, false
	}
	return ms / float64(count), true
}

const topLimit = 20

// SumSamples adds count fields and merges tops. Clients merge by IP.
// ProtectionEnabled on the result is false when any input had it false.
// OffMinutes is the sum of the inputs.
func SumSamples(samples []Sample) Sample {
	var out Sample
	out.ProtectionEnabled = true
	clients := map[string]*Client{}
	domains := map[string]uint64{}
	blocked := map[string]uint64{}
	var clientOrder []string
	for _, s := range samples {
		out.Queries += s.Queries
		out.BlockedFiltering += s.BlockedFiltering
		out.BlockedSafeBrowsing += s.BlockedSafeBrowsing
		out.BlockedParental += s.BlockedParental
		out.UpstreamMs += s.UpstreamMs
		out.UpstreamCount += s.UpstreamCount
		out.OffMinutes += s.OffMinutes
		if !s.ProtectionEnabled {
			out.ProtectionEnabled = false
		}
		for _, c := range s.Clients {
			if c.IP == "" {
				continue
			}
			got, ok := clients[c.IP]
			if !ok {
				copied := c
				clients[c.IP] = &copied
				clientOrder = append(clientOrder, c.IP)
				continue
			}
			got.Queries += c.Queries
			if c.Hostname != "" {
				got.Hostname = c.Hostname
			}
		}
		for _, d := range s.Domains {
			domains[d.Name] += d.Count
		}
		for _, d := range s.BlockedDomains {
			blocked[d.Name] += d.Count
		}
	}
	out.Clients = make([]Client, 0, len(clientOrder))
	for _, ip := range clientOrder {
		out.Clients = append(out.Clients, *clients[ip])
	}
	out.Clients = topClients(out.Clients)
	out.Domains = topNames(domains)
	out.BlockedDomains = topNames(blocked)
	return out
}

func topClients(in []Client) []Client {
	if len(in) <= 1 {
		return in
	}
	sortClients(in)
	if len(in) > topLimit {
		return in[:topLimit]
	}
	return in
}

func topNames(counts map[string]uint64) []NameCount {
	out := make([]NameCount, 0, len(counts))
	for name, count := range counts {
		if name == "" || count == 0 {
			continue
		}
		out = append(out, NameCount{Name: name, Count: count})
	}
	sortNames(out)
	if len(out) > topLimit {
		return out[:topLimit]
	}
	return out
}

func sortClients(in []Client) {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0 && (in[j].Queries > in[j-1].Queries || (in[j].Queries == in[j-1].Queries && in[j].IP < in[j-1].IP)); j-- {
			in[j], in[j-1] = in[j-1], in[j]
		}
	}
}

func sortNames(in []NameCount) {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0 && (in[j].Count > in[j-1].Count || (in[j].Count == in[j-1].Count && in[j].Name < in[j-1].Name)); j-- {
			in[j], in[j-1] = in[j-1], in[j]
		}
	}
}
