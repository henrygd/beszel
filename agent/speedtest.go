package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/tools/cron"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/speedtest"
)

// SpeedtestManager manages scheduled speedtests. Runs are serialized across all
// speedtests, since concurrent tests would compete for the same bandwidth.
// Schedules are cron expressions checked once a minute in the agent's local time.
type SpeedtestManager struct {
	mu     sync.RWMutex
	tasks  map[string]*speedtestTask // keyed by speedtest ID
	runner speedtestRunner
	// runSlot holds a token while a run is in progress, so runs are serialized
	// and a queued run can give up as soon as its task is canceled.
	runSlot chan struct{}
	agent   *Agent // Reference to the parent agent; nil means the hub is never idle
	idle    atomic.Bool
	// stopClock stops the goroutine that starts due runs; nil while it isn't running.
	stopClock context.CancelFunc
}

// speedtestTask holds one immutable configuration and its latest result.
type speedtestTask struct {
	config speedtest.Config
	// schedule is the parsed config schedule, or nil if it is invalid.
	schedule *cron.Schedule
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	result   *speedtest.Result
	running  bool
	// triggered is when the latest run was requested or due, which can be well
	// before it starts if it is queued behind other runs.
	triggered time.Time
}

func newSpeedtestManager(agent *Agent) *SpeedtestManager {
	sm := newSpeedtestManagerWithRunner(runSpeedtest)
	sm.agent = agent
	return sm
}

// runSpeedtest runs a speedtest with the config's provider. An unsupported
// provider fails the run instead of falling back to another provider, so the
// hub never stores results from a different test than the one configured.
func runSpeedtest(ctx context.Context, config speedtest.Config) (speedtest.Result, error) {
	switch provider := speedtest.NormalizeProvider(config.Provider); provider {
	case speedtest.ProviderOokla:
		return runOoklaSpeedtest(ctx, config)
	default:
		return speedtest.Result{}, fmt.Errorf("unsupported speedtest provider %q; update the agent", provider)
	}
}

func newSpeedtestManagerWithRunner(runner speedtestRunner) *SpeedtestManager {
	return &SpeedtestManager{tasks: make(map[string]*speedtestTask), runner: runner, runSlot: make(chan struct{}, 1)}
}

func newSpeedtestTask(config speedtest.Config, existing *speedtestTask) *speedtestTask {
	ctx, cancel := context.WithCancel(context.Background())
	task := &speedtestTask{config: config, ctx: ctx, cancel: cancel}
	schedule, err := speedtest.ParseSchedule(config.Schedule)
	if err != nil {
		// The hub validates schedules, so this only happens with a newer or buggy hub.
		slog.Warn("invalid speedtest schedule", "id", config.ID, "schedule", config.Schedule, "err", err)
	} else {
		task.schedule = schedule
	}
	if existing != nil {
		task.result = existing.latestResult()
		task.triggered = existing.lastTriggered()
	}
	return task
}

// HandleSyncRequest applies a full or incremental speedtest sync request.
func (sm *SpeedtestManager) HandleSyncRequest(req speedtest.SyncRequest) error {
	switch req.Action {
	case monitor.SyncActionReplace:
		sm.SyncSpeedtests(req.Configs)
		return nil
	case monitor.SyncActionUpsert:
		return sm.UpsertSpeedtest(req.Config, req.RunNow)
	case monitor.SyncActionDelete:
		if req.Config.ID == "" {
			return errors.New("missing speedtest ID for delete")
		}
		sm.DeleteSpeedtest(req.Config.ID)
		return nil
	default:
		return fmt.Errorf("unknown speedtest sync action: %d", req.Action)
	}
}

// SyncSpeedtests replaces all speedtest tasks with the given configs.
func (sm *SpeedtestManager) SyncSpeedtests(configs []speedtest.Config) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	newConfigs := make(map[string]speedtest.Config, len(configs))
	for _, cfg := range configs {
		if cfg.ID != "" {
			newConfigs[cfg.ID] = cfg
		}
	}
	for id := range sm.tasks {
		if _, exists := newConfigs[id]; !exists {
			sm.stopTask(id)
		}
	}
	for id, cfg := range newConfigs {
		if existing, exists := sm.tasks[id]; exists && existing.active(cfg) {
			continue
		}
		sm.schedule(sm.replaceTask(cfg), false)
	}
}

