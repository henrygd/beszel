//go:build testing

package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeTimerBus answers timer reads from maps; no test talks to a real bus.
type fakeTimerBus struct {
	mu      sync.Mutex
	units   []timerUnitStatus
	props   map[string]any   // "unit/Interface/Property" -> value
	errs    map[string]error // "unit/Interface/Property" -> error
	listErr error
	block   bool          // list blocks until the context ends
	release chan struct{} // when set, list waits for it, ignoring the context
	// blockAfter, when above 0, makes every Property call after that many
	// block until the context ends.
	blockAfter int
	calls      int
	queried    []string
	closed     int
}

func (f *fakeTimerBus) ListTimers(ctx context.Context) ([]timerUnitStatus, error) {
	if f.release != nil {
		<-f.release
		return f.units, f.listErr
	}
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return f.units, f.listErr
}

func (f *fakeTimerBus) Property(ctx context.Context, unit, iface, name string) (any, error) {
	key := unit + "/" + iface + "/" + name
	f.mu.Lock()
	f.queried = append(f.queried, key)
	f.calls++
	blocked := f.blockAfter > 0 && f.calls > f.blockAfter
	f.mu.Unlock()
	if blocked {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err := f.errs[key]; err != nil {
		return nil, err
	}
	value, ok := f.props[key]
	if !ok {
		return nil, fmt.Errorf("no property %s", key)
	}
	return value, nil
}

func (f *fakeTimerBus) Close() {
	f.mu.Lock()
	f.closed++
	f.mu.Unlock()
}

func (f *fakeTimerBus) closeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

// addTimer registers a timer and its Timer properties on the fake.
func (f *fakeTimerBus) addTimer(name, description, state, activates string, nextRealtime, last uint64) {
	if f.props == nil {
		f.props = map[string]any{}
	}
	f.units = append(f.units, timerUnitStatus{Name: name, Description: description, ActiveState: state})
	f.props[name+"/Timer/NextElapseUSecRealtime"] = nextRealtime
	f.props[name+"/Timer/NextElapseUSecMonotonic"] = uint64(0)
	f.props[name+"/Timer/LastTriggerUSec"] = last
	f.props[name+"/Timer/Unit"] = activates
}

func openFake(bus *fakeTimerBus) func(context.Context) (timerBus, error) {
	return func(context.Context) (timerBus, error) { return bus, nil }
}

func noClock() (uint64, uint64, bool) { return 0, 0, false }

func TestTimerUSecToMs(t *testing.T) {
	assert.Equal(t, int64(0), timerUSecToMs(0), "0 means none or never")
	assert.Equal(t, int64(0), timerUSecToMs(math.MaxUint64), "max uint64 means none or never")
	assert.Equal(t, int64(1700000000123), timerUSecToMs(1700000000123456))
}

func TestTimersAnswerFields(t *testing.T) {
	bus := &fakeTimerBus{}
	bus.addTimer("zeta.timer", "Zeta job", "active", "zeta.service", 1700000060000000, 1700000000000000)
	bus.addTimer("alpha.timer", "Alpha job", "inactive", "alpha.target", 0, math.MaxUint64)
	bus.props["zeta.service/Service/Result"] = "exit-code"

	answer, err := readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	assert.False(t, answer.Truncated)
	assert.Equal(t, []common.Timer{
		{Name: "alpha.timer", Activates: "alpha.target", Next: 0, Last: 0, Result: "", State: "inactive", Description: "Alpha job"},
		{Name: "zeta.timer", Activates: "zeta.service", Next: 1700000060000, Last: 1700000000000, Result: "exit-code", State: "active", Description: "Zeta job"},
	}, answer.Timers, "sorted by name, µs converted to ms")
	assert.NotContains(t, bus.queried, "alpha.target/Service/Result", "Result is read only for services")
	assert.Equal(t, 1, bus.closeCount(), "the connection is closed after the request")
}

func TestTimersSkipsUnitsThatAreNotTimers(t *testing.T) {
	bus := &fakeTimerBus{}
	bus.addTimer("real.timer", "", "active", "real.service", 0, 0)
	bus.units = append(bus.units, timerUnitStatus{Name: "other.service", ActiveState: "active"})
	answer, err := readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	require.Len(t, answer.Timers, 1)
	assert.Equal(t, "real.timer", answer.Timers[0].Name)
}

func TestTimersMonotonicNextElapse(t *testing.T) {
	// Wall clock 1 700 000 000 s, monotonic clock 5 000 s since boot.
	clock := func() (uint64, uint64, bool) { return 1700000000000000, 5000000000, true }

	bus := &fakeTimerBus{}
	bus.addTimer("boot.timer", "", "active", "boot.service", 0, 0)
	bus.props["boot.timer/Timer/NextElapseUSecMonotonic"] = uint64(5060000000) // 60 s from now
	bus.addTimer("late.timer", "", "active", "late.service", 0, 0)
	bus.props["late.timer/Timer/NextElapseUSecMonotonic"] = uint64(4000000000) // already due
	bus.addTimer("both.timer", "", "active", "both.service", 1700000120000000, 0)
	bus.props["both.timer/Timer/NextElapseUSecMonotonic"] = uint64(5060000000)
	bus.addTimer("never.timer", "", "active", "never.service", 0, 0)
	bus.props["never.timer/Timer/NextElapseUSecMonotonic"] = uint64(math.MaxUint64)

	answer, err := readTimers(context.Background(), openFake(bus), clock)
	require.NoError(t, err)
	next := map[string]int64{}
	for _, timer := range answer.Timers {
		next[timer.Name] = timer.Next
	}
	assert.Equal(t, map[string]int64{
		"boot.timer":  1700000060000,
		"late.timer":  1700000000000,
		"both.timer":  1700000120000, // realtime set: monotonic not used
		"never.timer": 0,
	}, next)

	// Without a readable clock the monotonic value is not converted.
	answer, err = readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	for _, timer := range answer.Timers {
		if timer.Name == "boot.timer" {
			assert.Equal(t, int64(0), timer.Next)
		}
	}
}

func TestTimersPropertyErrorSkipsOnlyThatTimer(t *testing.T) {
	bus := &fakeTimerBus{errs: map[string]error{}}
	bus.addTimer("a.timer", "", "active", "a.service", 0, 0)
	bus.addTimer("b.timer", "", "active", "b.service", 0, 0)
	bus.addTimer("c.timer", "", "active", "c.service", 0, 0)
	bus.addTimer("d.timer", "", "active", "d.service", 0, 0)
	bus.errs["b.timer/Timer/LastTriggerUSec"] = errors.New("boom")
	bus.props["c.timer/Timer/Unit"] = uint32(7) // wrong type
	bus.errs["d.service/Service/Result"] = errors.New("boom")

	answer, err := readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	names := []string{}
	for _, timer := range answer.Timers {
		names = append(names, timer.Name)
	}
	assert.Equal(t, []string{"a.timer", "d.timer"}, names, "a Result error leaves Result empty, other errors skip the timer")
	assert.Equal(t, "", answer.Timers[1].Result)
	assert.False(t, answer.Truncated)
}

func TestTimersCaps(t *testing.T) {
	bus := &fakeTimerBus{}
	for i := range timersMaxTimers + 5 {
		bus.addTimer(fmt.Sprintf("t%04d.timer", i), "", "active", "x.service", 0, 0)
	}
	answer, err := readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	assert.Len(t, answer.Timers, timersMaxTimers)
	assert.True(t, answer.Truncated)
	assert.Equal(t, "t0000.timer", answer.Timers[0].Name)
	assert.Equal(t, fmt.Sprintf("t%04d.timer", timersMaxTimers-1), answer.Timers[timersMaxTimers-1].Name)

	bus = &fakeTimerBus{}
	bus.addTimer("long.timer", strings.Repeat("é", timersMaxString+1), "act\x1bive", "long.service", 0, 0)
	answer, err = readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	require.Len(t, answer.Timers, 1)
	assert.Equal(t, strings.Repeat("é", timersMaxString), answer.Timers[0].Description)
	assert.Equal(t, "active", answer.Timers[0].State, "control characters removed")
	assert.True(t, answer.Truncated)

	// Exactly at the caps: nothing truncated.
	bus = &fakeTimerBus{}
	for i := range timersMaxTimers {
		bus.addTimer(fmt.Sprintf("t%04d.timer", i), strings.Repeat("d", timersMaxString), "active", "x.service", 0, 0)
	}
	answer, err = readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	assert.Len(t, answer.Timers, timersMaxTimers)
	assert.False(t, answer.Truncated)
}

func TestTimersTruncatedOnlyWhenAReadableTimerIsDropped(t *testing.T) {
	bus := &fakeTimerBus{errs: map[string]error{}}
	for i := range timersMaxTimers + 10 {
		bus.addTimer(fmt.Sprintf("t%04d.timer", i), "", "active", "x.service", 0, 0)
	}
	for i := timersMaxTimers; i < timersMaxTimers+10; i++ {
		bus.errs[fmt.Sprintf("t%04d.timer/Timer/Unit", i)] = errors.New("gone")
	}
	answer, err := readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	assert.Len(t, answer.Timers, timersMaxTimers)
	assert.False(t, answer.Truncated, "only unreadable timers were left after the cap")

	// One readable timer at the very end is dropped: truncated.
	bus.addTimer("u9999.timer", "", "active", "x.service", 0, 0)
	answer, err = readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	assert.Len(t, answer.Timers, timersMaxTimers)
	assert.True(t, answer.Truncated)
}

func TestTimersAttemptsAreBounded(t *testing.T) {
	attempted := func(bus *fakeTimerBus) int {
		n := 0
		for _, key := range bus.queried {
			if strings.HasSuffix(key, "/Timer/NextElapseUSecRealtime") {
				n++
			}
		}
		return n
	}
	unreadable := func(count int) *fakeTimerBus {
		bus := &fakeTimerBus{errs: map[string]error{}}
		for i := range count {
			name := fmt.Sprintf("t%04d.timer", i)
			bus.addTimer(name, "", "active", "x.service", 0, 0)
			bus.errs[name+"/Timer/Unit"] = errors.New("gone")
		}
		return bus
	}

	bus := unreadable(timersMaxAttempts + 50)
	answer, err := readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	assert.Empty(t, answer.Timers)
	assert.True(t, answer.Truncated, "timers left unattempted")
	assert.Equal(t, timersMaxAttempts, attempted(bus))

	bus = unreadable(timersMaxAttempts)
	answer, err = readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	assert.False(t, answer.Truncated, "every timer was attempted")
	assert.Equal(t, timersMaxAttempts, attempted(bus))
}

func TestTimersSkippedTimersDoNotCountTowardTheCap(t *testing.T) {
	bus := &fakeTimerBus{errs: map[string]error{}}
	for i := range timersMaxTimers + 1 {
		bus.addTimer(fmt.Sprintf("t%04d.timer", i), "", "active", "x.service", 0, 0)
	}
	bus.errs["t0000.timer/Timer/Unit"] = errors.New("gone")
	answer, err := readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	assert.Len(t, answer.Timers, timersMaxTimers)
	assert.False(t, answer.Truncated)
}

func TestTimersErrors(t *testing.T) {
	_, err := readTimers(context.Background(), func(context.Context) (timerBus, error) {
		return nil, errors.New("no bus")
	}, noClock)
	require.ErrorContains(t, err, "no bus")

	bus := &fakeTimerBus{listErr: errors.New("list failed")}
	_, err = readTimers(context.Background(), openFake(bus), noClock)
	require.ErrorContains(t, err, "list failed")
	assert.Equal(t, 1, bus.closeCount(), "closed on error too")
}

func TestTimersDeadline(t *testing.T) {
	for _, tc := range []struct {
		name string
		bus  *fakeTimerBus
	}{
		{"bus honours the context", &fakeTimerBus{block: true}},
		{"bus ignores the context", &fakeTimerBus{release: make(chan struct{})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			start := time.Now()
			_, err := readTimers(ctx, openFake(tc.bus), noClock)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			assert.Less(t, time.Since(start), 2*time.Second)
			if tc.bus.release != nil {
				close(tc.bus.release)
			}
			waitTimersIdle(t)
		})
	}

	t.Run("deadline in the middle of the timer reads", func(t *testing.T) {
		bus := &fakeTimerBus{blockAfter: 10}
		for i := range 20 {
			bus.addTimer(fmt.Sprintf("t%02d.timer", i), "", "active", "x.target", 0, 0)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		start := time.Now()
		answer, err := readTimers(ctx, openFake(bus), noClock)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Empty(t, answer.Timers, "no partial answer")
		assert.Less(t, time.Since(start), 2*time.Second)
		require.Eventually(t, func() bool { return bus.closeCount() == 1 }, 2*time.Second, 5*time.Millisecond)
		waitTimersIdle(t)
	})

	t.Run("a worker that unblocks late closes its bus once", func(t *testing.T) {
		bus := &fakeTimerBus{release: make(chan struct{})}
		bus.addTimer("late.timer", "", "active", "late.service", 0, 0)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := readTimers(ctx, openFake(bus), noClock)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, 0, bus.closeCount(), "still running")
		close(bus.release)
		require.Eventually(t, func() bool { return bus.closeCount() == 1 }, 2*time.Second, 5*time.Millisecond)
		waitTimersIdle(t)
		assert.Equal(t, 1, bus.closeCount(), "closed exactly once")
	})
}

// waitTimersIdle waits until no timers read is in flight.
func waitTimersIdle(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { return !timersRunning.Load() }, 2*time.Second, 5*time.Millisecond)
}

