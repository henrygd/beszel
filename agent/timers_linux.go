//go:build linux

package agent

import (
	"context"

	"github.com/coreos/go-systemd/v22/dbus"
	"golang.org/x/sys/unix"
)

// openTimerBus opens a new connection to systemd on the system bus.
// A variable so tests can use a fake bus.
var openTimerBus = func(ctx context.Context) (timerBus, error) {
	conn, err := dbus.NewSystemConnectionContext(ctx)
	if err != nil {
		return nil, err
	}
	return &dbusTimerBus{conn: conn}, nil
}

// dbusTimerBus reads timers through go-systemd.
type dbusTimerBus struct {
	conn *dbus.Conn
}

func (b *dbusTimerBus) ListTimers(ctx context.Context) ([]timerUnitStatus, error) {
	units, err := b.conn.ListUnitsByPatternsContext(ctx, nil, []string{"*.timer"})
	if err != nil {
		return nil, err
	}
	timers := make([]timerUnitStatus, 0, len(units))
	for _, unit := range units {
		timers = append(timers, timerUnitStatus{Name: unit.Name, Description: unit.Description, ActiveState: unit.ActiveState})
	}
	return timers, nil
}

func (b *dbusTimerBus) Property(ctx context.Context, unit, iface, name string) (any, error) {
	prop, err := b.conn.GetUnitTypePropertyContext(ctx, unit, iface, name)
	if err != nil {
		return nil, err
	}
	return prop.Value.Value(), nil
}

func (b *dbusTimerBus) Close() {
	b.conn.Close()
}

// timerClock reads CLOCK_REALTIME and CLOCK_MONOTONIC, the clocks systemd
// uses for NextElapseUSecRealtime and NextElapseUSecMonotonic.
func timerClock() (realtimeUSec, monotonicUSec uint64, ok bool) {
	var realtime, monotonic unix.Timespec
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &monotonic) != nil {
		return 0, 0, false
	}
	if unix.ClockGettime(unix.CLOCK_REALTIME, &realtime) != nil {
		return 0, 0, false
	}
	if realtime.Sec < 0 || monotonic.Sec < 0 {
		return 0, 0, false
	}
	return uint64(realtime.Nano() / 1000), uint64(monotonic.Nano() / 1000), true
}