// UpsertSpeedtest creates or replaces a single speedtest task. If runNow is
// true, a run starts in the background and its result is reported with the next stats.
func (sm *SpeedtestManager) UpsertSpeedtest(config speedtest.Config, runNow bool) error {
	if config.ID == "" {
		return errors.New("missing speedtest ID")
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if existing, exists := sm.tasks[config.ID]; exists && existing.active(config) {
		if runNow {
			go sm.run(existing)
		}
		return nil
	}
	sm.schedule(sm.replaceTask(config), runNow)
	return nil
}

// DeleteSpeedtest stops and removes a single speedtest task.
func (sm *SpeedtestManager) DeleteSpeedtest(id string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.stopTask(id)
}

// GetResults returns the latest result of each speedtest that has run, or nil if none have.
func (sm *SpeedtestManager) GetResults() map[string]speedtest.Result {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	var results map[string]speedtest.Result
	for id, task := range sm.tasks {
		result := task.latestResult()
		if result == nil {
			continue
		}
		if results == nil {
			results = make(map[string]speedtest.Result, len(sm.tasks))
		}
		results[id] = *result
	}
	return results
}

// Stop stops all speedtest tasks, including any run in progress.
func (sm *SpeedtestManager) Stop() {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for id := range sm.tasks {
		sm.stopTask(id)
	}
}

// Suspend stops all scheduled and in-progress runs while the hub is disconnected,
// so speedtests don't use bandwidth when no one is collecting their results.
// Tasks keep their latest results, which are reported once the hub reconnects,
// and are rescheduled by the full sync the hub sends on reconnect.
func (sm *SpeedtestManager) Suspend() {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if len(sm.tasks) > 0 {
		slog.Debug("suspending speedtests", "count", len(sm.tasks))
	}
	for _, task := range sm.tasks {
		task.cancel()
	}
}

// replaceTask stops any existing task for the config's speedtest and stores a
// new one that keeps its latest result. The caller must hold sm.mu and schedule
// the returned task.
func (sm *SpeedtestManager) replaceTask(config speedtest.Config) *speedtestTask {
	existing := sm.tasks[config.ID]
	if existing != nil {
		existing.cancel()
	}
	task := newSpeedtestTask(config, existing)
	sm.tasks[config.ID] = task
	return task
}

// stopTask stops and removes a task, including any run in progress, and stops
// the clock once no tasks are left. The caller must hold sm.mu.
func (sm *SpeedtestManager) stopTask(id string) {
	if task, exists := sm.tasks[id]; exists {
		slog.Debug("stopping speedtest task", "id", id)
		task.cancel()
		delete(sm.tasks, id)
	}
	if len(sm.tasks) == 0 && sm.stopClock != nil {
		sm.stopClock()
		sm.stopClock = nil
	}
}

// schedule makes sure the clock is running so the task runs when its schedule
// is due. With runNow, a first run also starts immediately. The caller must hold sm.mu.
func (sm *SpeedtestManager) schedule(task *speedtestTask, runNow bool) {
	slog.Debug("starting speedtest task", "id", task.config.ID, "schedule", task.config.Schedule)
	if runNow {
		go sm.run(task)
	}
	if sm.stopClock == nil {
		ctx, cancel := context.WithCancel(context.Background())
		sm.stopClock = cancel
		go sm.runClock(ctx)
	}
}

// runClock wakes at the start of each minute and starts the runs that are due.
// Minutes missed because the clock jumped forward are skipped rather than
// caught up on, and a minute is never handled twice if the clock steps back.
func (sm *SpeedtestManager) runClock(ctx context.Context) {
	last := time.Now().Truncate(time.Minute)
	for {
		timer := time.NewTimer(time.Until(last.Add(time.Minute)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		minute := time.Now().Truncate(time.Minute)
		if !minute.After(last) {
			continue
		}
		last = minute
		sm.runDue(minute)
	}
}

// runDue starts the runs whose schedule is due at the given minute, unless the
// hub is idle. A due run is skipped if the previous run was triggered less than
// MinScheduleGap minutes ago, e.g. by Run now, so tests don't run back to back.
func (sm *SpeedtestManager) runDue(at time.Time) {
	sm.mu.RLock()
	var due []*speedtestTask
	moment := cron.NewMoment(at)
	for _, task := range sm.tasks {
		if task.schedule != nil && task.ctx.Err() == nil && task.schedule.IsDue(moment) {
			due = append(due, task)
		}
	}
	sm.mu.RUnlock()
	if len(due) == 0 || sm.hubIdle() {
		return
	}
	recent := at.Add(-speedtest.MinScheduleGap * time.Minute)
	for _, task := range due {
		// Compare whole minutes, since scheduled runs trigger just after the minute starts.
		if task.lastTriggered().Truncate(time.Minute).After(recent) {
			slog.Debug("skipping speedtest that ran recently", "id", task.config.ID)
			continue
		}
		go sm.run(task)
	}
}

// hubIdle reports whether scheduled runs should be skipped because the hub
// hasn't requested stats recently, e.g. while a WebSocket agent's system is
// paused. Runs requested by the hub still happen.
func (sm *SpeedtestManager) hubIdle() bool {
	idle := sm.agent != nil && sm.agent.hubIdleFor(monitorIdleTimeout)
	if sm.idle.Swap(idle) != idle {
		if idle {
			slog.Debug("pausing speedtests until the hub requests stats")
		} else {
			slog.Debug("resuming speedtests")
		}
	}
	return idle
}

// run performs one speedtest for the task, unless one is already running or queued.
func (sm *SpeedtestManager) run(task *speedtestTask) {
	task.mu.Lock()
	if task.running {
		task.mu.Unlock()
		return
	}
	task.running = true
	task.triggered = time.Now()
	task.mu.Unlock()
	defer func() {
		task.mu.Lock()
		task.running = false
		task.mu.Unlock()
	}()

	select {
	case <-task.ctx.Done():
		return
	case sm.runSlot <- struct{}{}:
	}
	defer func() { <-sm.runSlot }()
	if task.ctx.Err() != nil {
		return
	}
	slog.Debug("speedtest started", "id", task.config.ID, "provider", speedtest.NormalizeProvider(task.config.Provider), "server", task.config.ServerID, "interface", task.config.Interface)
	start := time.Now()
	result, err := sm.runner(task.ctx, task.config)
	if task.ctx.Err() != nil {
		return
	}
	if err != nil {
		slog.Warn("speedtest failed", "err", err, "provider", speedtest.NormalizeProvider(task.config.Provider), "server", task.config.ServerID, "interface", task.config.Interface)
		result = speedtest.Result{ServerID: task.config.ServerID, Error: err.Error()}
	} else {
		slog.Debug("speedtest finished", "id", task.config.ID, "server", result.ServerID, "duration", time.Since(start).Round(time.Millisecond), "download", result.Download, "upload", result.Upload, "ping", result.Ping)
	}
	result.RunAt = time.Now().UnixMilli()
	task.mu.Lock()
	task.result = &result
	task.mu.Unlock()
}

// active reports whether the task is scheduled with the given config. Suspended
// tasks are not active, so syncing them again reschedules them.
func (task *speedtestTask) active(config speedtest.Config) bool {
	return task.config == config && task.ctx.Err() == nil
}

// lastTriggered returns when the latest run was triggered, or the zero time if there was none.
func (task *speedtestTask) lastTriggered() time.Time {
	task.mu.Lock()
	defer task.mu.Unlock()
	return task.triggered
}

// latestResult returns a copy of the latest result, or nil if the task has not run yet.
func (task *speedtestTask) latestResult() *speedtest.Result {
	task.mu.Lock()
	defer task.mu.Unlock()
	if task.result == nil {
		return nil
	}
	result := *task.result
	return &result
}
