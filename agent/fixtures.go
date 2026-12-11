//go:build fixtures

package agent

import (
	"bytes"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/common"
)

// This file is built only with the "fixtures" tag, for the program in
// supplemental/fixtures. It gives that program the SSH server's own encoding.

// FixtureAnswer returns the bytes the SSH server writes when a handler
// answers data.
func FixtureAnswer(data any) ([]byte, error) {
	var buf bytes.Buffer
	err := encodeSSHResponse(&buf, data, nil)
	return buf.Bytes(), err
}

// FixtureRequest runs a request through the SSH server's dispatch and the
// real handlers of an agent with no collector, and returns the bytes it
// writes. Only requests that need no collector give a meaningful answer.
func FixtureRequest(action common.WebSocketAction, data any) ([]byte, error) {
	raw, err := cbor.Marshal(data)
	if err != nil {
		return nil, err
	}
	a := &Agent{handlerRegistry: NewHandlerRegistry()}
	var buf bytes.Buffer
	err = a.handleSSHRequest(&buf, &common.HubRequest[cbor.RawMessage]{Action: action, Data: raw})
	return buf.Bytes(), err
}
