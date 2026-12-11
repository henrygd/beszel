//go:build !linux

package agent

import (
	"context"
	"errors"
)

// openTimerBus is not supported off Linux: there is no systemd.
var openTimerBus = func(context.Context) (timerBus, error) {
	return nil, errors.ErrUnsupported
}

// timerClock is not needed off Linux.
func timerClock() (realtimeUSec, monotonicUSec uint64, ok bool) {
	return 0, 0, false
}
