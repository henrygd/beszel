package pve

import (
	"encoding/json"
	"strings"
)

// lxcEnvironment is the prefix of the raw LXC options that set environment
// variables: lxc.environment, lxc.environment.runtime and lxc.environment.hooks.
const lxcEnvironment = "lxc.environment"

// RedactConfig removes options that often contain credentials from a guest's
// /config response: environment variables and custom QEMU arguments. Proxmox
// hides env from tokens without VM.Config.Options, but others can read it.
func RedactConfig(config json.RawMessage) (json.RawMessage, error) {
	var options map[string]json.RawMessage
	if err := json.Unmarshal(config, &options); err != nil {
		return nil, err
	}
	for key := range options {
		if key == "env" || key == "args" || strings.HasPrefix(key, lxcEnvironment) {
			delete(options, key)
		}
	}
	if raw, ok := options["lxc"]; ok {
		if entries := redactLXCEntries(raw); len(entries) > 0 {
			redacted, err := json.Marshal(entries)
			if err != nil {
				return nil, err
			}
			options["lxc"] = redacted
		} else {
			delete(options, "lxc")
		}
	}
	return json.Marshal(options)
}

// redactLXCEntries removes environment variables from a list of raw LXC options
// ([[key, value], ...]). It returns nil if the list isn't in that format.
func redactLXCEntries(raw json.RawMessage) [][]string {
	var entries [][]string
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil
	}
	kept := make([][]string, 0, len(entries))
	for _, entry := range entries {
		if len(entry) == 2 && !strings.HasPrefix(strings.TrimSpace(entry[0]), lxcEnvironment) {
			kept = append(kept, entry)
		}
	}
	return kept
}
