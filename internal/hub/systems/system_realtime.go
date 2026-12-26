package systems

import (
	"encoding/json"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/subscriptions"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/proxmox"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/hub/utils"
)

type subscriptionInfo struct {
	clients  map[string]struct{} // IDs of clients subscribed to the system
	fetching bool
}

type realtimeFetch struct {
	systemID string
	info     *subscriptionInfo
}

// realtimeSend identifies a message being delivered to one client.
type realtimeSend struct {
	clientID     string
	subscription string
}

// onRealtimeConnectRequest handles client connection events for realtime subscriptions.
// After e.Next() returns the client has disconnected, so drop its subscriptions.
func (sm *SystemManager) onRealtimeConnectRequest(e *core.RealtimeConnectRequestEvent) error {
	e.Next()
	sm.removeClientRealtimeSubscriptions(e.Client.Id())
	return nil
}

// onRealtimeSubscribeRequest handles client subscription events for realtime metrics.
// It tracks new subscriptions and unsubscriptions to manage the realtime worker lifecycle.
func (sm *SystemManager) onRealtimeSubscribeRequest(e *core.RealtimeSubscribeRequestEvent) error {
	// Parse with PocketBase's own subscription parser before changing the real
	// client. Reject the entire request if any metrics target is inaccessible.
	requested := subscriptions.NewDefaultClient()
	requested.Subscribe(e.Subscriptions...)
	for topic, options := range requested.Subscriptions() {
		if !strings.HasPrefix(topic, "rt_metrics") {
			continue
		}
		if !strings.HasPrefix(topic+"?", "rt_metrics?") {
			return e.NotFoundError("", nil)
		}
		system, err := sm.GetSystem(options.Query["system"])
		if err != nil || !system.HasUser(e.App, e.Auth) {
			return e.NotFoundError("", nil)
		}
	}
	// after e.Next() is the result of the subscribe request
	err := e.Next()
	// Reconcile against the client's committed state whether or not the
	// request succeeded, so rejected and discarded clients don't leak entries.
	sm.syncClientRealtimeSubscriptions(e.Client)
	return err
}

// syncClientRealtimeSubscriptions reconciles sm.activeSubscriptions with the
// realtime topics the client is currently subscribed to. Each client is counted
// once per system, regardless of how many topics it holds for that system.
func (sm *SystemManager) syncClientRealtimeSubscriptions(client subscriptions.Client) {
	sm.realtimeMutex.Lock()
	defer sm.realtimeMutex.Unlock()

	clientID := client.Id()
	if client.IsDiscarded() {
		sm.removeClientRealtimeSubscriptionsLocked(clientID)
		return
	}

	desired := make(map[string]struct{})
	for _, options := range client.Subscriptions("rt_metrics?") {
		if systemID := options.Query["system"]; systemID != "" {
			desired[systemID] = struct{}{}
		}
	}

	if sm.activeSubscriptions == nil {
		sm.activeSubscriptions = make(map[string]*subscriptionInfo)
	}

	for systemID, info := range sm.activeSubscriptions {
		if _, keep := desired[systemID]; keep {
			continue
		}
		delete(info.clients, clientID)
		if len(info.clients) == 0 {
			delete(sm.activeSubscriptions, systemID)
		}
	}
	for systemID := range desired {
		info, ok := sm.activeSubscriptions[systemID]
		if !ok {
			info = &subscriptionInfo{clients: make(map[string]struct{})}
			sm.activeSubscriptions[systemID] = info
		}
		if info.clients == nil {
			info.clients = make(map[string]struct{})
		}
		info.clients[clientID] = struct{}{}
	}

	if len(sm.activeSubscriptions) > 0 {
		if !sm.realtimeWorkerRun {
			sm.realtimeWorkerRun = true
			stop := make(chan struct{})
			sm.realtimeWorkerStop = stop
			go sm.startRealtimeWorker(stop)
		}
	} else if sm.realtimeWorkerRun {
		sm.stopRealtimeWorkerLocked()
	}
}

// removeClientRealtimeSubscriptions removes a disconnected client from every
// active realtime subscription and stops the worker if none remain.
func (sm *SystemManager) removeClientRealtimeSubscriptions(clientID string) {
	sm.realtimeMutex.Lock()
	defer sm.realtimeMutex.Unlock()
	sm.removeClientRealtimeSubscriptionsLocked(clientID)
}

func (sm *SystemManager) removeClientRealtimeSubscriptionsLocked(clientID string) {
	for systemID, info := range sm.activeSubscriptions {
		delete(info.clients, clientID)
		if len(info.clients) == 0 {
			delete(sm.activeSubscriptions, systemID)
		}
	}
	if len(sm.activeSubscriptions) == 0 {
		sm.stopRealtimeWorkerLocked()
	}
}

// stopRealtimeWorker stops the current worker generation, if any.
func (sm *SystemManager) stopRealtimeWorker() {
	sm.realtimeMutex.Lock()
	defer sm.realtimeMutex.Unlock()
	sm.stopRealtimeWorkerLocked()
}

func (sm *SystemManager) stopRealtimeWorkerLocked() {
	if !sm.realtimeWorkerRun {
		return
	}
	close(sm.realtimeWorkerStop)
	sm.realtimeWorkerStop = nil
	sm.realtimeWorkerRun = false
}

