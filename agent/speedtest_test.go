//go:build testing

package agent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/speedtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpeedtestManagerRunNowIsAsync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		sm := newSpeedtestManagerWithRunner(func(ctx context.Context, config speedtest.Config) (speedtest.Result, error) {
			<-release
			return speedtest.Result{Download: 100, ServerID: config.ServerID}, nil
		})
		defer sm.Stop()

		require.NoError(t, sm.UpsertSpeedtest(speedtest.Config{ID: "a", ServerID: 7, Schedule: "0 * * * *"}, true))
		synctest.Wait()
		assert.Nil(t, sm.GetResults(), "upsert must return before the run finishes")

		close(release)
		synctest.Wait()
		results := sm.GetResults()
		require.Contains(t, results, "a")
		assert.Equal(t, uint64(100), results["a"].Download)
		assert.Equal(t, uint32(7), results["a"].ServerID)
		assert.NotZero(t, results["a"].RunAt)
	})
}

func TestSpeedtestManagerSerializesRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var active, maxActive atomic.Int32
		sm := newSpeedtestManagerWithRunner(func(ctx context.Context, config speedtest.Config) (speedtest.Result, error) {
			n := active.Add(1)
			defer active.Add(-1)
			for {
				current := maxActive.Load()
				if n <= current || maxActive.CompareAndSwap(current, n) {
					break
				}
			}
			time.Sleep(30 * time.Second)
			return speedtest.Result{Download: uint64(config.ServerID)}, nil
		})
		defer sm.Stop()

		for i, id := range []string{"a", "b", "c"} {
			require.NoError(t, sm.UpsertSpeedtest(speedtest.Config{ID: id, ServerID: uint32(i + 1), Schedule: "0 * * * *"}, true))
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		assert.Len(t, sm.GetResults(), 3)
		assert.Equal(t, int32(1), maxActive.Load())
	})
}

func TestSpeedtestManagerRecordsErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sm := newSpeedtestManagerWithRunner(func(context.Context, speedtest.Config) (speedtest.Result, error) {
			return speedtest.Result{}, errors.New("not installed")
		})
		defer sm.Stop()
		require.NoError(t, sm.UpsertSpeedtest(speedtest.Config{ID: "a", ServerID: 3, Schedule: "0 * * * *"}, true))
		synctest.Wait()
		result := sm.GetResults()["a"]
		assert.Equal(t, "not installed", result.Error)
		assert.Equal(t, uint32(3), result.ServerID)
		assert.NotZero(t, result.RunAt)
	})
}

func TestSpeedtestManagerInterfaceChangeReplacesTask(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var interfaces []string
		sm := newSpeedtestManagerWithRunner(func(ctx context.Context, config speedtest.Config) (speedtest.Result, error) {
			mu.Lock()
			interfaces = append(interfaces, config.Interface)
			mu.Unlock()
			return speedtest.Result{}, nil
		})
		defer sm.Stop()

		require.NoError(t, sm.UpsertSpeedtest(speedtest.Config{ID: "a", Schedule: "0 * * * *"}, true))
		synctest.Wait()
		previous := sm.tasks["a"]
		require.NoError(t, sm.UpsertSpeedtest(speedtest.Config{ID: "a", Schedule: "0 * * * *", Interface: "eth1"}, true))
		synctest.Wait()
		assert.NotSame(t, previous, sm.tasks["a"], "an interface change must replace the task")
		mu.Lock()
		assert.Equal(t, []string{"", "eth1"}, interfaces)
		mu.Unlock()
	})
}

func TestSpeedtestManagerSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		runs := map[uint32]int{}
		sm := newSpeedtestManagerWithRunner(func(ctx context.Context, config speedtest.Config) (speedtest.Result, error) {
			mu.Lock()
			runs[config.ServerID]++
			mu.Unlock()
			return speedtest.Result{ServerID: config.ServerID}, nil
		})
		defer sm.Stop()

		sm.SyncSpeedtests([]speedtest.Config{{ID: "a", ServerID: 1, Schedule: "*/15 * * * *"}, {ID: "b", ServerID: 2, Schedule: "*/15 * * * *"}, {ID: ""}})
		assert.Len(t, sm.tasks, 2)
		// First runs happen when the schedule is next due.
		time.Sleep(15*time.Minute + time.Second)
		synctest.Wait()
		assert.Len(t, sm.GetResults(), 2)

		// Changing the schedule keeps the latest result; removed speedtests stop.
		sm.SyncSpeedtests([]speedtest.Config{{ID: "a", ServerID: 1, Schedule: "*/30 * * * *"}})
		assert.Len(t, sm.tasks, 1)
		assert.Contains(t, sm.GetResults(), "a")

		require.NoError(t, sm.HandleSyncRequest(speedtest.SyncRequest{Action: monitor.SyncActionDelete, Config: speedtest.Config{ID: "a"}}))
		assert.Empty(t, sm.tasks)
		assert.Error(t, sm.HandleSyncRequest(speedtest.SyncRequest{Action: monitor.SyncActionDelete}))
		assert.Error(t, sm.HandleSyncRequest(speedtest.SyncRequest{Action: 99}))

		mu.Lock()
		before := runs[2]
		mu.Unlock()
		time.Sleep(time.Hour)
		synctest.Wait()
		mu.Lock()
		assert.Equal(t, before, runs[2], "removed speedtest must not run again")
		mu.Unlock()
	})
}

