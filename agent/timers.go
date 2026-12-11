package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/henrygd/beszel/internal/common"
)

// Caps of the timers answer. Anything cut sets TimersAnswer.Truncated.
const (
	timersMaxTimers = 300
	timersMaxString = 200
	// timersMaxAttempts bounds the timers read per request, readable or not.
	timersMaxAttempts = 600
)

// timersDeadline bounds a whole GetTimers request: connecting, listing and
// reading every timer's properties.
const timersDeadline = 10 * time.Second

var (
	// errTimersDisabled is answered to GetTimers when SKIP_SYSTEMD=true.
	errTimersDisabled = errors.New("timers disabled by setting")
	// errTimersNoSystemd is answered to GetTimers when systemd was not reached.
	errTimersNoSystemd = errors.New(reasonNoSystemd)
	// errTimersBusy is answered while an earlier read has not returned.
	errTimersBusy = errors.New("timers: previous read still running")
)

// timersRunning is set while a timers worker runs. A worker stuck in a call
// that ignores its context (a D-Bus connect that never answers) holds it, so
// retries cannot pile up goroutines and connections.
var timersRunning atomic.Bool

// timerUnitStatus is what the unit listing tells about one timer unit.
type timerUnitStatus struct {
	Name        string
	Description string
	ActiveState string
}

// timerBus is the small part of systemd's D-Bus API that GetTimers reads.
type timerBus interface {
	// ListTimers lists the loaded units matching *.timer.
	ListTimers(ctx context.Context) ([]timerUnitStatus, error)
	// Property reads one property of a unit on the given interface
	// ("Timer", "Service"...); the value is the plain Go value of the variant.
	Property(ctx context.Context, unit, iface, name string) (any, error)
	Close()
}

// timerClockFunc returns the current wall-clock and monotonic times in
// microseconds, read together, or ok=false when they cannot be read.
type timerClockFunc func() (realtimeUSec, monotonicUSec uint64, ok bool)

// GetTimersHandler answers the machine's systemd timers. It ignores any
// request data and opens one D-Bus connection per request, closed after.
type GetTimersHandler struct{}

func (h *GetTimersHandler) Handle(hctx *HandlerContext) error {
	if settingTrue("SKIP_SYSTEMD") {
		return errTimersDisabled
	}
	if !hctx.Agent.systemdManager.active() {
		return errTimersNoSystemd
	}
	ctx, cancel := context.WithTimeout(context.Background(), timersDeadline)
	defer cancel()
	answer, err := readTimers(ctx, openTimerBus, timerClock)
	if err != nil {
		return err
	}
	return hctx.SendResponse(answer, hctx.RequestID)
}

// readTimers opens a bus, reads the timers and closes the bus. It returns by
// the context's deadline even if a bus call ignores the context; the work
// left behind then ends with its call, and the bus is still closed. Only one
// worker runs at a time: while one has not returned, it answers errTimersBusy.
func readTimers(ctx context.Context, open func(context.Context) (timerBus, error), clock timerClockFunc) (common.TimersAnswer, error) {
	if !timersRunning.CompareAndSwap(false, true) {
		return common.TimersAnswer{}, errTimersBusy
	}
	type result struct {
		answer common.TimersAnswer
		err    error
	}
	done := make(chan result, 1)
	go func() {
		defer timersRunning.Store(false)
		bus, err := open(ctx)
		if err != nil {
			done <- result{err: fmt.Errorf("timers: %w", err)}
			return
		}
		answer, err := collectTimers(ctx, bus, clock)
		// Closed before answering, so the connection is gone once readTimers returns.
		bus.Close()
		done <- result{answer, err}
	}()
	select {
	case r := <-done:
		return r.answer, r.err
	case <-ctx.Done():
		return common.TimersAnswer{}, fmt.Errorf("timers: %w", ctx.Err())
	}
}