// startRealtimeWorker runs the main loop for fetching realtime data from agents.
// It continuously fetches system data and broadcasts it to subscribed clients via WebSocket.
func (sm *SystemManager) startRealtimeWorker(stop <-chan struct{}) {
	sm.fetchRealtimeDataAndNotify()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			sm.fetchRealtimeDataAndNotify()
		}
	}
}

// fetchRealtimeDataAndNotify fetches realtime data for all active subscriptions and notifies the clients.
func (sm *SystemManager) fetchRealtimeDataAndNotify() {
	for _, fetch := range sm.claimRealtimeFetches() {
		system, err := sm.GetSystem(fetch.systemID)
		if err != nil {
			sm.finishRealtimeFetch(fetch)
			continue
		}
		go func(fetch realtimeFetch) {
			defer sm.finishRealtimeFetch(fetch)
			data, err := system.fetchDataFromAgent(common.DataRequestOptions{CacheTimeMs: 1000})
			if err != nil {
				return
			}
			bytes, err := marshalRealtimeData(data)
			if err == nil {
				_ = sm.notify(sm.hub, system, bytes)
			}
		}(fetch)
	}
}

// claimRealtimeFetches takes a stable snapshot and marks each selected system as
// in flight. Slow agents are skipped on later ticks until their fetch completes.
func (sm *SystemManager) claimRealtimeFetches() []realtimeFetch {
	sm.realtimeMutex.Lock()
	defer sm.realtimeMutex.Unlock()

	fetches := make([]realtimeFetch, 0, len(sm.activeSubscriptions))
	for systemID, info := range sm.activeSubscriptions {
		if info.fetching {
			continue
		}
		info.fetching = true
		fetches = append(fetches, realtimeFetch{
			systemID: systemID,
			info:     info,
		})
	}
	return fetches
}

func (sm *SystemManager) finishRealtimeFetch(fetch realtimeFetch) {
	sm.realtimeMutex.Lock()
	defer sm.realtimeMutex.Unlock()
	// A subscription may have been removed and recreated while the old request
	// was running. Only release the exact entry claimed by this request.
	if info := sm.activeSubscriptions[fetch.systemID]; info == fetch.info {
		info.fetching = false
	}
}

// marshalRealtimeData marshals combined agent data for a realtime broadcast, converting
// per-monitor results and Proxmox guests into the metric shapes the frontend charts expect.
func marshalRealtimeData(data *system.CombinedData) ([]byte, error) {
	var monitorStats map[string]monitor.Stats
	if len(data.Monitors) > 0 {
		monitorStats = make(map[string]monitor.Stats, len(data.Monitors))
		for id, result := range data.Monitors {
			monitorStats[id] = monitor.Stats{}.FromResult(result)
		}
	}
	var pveStats []proxmox.GuestStats
	if len(data.Proxmox) > 0 {
		pveStats = proxmox.RunningStats(data.Proxmox)
	}
	return json.Marshal(struct {
		*system.CombinedData
		Monitors map[string]monitor.Stats `json:"Monitors"`
		Proxmox  []proxmox.GuestStats     `json:"pve,omitempty"`
	}{data, monitorStats, pveStats})
}

// notify broadcasts realtime data for the system to every client subscribed to
// it, on each of that client's matching topics (clients may hold several with
// different options). Custom topics bypass collection rules, so check current
// access for every recipient, including clients whose authentication or
// membership was revoked.
func (sm *SystemManager) notify(app core.App, system *System, data []byte) error {
	shareAll, _ := utils.GetEnv("SHARE_ALL_SYSTEMS")
	members := make(map[string]struct{})
	if shareAll != "true" {
		// Refresh once per broadcast so membership changes take effect on the
		// next update without querying the database for every recipient.
		var recordData struct{ Users string }
		if err := app.DB().NewQuery("SELECT users FROM systems WHERE id={:id}").
			Bind(dbx.Params{"id": system.Id}).One(&recordData); err != nil {
			return err
		}
		var userIDs []string
		if err := json.Unmarshal([]byte(recordData.Users), &userIDs); err != nil {
			return err
		}
		for _, id := range userIDs {
			members[id] = struct{}{}
		}
	}
	for _, client := range app.SubscriptionsBroker().Clients() {
		var topics []string
		for topic, options := range client.Subscriptions("rt_metrics?") {
			if options.Query["system"] == system.Id {
				topics = append(topics, topic)
			}
		}
		if len(topics) == 0 {
			continue
		}
		auth, _ := client.Get(apis.RealtimeClientAuthKey).(*core.Record)
		if auth == nil {
			continue
		}
		if _, member := members[auth.Id]; shareAll != "true" && !member {
			continue
		}
		for _, topic := range topics {
			sm.sendRealtimeMessage(client, subscriptions.Message{Name: topic, Data: data})
		}
	}
	return nil
}

// sendRealtimeMessage delivers a message without blocking the caller. Send waits until
// the client reads, so a stalled connection would otherwise hold up every other client.
// Messages are dropped while the client's previous one is still waiting.
func (sm *SystemManager) sendRealtimeMessage(client subscriptions.Client, message subscriptions.Message) {
	key := realtimeSend{clientID: client.Id(), subscription: message.Name}
	if _, sending := sm.realtimeSends.LoadOrStore(key, struct{}{}); sending {
		return
	}
	go func() {
		defer sm.realtimeSends.Delete(key)
		// returns once the client reads the message or disconnects
		client.Send(message)
	}()
}