func TestSpeedtestManagerSuspend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var runs atomic.Int32
		var canceled atomic.Bool
		release := make(chan struct{})
		sm := newSpeedtestManagerWithRunner(func(ctx context.Context, config speedtest.Config) (speedtest.Result, error) {
			if runs.Add(1) == 2 {
				// The second run is in progress when the hub disconnects.
				select {
				case <-ctx.Done():
					canceled.Store(true)
					return speedtest.Result{}, ctx.Err()
				case <-release:
				}
			}
			return speedtest.Result{Download: 100}, nil
		})
		defer sm.Stop()

		cfg := speedtest.Config{ID: "a", Schedule: "*/15 * * * *"}
		require.NoError(t, sm.UpsertSpeedtest(cfg, true))
		synctest.Wait()
		require.Equal(t, int32(1), runs.Load())
		require.NoError(t, sm.UpsertSpeedtest(cfg, true))
		synctest.Wait()
		require.Equal(t, int32(2), runs.Load())

		sm.Suspend()
		synctest.Wait()
		assert.True(t, canceled.Load(), "suspend must cancel the run in progress")
		assert.Contains(t, sm.GetResults(), "a", "suspend keeps results the hub hasn't collected yet")

		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Equal(t, int32(2), runs.Load(), "suspended speedtests must not run")

		// The full sync on reconnect reschedules the unchanged config.
		sm.SyncSpeedtests([]speedtest.Config{cfg})
		time.Sleep(15 * time.Minute)
		synctest.Wait()
		assert.Equal(t, int32(3), runs.Load())
	})
}

func TestSpeedtestManagerCronSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var runTimes []time.Time
		sm := newSpeedtestManagerWithRunner(func(context.Context, speedtest.Config) (speedtest.Result, error) {
			mu.Lock()
			runTimes = append(runTimes, time.Now())
			mu.Unlock()
			return speedtest.Result{}, nil
		})
		defer sm.Stop()

		// Start ten minutes before a quarter hour, so runNow lands close to the next due time.
		time.Sleep(5 * time.Minute)
		start := time.Now()
		require.NoError(t, sm.UpsertSpeedtest(speedtest.Config{ID: "a", Schedule: "*/15 * * * *"}, true))
		time.Sleep(2 * time.Hour)
		synctest.Wait()

		mu.Lock()
		defer mu.Unlock()
		require.Len(t, runTimes, 8, "runNow plus a run every quarter hour, minus the one skipped after runNow")
		assert.Equal(t, start, runTimes[0], "runNow runs immediately")
		assert.Equal(t, 25*time.Minute, runTimes[1].Sub(start), "the due run 10 minutes after runNow is skipped")
		for i, runAt := range runTimes[1:] {
			assert.Zero(t, runAt.Minute()%15, "run %d is off schedule", i+1)
			assert.Zero(t, runAt.Second(), "run %d must start on the minute", i+1)
			if i > 0 {
				assert.Equal(t, 15*time.Minute, runAt.Sub(runTimes[i]))
			}
		}
	})
}

// Runs take time, so they finish less than the minimum gap before the next due time.
func TestSpeedtestManagerRunsEveryDueTimeAtMinimumGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		sm := newSpeedtestManagerWithRunner(func(context.Context, speedtest.Config) (speedtest.Result, error) {
			calls.Add(1)
			time.Sleep(40 * time.Second)
			return speedtest.Result{}, nil
		})
		defer sm.Stop()

		// The second speedtest is queued behind the first, so it starts late as well.
		sm.SyncSpeedtests([]speedtest.Config{{ID: "a", Schedule: "*/15 * * * *"}, {ID: "b", Schedule: "*/15 * * * *"}})
		time.Sleep(2*time.Hour + 2*time.Minute)
		synctest.Wait()
		assert.Equal(t, int32(16), calls.Load(), "both speedtests must run every quarter hour")
	})
}

