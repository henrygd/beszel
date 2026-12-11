//go:build testing

package pve

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedactConfig(t *testing.T) {
	for name, tc := range map[string]struct{ config, want string }{
		"lxc": {
			`{"hostname":"ct","cores":2,"env":"DB_PASSWORD=secret\u0000API_KEY=secret","lxc":[
				["lxc.environment","A=secret"],["lxc.environment.runtime","B=secret"],["lxc.environment.hooks","C=secret"],
				["lxc.apparmor.profile","unconfined"]]}`,
			`{"hostname":"ct","cores":2,"lxc":[["lxc.apparmor.profile","unconfined"]]}`,
		},
		"qemu":                        {`{"name":"vm","memory":"2048","args":"-vnc :1,password=secret"}`, `{"name":"vm","memory":"2048"}`},
		"top-level lxc options":       {`{"cores":1,"lxc.environment.runtime":"A=secret"}`, `{"cores":1}`},
		"only environment entries":    {`{"cores":1,"lxc":[["lxc.environment","A=secret"]]}`, `{"cores":1}`},
		"unknown lxc format":          {`{"cores":1,"lxc":{"lxc.environment":"A=secret"}}`, `{"cores":1}`},
		"unknown lxc entry format":    {`{"cores":1,"lxc":[["lxc.environment = A=secret"]]}`, `{"cores":1}`},
		"nothing to remove":           {`{"cores":2,"description":"env notes"}`, `{"cores":2,"description":"env notes"}`},
		"large numbers are unchanged": {`{"n":12345678901234567890}`, `{"n":12345678901234567890}`},
		"null":                        {`null`, `null`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := RedactConfig(json.RawMessage(tc.config))
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
			assert.NotContains(t, string(got), "secret")
			if name == "large numbers are unchanged" {
				// JSONEq compares numbers as floats
				assert.Equal(t, tc.want, string(got))
			}
		})
	}

	for _, config := range []string{``, `[]`, `"env"`} {
		got, err := RedactConfig(json.RawMessage(config))
		assert.Error(t, err, config)
		assert.Nil(t, got, config)
	}
}
