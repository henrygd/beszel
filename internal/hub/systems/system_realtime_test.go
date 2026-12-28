package systems

import (
	"sync"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/hook"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/store"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/subscriptions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRealtimeAuthorization(t *testing.T) {
	t.Setenv("SHARE_ALL_SYSTEMS", "false")
	t.Setenv("BESZEL_HUB_SHARE_ALL_SYSTEMS", "")
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(app.Cleanup)
	_, err = app.DB().NewQuery(`CREATE TABLE IF NOT EXISTS systems (id TEXT PRIMARY KEY, users TEXT)`).Execute()
	require.NoError(t, err)
	_, err = app.DB().NewQuery(`INSERT INTO systems (id, users) VALUES ('target', '["member"]')`).Execute()
	require.NoError(t, err)
	member := core.NewRecord(core.NewAuthCollection("users"))
	member.Id = "member"
	outsider := core.NewRecord(member.Collection())
	outsider.Id = "outsider"
	system := &System{Id: "target"}
	sm := newRealtimeTestManager()
	sm.systems.Set(system.Id, system)
	// Keep the lifecycle bookkeeping active without starting an agent worker.
	sm.realtimeWorkerRun = true
	sm.realtimeWorkerStop = make(chan struct{})
	t.Cleanup(sm.stopRealtimeWorker)
	topic := `rt_metrics?options={"query":{"system":"target"}}`

	for _, tc := range []struct {
		name    string
		auth    *core.Record
		topic   string
		share   bool
		allowed bool
	}{
		{"guest", nil, topic, false, false},
		{"outsider", outsider, topic, false, false},
		{"member", member, topic, false, true},
		{"missing system", member, `rt_metrics`, false, false},
		{"unknown system", member, `rt_metrics?options={"query":{"system":"missing"}}`, false, false},
		{"malformed options", member, `rt_metrics?options=invalid`, false, false},
		{"prefix variant", outsider, `rt_metrics_extra?options={"query":{"system":"target"}}`, false, false},
		{"prefix variant member", member, `rt_metrics_extra?options={"query":{"system":"target"}}`, false, false},
		{"shared outsider", outsider, topic, true, true},
		{"shared guest", nil, topic, true, false},
		{"other topic", nil, "systems/*", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.share {
				t.Setenv("BESZEL_HUB_SHARE_ALL_SYSTEMS", "true")
			}
			client := subscriptions.NewDefaultClient()
			client.Subscribe("existing")
			e := &core.RealtimeSubscribeRequestEvent{
				RequestEvent: &core.RequestEvent{App: app, Auth: tc.auth},
				Client:       client, Subscriptions: []string{tc.topic},
			}
			called := false
			h := &hook.Hook[*core.RealtimeSubscribeRequestEvent]{}
			h.BindFunc(sm.onRealtimeSubscribeRequest)
			err := h.Trigger(e, func(e *core.RealtimeSubscribeRequestEvent) error {
				called = true
				client.Unsubscribe()
				client.Subscribe(e.Subscriptions...)
				return nil
			})
			if tc.allowed {
				require.NoError(t, err)
				assert.True(t, called)
			} else {
				require.Error(t, err)
				assert.False(t, called)
				assert.True(t, client.HasSubscription("existing"))
				assert.False(t, client.HasSubscription(tc.topic))
			}
		})
	}

	t.Run("broadcast checks current access", func(t *testing.T) {
		client := subscriptions.NewDefaultClient()
		client.Subscribe(topic)
		app.SubscriptionsBroker().Register(client)
		defer app.SubscriptionsBroker().Unregister(client.Id())
		secondClient := subscriptions.NewDefaultClient()
		secondClient.Subscribe(topic)
		app.SubscriptionsBroker().Register(secondClient)
		defer app.SubscriptionsBroker().Unregister(secondClient.Id())
		check := func(auth *core.Record, allowed bool) {
			t.Helper()
			client.Set(apis.RealtimeClientAuthKey, auth)
			secondClient.Set(apis.RealtimeClientAuthKey, auth)
			require.NoError(t, sm.notify(app, system, []byte(`{"cpu":42}`)))
			if !allowed {
				assert.Zero(t, pendingRealtimeSends(sm))
				return
			}
			for _, c := range []*subscriptions.DefaultClient{client, secondClient} {
				assert.Equal(t, topic, receiveRealtimeMessage(t, c).Name)
			}
			waitForRealtimeSends(t, sm, 0)
		}
		check(nil, false)
		check(outsider, false)
		check(member, true)
		_, err := app.DB().NewQuery(`UPDATE systems SET users = '[]'`).Execute()
		require.NoError(t, err)
		check(member, false)
		t.Setenv("BESZEL_HUB_SHARE_ALL_SYSTEMS", "true")
		check(outsider, true)
		check(nil, false)
	})

	t.Run("stalled client does not block others", func(t *testing.T) {
		t.Setenv("BESZEL_HUB_SHARE_ALL_SYSTEMS", "true")
		stalled := subscriptions.NewDefaultClient()
		healthy := subscriptions.NewDefaultClient()
		for _, c := range []*subscriptions.DefaultClient{stalled, healthy} {
			c.Subscribe(topic)
			c.Set(apis.RealtimeClientAuthKey, member)
			app.SubscriptionsBroker().Register(c)
			defer app.SubscriptionsBroker().Unregister(c.Id())
		}
		// nothing reads from the stalled client, so its first message stays pending
		for range 3 {
			require.NoError(t, sm.notify(app, system, []byte(`{"cpu":42}`)))
			receiveRealtimeMessage(t, healthy)
			waitForRealtimeSends(t, sm, 1)
		}
		// the stalled client catches up: its pending message is delivered
		receiveRealtimeMessage(t, stalled)
		waitForRealtimeSends(t, sm, 0)
		// Disconnect only once no send is in flight. Unregister closes the
		// channel while Send may still be blocked on it; PocketBase recovers
		// from that, but the race detector flags it, and this happens on
		// upstream too.
		app.SubscriptionsBroker().Unregister(stalled.Id())
	})
}