func TestTimersOneReadInFlight(t *testing.T) {
	release := make(chan struct{})
	var opens atomic.Int32
	hungOpen := func(context.Context) (timerBus, error) {
		opens.Add(1)
		<-release // a connect that never answers, whatever the context
		return nil, errors.New("connect failed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := readTimers(ctx, hungOpen, noClock)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	start := time.Now()
	_, err = readTimers(context.Background(), hungOpen, noClock)
	require.EqualError(t, err, "timers: previous read still running")
	assert.Less(t, time.Since(start), 100*time.Millisecond, "answered at once")
	assert.Equal(t, int32(1), opens.Load(), "no second worker started")

	close(release)
	waitTimersIdle(t)

	bus := &fakeTimerBus{}
	bus.addTimer("next.timer", "", "active", "next.target", 0, 0)
	answer, err := readTimers(context.Background(), openFake(bus), noClock)
	require.NoError(t, err)
	assert.Len(t, answer.Timers, 1)
}

// timersHandlerContext returns a handler context whose answer lands in *sent.
func timersHandlerContext(a *Agent, sent *any) *HandlerContext {
	return &HandlerContext{
		Agent:   a,
		Request: &common.HubRequest[cbor.RawMessage]{Action: common.GetTimers, Data: cbor.RawMessage{0x63, 'b', 'a', 'd'}},
		SendResponse: func(data any, _ *uint32) error {
			*sent = data
			return nil
		},
	}
}

func TestTimersHandler(t *testing.T) {
	bus := &fakeTimerBus{}
	bus.addTimer("job.timer", "Job", "active", "job.service", 0, 0)
	bus.props["job.service/Service/Result"] = "success"
	previous := openTimerBus
	openTimerBus = openFake(bus)
	t.Cleanup(func() { openTimerBus = previous })
	t.Setenv("INFRARR_AGENT_SKIP_SYSTEMD", "")

	handler, ok := NewHandlerRegistry().GetHandler(common.GetTimers)
	require.True(t, ok)

	var sent any
	err := handler.Handle(timersHandlerContext(&Agent{}, &sent))
	require.EqualError(t, err, "no systemd bus")
	assert.Nil(t, sent)

	if runtime.GOOS == "linux" {
		require.NoError(t, handler.Handle(timersHandlerContext(&Agent{systemdManager: &systemdManager{}}, &sent)), "request data is ignored")
		answer, ok := sent.(common.TimersAnswer)
		require.True(t, ok)
		require.Len(t, answer.Timers, 1)
		assert.Equal(t, "success", answer.Timers[0].Result)
	}

	t.Setenv("INFRARR_AGENT_SKIP_SYSTEMD", "true")
	sent = nil
	err = handler.Handle(timersHandlerContext(&Agent{systemdManager: &systemdManager{}}, &sent))
	require.EqualError(t, err, "timers disabled by setting")
	assert.Nil(t, sent)
}

func TestTimersAnswerOverSSHWhenDisabled(t *testing.T) {
	t.Setenv("INFRARR_AGENT_SKIP_SYSTEMD", "true")
	signer := newTestSigner(t)
	ra := startTestAgent(t, signer.PublicKey())
	resp := sshRequest(t, ra.addr, signer, common.GetTimers)
	assert.Equal(t, "timers disabled by setting", resp.Error)
}

func TestTimersCapability(t *testing.T) {
	useEmptyHostRoot(t)
	t.Setenv("INFRARR_AGENT_SKIP_SYSTEMD", "")
	assert.Equal(t, "no systemd bus", (&Agent{}).capabilities().Unavailable[featureTimers])

	caps := (&Agent{systemdManager: &systemdManager{}}).capabilities()
	if runtime.GOOS == "linux" {
		assert.Contains(t, caps.Features, featureTimers)
		assert.NotContains(t, caps.Unavailable, featureTimers)
	} else {
		assert.Equal(t, "no systemd bus", caps.Unavailable[featureTimers])
	}

	t.Setenv("INFRARR_AGENT_SKIP_SYSTEMD", "true")
	assert.Equal(t, "disabled by setting", (&Agent{systemdManager: &systemdManager{}}).capabilities().Unavailable[featureTimers])
}