// collectTimers lists the timers sorted by name and reads each one's
// properties. A timer whose properties cannot be read is skipped; a context
// error ends the whole read with an error, never with a partial answer.
// Truncated is set when a readable timer is dropped by the cap, when timers
// are left unread after timersMaxAttempts, or when a string was cut.
func collectTimers(ctx context.Context, bus timerBus, clock timerClockFunc) (common.TimersAnswer, error) {
	answer := common.TimersAnswer{Timers: []common.Timer{}}
	units, err := bus.ListTimers(ctx)
	if err != nil {
		return answer, fmt.Errorf("timers: list units: %w", err)
	}
	timers := make([]timerUnitStatus, 0, len(units))
	for _, unit := range units {
		if strings.HasSuffix(unit.Name, ".timer") {
			timers = append(timers, unit)
		}
	}
	sort.Slice(timers, func(i, j int) bool { return timers[i].Name < timers[j].Name })

	attempted := 0
	for _, unit := range timers {
		if err := ctx.Err(); err != nil {
			return common.TimersAnswer{}, fmt.Errorf("timers: %w", err)
		}
		if attempted == timersMaxAttempts {
			answer.Truncated = true
			break
		}
		attempted++
		timer, ok := readTimer(ctx, bus, unit, clock)
		if !ok {
			continue
		}
		if len(answer.Timers) == timersMaxTimers {
			answer.Truncated = true
			break
		}
		answer.Timers = append(answer.Timers, timer.Timer)
		answer.Truncated = answer.Truncated || timer.cut
	}
	if err := ctx.Err(); err != nil {
		return common.TimersAnswer{}, fmt.Errorf("timers: %w", err)
	}
	return answer, nil
}

// readTimerResult is one timer and whether a string cap cut a field.
type readTimerResult struct {
	common.Timer
	cut bool
}

// readTimer reads one timer's properties; ok is false when a Timer property
// cannot be read or has an unexpected type. The activated unit's Result is
// read only for a service, and left empty when it cannot be read.
func readTimer(ctx context.Context, bus timerBus, unit timerUnitStatus, clock timerClockFunc) (readTimerResult, bool) {
	nextRealtime, err := timerUint64(ctx, bus, unit.Name, "NextElapseUSecRealtime")
	if err != nil {
		return readTimerResult{}, false
	}
	last, err := timerUint64(ctx, bus, unit.Name, "LastTriggerUSec")
	if err != nil {
		return readTimerResult{}, false
	}
	value, err := bus.Property(ctx, unit.Name, "Timer", "Unit")
	if err != nil {
		return readTimerResult{}, false
	}
	activates, ok := value.(string)
	if !ok {
		return readTimerResult{}, false
	}

	next := timerUSecToMs(nextRealtime)
	if next == 0 {
		// Monotonic timers (OnBootSec=, OnUnitActiveSec=...) only have a
		// monotonic next elapse. Missing or unreadable, it means "none".
		if monotonic, err := timerUint64(ctx, bus, unit.Name, "NextElapseUSecMonotonic"); err == nil {
			next = timerMonotonicToMs(monotonic, clock)
		}
	}

	var result string
	if strings.HasSuffix(activates, ".service") {
		if value, err := bus.Property(ctx, activates, "Service", "Result"); err == nil {
			result, _ = value.(string)
		}
	}

	var r readTimerResult
	clean := func(s string) string {
		cleaned, cut := cronClean(s, timersMaxString)
		r.cut = r.cut || cut
		return cleaned
	}
	r.Timer = common.Timer{
		Name:        clean(unit.Name),
		Activates:   clean(activates),
		Next:        next,
		Last:        timerUSecToMs(last),
		Result:      clean(result),
		State:       clean(unit.ActiveState),
		Description: clean(unit.Description),
	}
	return r, true
}

// timerUint64 reads a uint64 property of the Timer interface.
func timerUint64(ctx context.Context, bus timerBus, unit, name string) (uint64, error) {
	value, err := bus.Property(ctx, unit, "Timer", name)
	if err != nil {
		return 0, err
	}
	v, ok := value.(uint64)
	if !ok {
		return 0, fmt.Errorf("%s of %s: unexpected type %T", name, unit, value)
	}
	return v, nil
}

// timerUSecToMs converts a systemd wall-clock time in microseconds to Unix
// milliseconds. systemd reports "none" or "never" as 0 or max uint64: both
// become 0.
func timerUSecToMs(usec uint64) int64 {
	if usec == 0 || usec == math.MaxUint64 {
		return 0
	}
	return int64(usec / 1000)
}

// timerMonotonicToMs converts a CLOCK_MONOTONIC time in microseconds to Unix
// milliseconds the way systemctl list-timers does: now plus the time left,
// or now when it is already due. It answers 0 for "none" or when the clocks
// cannot be read.
func timerMonotonicToMs(monotonic uint64, clock timerClockFunc) int64 {
	if monotonic == 0 || monotonic == math.MaxUint64 {
		return 0
	}
	nowRealtime, nowMonotonic, ok := clock()
	if !ok || nowRealtime == 0 {
		return 0
	}
	if monotonic <= nowMonotonic {
		return timerUSecToMs(nowRealtime)
	}
	left := monotonic - nowMonotonic
	if left > math.MaxUint64-nowRealtime {
		return 0
	}
	return timerUSecToMs(nowRealtime + left)
}