func receiveRealtimeMessage(t *testing.T, client subscriptions.Client) subscriptions.Message {
	t.Helper()
	select {
	case msg := <-client.Channel():
		return msg
	case <-time.After(5 * time.Second):
		t.Fatal("message was not delivered")
		return subscriptions.Message{}
	}
}

func pendingRealtimeSends(sm *SystemManager) (count int) {
	sm.realtimeSends.Range(func(_, _ any) bool {
		count++
		return true
	})
	return count
}

func waitForRealtimeSends(t *testing.T, sm *SystemManager, want int) {
	t.Helper()
	require.Eventually(t, func() bool { return pendingRealtimeSends(sm) == want }, 5*time.Second, time.Millisecond)
}

func newRealtimeTestManager() *SystemManager {
	return &SystemManager{
		systems:             store.New(map[string]*System{}),
		activeSubscriptions: make(map[string]*subscriptionInfo),
	}
}

func TestRealtimeFetchesDoNotOverlapPerSystem(t *testing.T) {
	sm := newRealtimeTestManager()
	sm.activeSubscriptions["one"] = &subscriptionInfo{clients: map[string]struct{}{"a": {}}}
	sm.activeSubscriptions["two"] = &subscriptionInfo{clients: map[string]struct{}{"b": {}}}

	first := sm.claimRealtimeFetches()
	require.Len(t, first, 2)
	assert.Empty(t, sm.claimRealtimeFetches())

	sm.finishRealtimeFetch(first[0])
	next := sm.claimRealtimeFetches()
	require.Len(t, next, 1)
	assert.Equal(t, first[0].systemID, next[0].systemID)

	sm.finishRealtimeFetch(first[1])
	sm.finishRealtimeFetch(next[0])
}

func TestFinishingOldRealtimeFetchDoesNotReleaseReplacement(t *testing.T) {
	sm := newRealtimeTestManager()
	oldInfo := &subscriptionInfo{clients: map[string]struct{}{"a": {}}}
	sm.activeSubscriptions["system"] = oldInfo

	fetch := sm.claimRealtimeFetches()[0]
	newInfo := &subscriptionInfo{clients: map[string]struct{}{"b": {}}, fetching: true}
	sm.activeSubscriptions["system"] = newInfo

	sm.finishRealtimeFetch(fetch)
	assert.True(t, newInfo.fetching)
}

