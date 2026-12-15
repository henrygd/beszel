package common

var (
	// Allowed ssh key exchanges, in order of preference. The hybrid
	// post-quantum ML-KEM-768 + X25519 exchange comes first; curve25519 stays
	// as the fallback for peers that don't support it.
	DefaultKeyExchanges = []string{"mlkem768x25519-sha256", "curve25519-sha256"}
	// Allowed ssh macs
	DefaultMACs = []string{"hmac-sha2-256-etm@openssh.com"}
	// Allowed ssh ciphers
	DefaultCiphers = []string{"chacha20-poly1305@openssh.com"}
)