func TestSpeedtestManagerInvalidScheduleOnlyRunsOnRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		sm := newSpeedtestManagerWithRunner(func(context.Context, speedtest.Config) (speedtest.Result, error) {
			calls.Add(1)
			return speedtest.Result{}, nil
		})
		defer sm.Stop()

		require.NoError(t, sm.UpsertSpeedtest(speedtest.Config{ID: "a", Schedule: "not cron"}, true))
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		assert.Equal(t, int32(1), calls.Load())
	})
}

func TestSpeedtestManagerClockStopsWithoutTasks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sm := newSpeedtestManagerWithRunner(func(context.Context, speedtest.Config) (speedtest.Result, error) {
			return speedtest.Result{}, nil
		})
		sm.SyncSpeedtests(nil)
		assert.Nil(t, sm.stopClock, "no clock without speedtests")

		sm.SyncSpeedtests([]speedtest.Config{{ID: "a", Schedule: "*/15 * * * *"}, {ID: "b", Schedule: "0 * * * *"}})
		assert.NotNil(t, sm.stopClock)
		sm.DeleteSpeedtest("a")
		assert.NotNil(t, sm.stopClock, "the clock keeps running while a speedtest is left")
		sm.SyncSpeedtests(nil)
		assert.Nil(t, sm.stopClock)
		// synctest fails the test if the clock goroutine is still running here.
	})
}

func TestSpeedtestManagerSkipsScheduledRunsWhileHubIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		sm := newSpeedtestManagerWithRunner(func(context.Context, speedtest.Config) (speedtest.Result, error) {
			calls.Add(1)
			return speedtest.Result{}, nil
		})
		defer sm.Stop()
		a := &Agent{}
		sm.agent = a
		interval := 15 * time.Minute
		cfg := speedtest.Config{ID: "a", Schedule: "*/15 * * * *"}
		// pollFor simulates the hub requesting stats every minute.
		pollFor := func(d time.Duration) {
			for range int(d / time.Minute) {
				a.markHubRequest()
				time.Sleep(time.Minute)
				synctest.Wait()
			}
		}

		// Configs synced before the first stats request don't run on schedule.
		sm.SyncSpeedtests([]speedtest.Config{cfg})
		time.Sleep(3 * interval)
		synctest.Wait()
		assert.Zero(t, calls.Load(), "speedtests must not run before the hub requests stats")

		// Runs requested by the hub still happen.
		require.NoError(t, sm.UpsertSpeedtest(cfg, true))
		synctest.Wait()
		assert.Equal(t, 1, int(calls.Load()))

		// Scheduled runs happen while the hub keeps requesting stats.
		pollFor(3 * interval)
		active := calls.Load()
		assert.Greater(t, active, int32(1), "speedtests must run while the hub requests stats")

		// Without further requests, scheduled runs stop.
		time.Sleep(10 * interval)
		synctest.Wait()
		assert.Equal(t, active, calls.Load(), "speedtests must not run while the hub is idle")

		// The next stats request resumes the schedule without a resync.
		pollFor(2 * interval)
		assert.Greater(t, calls.Load(), active, "speedtests must resume when the hub requests stats")
	})
}

func TestSpeedtestManagerScheduleSurvivesRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runAt := make(chan time.Time, 10)
		runner := func(context.Context, speedtest.Config) (speedtest.Result, error) {
			runAt <- time.Now()
			return speedtest.Result{}, nil
		}
		cfg := speedtest.Config{ID: "a", Schedule: "*/30 * * * *"}

		sm := newSpeedtestManagerWithRunner(runner)
		sm.SyncSpeedtests([]speedtest.Config{cfg})
		first := <-runAt
		sm.Stop()

		// Restart partway through: the next run still follows the wall clock.
		time.Sleep(7 * time.Minute)
		sm = newSpeedtestManagerWithRunner(runner)
		defer sm.Stop()
		sm.SyncSpeedtests([]speedtest.Config{cfg})
		assert.Equal(t, 30*time.Minute, (<-runAt).Sub(first))
	})
}

func TestRunSpeedtestRejectsUnsupportedProvider(t *testing.T) {
	_, err := runSpeedtest(context.Background(), speedtest.Config{ID: "st1", Provider: "unknown"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unsupported speedtest provider "unknown"`)
}