func TestRealtimeSubscriptionLifecycle(t *testing.T) {
	sm := newRealtimeTestManager()
	topic := `rt_metrics?options={"query":{"system":"system"}}`
	// Keep the worker bookkeeping but never actually poll a fake system.
	t.Cleanup(sm.stopRealtimeWorker)
	newClient := func() *subscriptions.DefaultClient {
		c := subscriptions.NewDefaultClient()
		c.Subscribe(topic)
		return c
	}
	c1, c2 := newClient(), newClient()
	clients := func() []string {
		sm.realtimeMutex.Lock()
		defer sm.realtimeMutex.Unlock()
		info, ok := sm.activeSubscriptions["system"]
		if !ok {
			return nil
		}
		ids := make([]string, 0, len(info.clients))
		for id := range info.clients {
			ids = append(ids, id)
		}
		return ids
	}

	sm.syncClientRealtimeSubscriptions(c1)
	sm.syncClientRealtimeSubscriptions(c2)

	sm.realtimeMutex.Lock()
	firstStop := sm.realtimeWorkerStop
	assert.True(t, sm.realtimeWorkerRun)
	sm.realtimeMutex.Unlock()
	assert.ElementsMatch(t, []string{c1.Id(), c2.Id()}, clients())

	sm.removeClientRealtimeSubscriptions(c1.Id())
	sm.realtimeMutex.Lock()
	assert.True(t, sm.realtimeWorkerRun)
	sm.realtimeMutex.Unlock()
	assert.ElementsMatch(t, []string{c2.Id()}, clients())

	// Unsubscribing (without disconnecting) reconciles the same way.
	c2.Unsubscribe()
	sm.syncClientRealtimeSubscriptions(c2)
	sm.realtimeMutex.Lock()
	assert.False(t, sm.realtimeWorkerRun)
	assert.Empty(t, sm.activeSubscriptions)
	sm.realtimeMutex.Unlock()
	select {
	case <-firstStop:
	default:
		t.Fatal("worker stop channel was not closed")
	}

	// A later subscription must get a new stop channel owned by its worker.
	sm.syncClientRealtimeSubscriptions(c1)
	sm.realtimeMutex.Lock()
	secondStop := sm.realtimeWorkerStop
	assert.NotEqual(t, firstStop, secondStop)
	assert.True(t, sm.realtimeWorkerRun)
	sm.realtimeMutex.Unlock()

	// A client holding the same system under several topics is counted once.
	c3 := newClient()
	c3.Subscribe(`rt_metrics?options={"headers":{"x":"1"},"query":{"system":"system"}}`)
	c3.Subscribe("rt_metrics")
	sm.syncClientRealtimeSubscriptions(c3)
	assert.ElementsMatch(t, []string{c1.Id(), c3.Id()}, clients())
	sm.removeClientRealtimeSubscriptions(c3.Id())
	sm.removeClientRealtimeSubscriptions(c3.Id())
	assert.ElementsMatch(t, []string{c1.Id()}, clients())
	sm.stopRealtimeWorker()
}

func TestRealtimeConcurrentSubscribeAndDisconnect(t *testing.T) {
	sm := newRealtimeTestManager()
	t.Cleanup(sm.stopRealtimeWorker)
	topic := `rt_metrics?options={"query":{"system":"system"}}`

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		c := subscriptions.NewDefaultClient()
		subscribed := make(chan struct{})
		go func() {
			c.Subscribe(topic)
			sm.syncClientRealtimeSubscriptions(c)
			close(subscribed)
		}()
		go func() {
			defer wg.Done()
			<-subscribed
			sm.removeClientRealtimeSubscriptions(c.Id())
		}()
	}
	wg.Wait()

	sm.realtimeMutex.Lock()
	defer sm.realtimeMutex.Unlock()
	assert.Empty(t, sm.activeSubscriptions)
	assert.False(t, sm.realtimeWorkerRun)
}

func TestRealtimeMultipleTopicsSameSystem(t *testing.T) {
	t.Setenv("SHARE_ALL_SYSTEMS", "true")
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(app.Cleanup)
	user := core.NewRecord(core.NewAuthCollection("users"))
	user.Id = "member"
	system := &System{Id: "target"}
	sm := newRealtimeTestManager()
	sm.systems.Set(system.Id, system)
	sm.realtimeWorkerRun = true
	sm.realtimeWorkerStop = make(chan struct{})
	t.Cleanup(sm.stopRealtimeWorker)

	topic1 := `rt_metrics?options={"query":{"system":"target"}}`
	topic2 := `rt_metrics?options={"headers":{"x":"1"},"query":{"system":"target"}}`

	c1 := subscriptions.NewDefaultClient()
	c2 := subscriptions.NewDefaultClient()
	c1.Set(apis.RealtimeClientAuthKey, user)
	c2.Set(apis.RealtimeClientAuthKey, user)
	app.SubscriptionsBroker().Register(c1)
	app.SubscriptionsBroker().Register(c2)
	defer app.SubscriptionsBroker().Unregister(c1.Id())
	defer app.SubscriptionsBroker().Unregister(c2.Id())

	subscribe := func(c *subscriptions.DefaultClient, topic string) {
		e := &core.RealtimeSubscribeRequestEvent{
			RequestEvent:  &core.RequestEvent{App: app, Auth: user},
			Client:        c,
			Subscriptions: []string{topic},
		}
		h := &hook.Hook[*core.RealtimeSubscribeRequestEvent]{}
		h.BindFunc(sm.onRealtimeSubscribeRequest)
		require.NoError(t, h.Trigger(e, func(e *core.RealtimeSubscribeRequestEvent) error {
			c.Unsubscribe()
			c.Subscribe(e.Subscriptions...)
			return nil
		}))
	}

	subscribe(c1, topic1)
	subscribe(c2, topic2)

	// Both clients must receive broadcasts on their exact subscribed topic.
	require.NoError(t, sm.notify(app, system, []byte(`{"cpu":42}`)))
	assert.Equal(t, topic1, receiveRealtimeMessage(t, c1).Name)
	assert.Equal(t, topic2, receiveRealtimeMessage(t, c2).Name)
	waitForRealtimeSends(t, sm, 0)

	// One client subscribed to two topics receives both; unsubscribing one keeps the worker running.
	subscribeMultiple := func(c *subscriptions.DefaultClient, topics ...string) {
		e := &core.RealtimeSubscribeRequestEvent{
			RequestEvent:  &core.RequestEvent{App: app, Auth: user},
			Client:        c,
			Subscriptions: topics,
		}
		h := &hook.Hook[*core.RealtimeSubscribeRequestEvent]{}
		h.BindFunc(sm.onRealtimeSubscribeRequest)
		require.NoError(t, h.Trigger(e, func(e *core.RealtimeSubscribeRequestEvent) error {
			c.Unsubscribe()
			c.Subscribe(e.Subscriptions...)
			return nil
		}))
	}
	sm.removeClientRealtimeSubscriptions(c2.Id())
	app.SubscriptionsBroker().Unregister(c2.Id())
	subscribeMultiple(c1, topic1, topic2)
	require.NoError(t, sm.notify(app, system, []byte(`{"cpu":55}`)))
	gotTopics := []string{receiveRealtimeMessage(t, c1).Name, receiveRealtimeMessage(t, c1).Name}
	assert.ElementsMatch(t, []string{topic1, topic2}, gotTopics)
	waitForRealtimeSends(t, sm, 0)

	subscribeMultiple(c1, topic2)
	sm.realtimeMutex.Lock()
	assert.True(t, sm.realtimeWorkerRun)
	assert.Len(t, sm.activeSubscriptions["target"].clients, 1)
	sm.realtimeMutex.Unlock()
	require.NoError(t, sm.notify(app, system, []byte(`{"cpu":66}`)))
	assert.Equal(t, topic2, receiveRealtimeMessage(t, c1).Name)
	waitForRealtimeSends(t, sm, 0)
}

func TestRealtimeDuplicateAndDiscardedSubscribe(t *testing.T) {
	t.Setenv("SHARE_ALL_SYSTEMS", "true")
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(app.Cleanup)
	user := core.NewRecord(core.NewAuthCollection("users"))
	user.Id = "member"
	system := &System{Id: "target"}
	sm := newRealtimeTestManager()
	sm.systems.Set(system.Id, system)
	sm.realtimeWorkerRun = true
	sm.realtimeWorkerStop = make(chan struct{})
	t.Cleanup(sm.stopRealtimeWorker)

	topic := `rt_metrics?options={"query":{"system":"target"}}`
	client := subscriptions.NewDefaultClient()
	client.Set(apis.RealtimeClientAuthKey, user)
	client.Subscribe(topic)

	// Re-submitting the same topic (or racing subscribe requests) must not double-count.
	h := &hook.Hook[*core.RealtimeSubscribeRequestEvent]{}
	h.BindFunc(sm.onRealtimeSubscribeRequest)
	for range 2 {
		e := &core.RealtimeSubscribeRequestEvent{
			RequestEvent:  &core.RequestEvent{App: app, Auth: user},
			Client:        client,
			Subscriptions: []string{topic},
		}
		require.NoError(t, h.Trigger(e, func(e *core.RealtimeSubscribeRequestEvent) error {
			client.Subscribe(e.Subscriptions...)
			return nil
		}))
	}

	// Disconnecting once removes the system and stops the worker.
	sm.removeClientRealtimeSubscriptions(client.Id())
	sm.realtimeMutex.Lock()
	assert.Empty(t, sm.activeSubscriptions)
	assert.False(t, sm.realtimeWorkerRun)
	sm.realtimeMutex.Unlock()

	// Subscribe completing after client.Discard() must not leak an active subscription.
	discarded := subscriptions.NewDefaultClient()
	discarded.Set(apis.RealtimeClientAuthKey, user)
	e := &core.RealtimeSubscribeRequestEvent{
		RequestEvent:  &core.RequestEvent{App: app, Auth: user},
		Client:        discarded,
		Subscriptions: []string{topic},
	}
	require.NoError(t, h.Trigger(e, func(e *core.RealtimeSubscribeRequestEvent) error {
		discarded.Subscribe(e.Subscriptions...)
		discarded.Discard()
		return nil
	}))
	sm.realtimeMutex.Lock()
	assert.Empty(t, sm.activeSubscriptions)
	assert.False(t, sm.realtimeWorkerRun)
	sm.realtimeMutex.Unlock()
}
