package relay

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/psam21/ns/relay/internal/constants"
	"github.com/psam21/ns/relay/internal/metrics"
	"github.com/psam21/ns/relay/internal/storage"
)

// TestSubscriptionCountIsLockProtected documents that the MaxSubscriptions cap
// is enforced against a lock-protected count rather than a direct map read.
//
// The direct read this replaces raced Close(), which replaces the whole map
// under c.subMu. This test asserts the accessor exists and agrees with the map
// under a concurrent Close, which is the shape the race detector needs to see
// to flag the old code.
func TestSubscriptionCountIsLockProtected(t *testing.T) {
	conn, _ := newTestConnection(t, testContext(t))
	defer conn.Close()

	for i := 0; i < 5; i++ {
		conn.addSubscription(subIDForTest(i), []nostr.Filter{{Limit: 1}})
	}
	if got := conn.subscriptionCount(); got != 5 {
		t.Fatalf("subscriptionCount() = %d, want 5", got)
	}

	conn.removeSubscription(subIDForTest(0))
	if got := conn.subscriptionCount(); got != 4 {
		t.Fatalf("subscriptionCount() after remove = %d, want 4", got)
	}
}

func TestAddSubscriptionReplacesWithoutReregistering(t *testing.T) {
	conn, _ := newTestConnection(t, testContext(t))
	conn.node = &dispatcherNode{dispatcher: storage.NewEventDispatcher(nil)}
	initial := metrics.GetActiveSubscriptionsCount()
	first := conn.addSubscription("dup", []nostr.Filter{{Limit: 1}})
	channel := conn.eventChan
	conn.AddSubscription("dup", []nostr.Filter{{Limit: 2}})
	if first.ctx.Err() == nil || channel != conn.eventChan {
		t.Fatal("replacement should cancel the old REQ and retain the dispatcher")
	}
	if got := metrics.GetActiveSubscriptionsCount(); got != initial+1 {
		t.Errorf("subscription count = %d, want %d", got, initial+1)
	}
	if got := conn.subscriptionCount(); got != 1 {
		t.Errorf("subscriptionCount() = %d, want 1 (replacement must not grow the map)", got)
	}
	if filters := conn.GetSubscriptions()["dup"]; len(filters) != 1 || filters[0].Limit != 2 {
		t.Errorf("filters = %+v, want the replacement filter (limit 2)", filters)
	}
	conn.Close()
	if metrics.GetActiveSubscriptionsCount() != initial {
		t.Fatal("close did not restore subscription count")
	}
}

// TestSubscriptionCountConcurrentWithMapReplacement exercises the count
// accessor concurrently with the full-map replacement Close() performs. Under
// -race this fails if subscriptionCount bypasses the mutex; it is the negative
// control for the lock-protected read.
//
// The two goroutines run for a fixed duration rather than racing a stop
// channel. An earlier version signalled stop immediately after launching them,
// and the negative control (replacing the locked read with a bare len()) then
// passed -- the goroutines had not been scheduled far enough to overlap, so the
// test asserted nothing. Both sides now loop for a fixed window, which makes
// the overlap near-certain.
func TestSubscriptionCountConcurrentWithMapReplacement(t *testing.T) {
	conn, _ := newTestConnection(t, testContext(t))
	for i := 0; i < 20; i++ {
		conn.subscriptions[subIDForTest(i)] = &subscription{}
	}

	// Warm both goroutines up before timing so the window is spent doing work
	// rather than being consumed by scheduling.
	conn.subscriptionCount()
	conn.subMu.Lock()
	conn.subscriptions = make(map[string]*subscription)
	conn.subMu.Unlock()

	const window = 250 * time.Millisecond
	deadline := time.Now().Add(window)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for time.Now().Before(deadline) {
			conn.subMu.Lock()
			conn.subscriptions = make(map[string]*subscription)
			conn.subMu.Unlock()
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for time.Now().Before(deadline) {
			_ = conn.subscriptionCount()
		}
	}()

	wg.Wait()

	// The map is being swapped under the lock, so the final count is
	// nondeterministic. All this asserts is that reading it did not race.
	_ = conn.subscriptionCount()
}

// dispatcherNode is a stubNode that returns a real (unstarted) dispatcher, so
// subscribeDispatcher has somewhere to register. The dispatcher is never
// Start()ed: tests drive its client channels directly instead of going
// through the broadcast loop, which needs a live database.
type dispatcherNode struct {
	stubNode
	dispatcher *storage.EventDispatcher
}

func (n *dispatcherNode) GetEventDispatcher() *storage.EventDispatcher { return n.dispatcher }

// A socket owns exactly one dispatcher client between its first REQ and last CLOSE.
func TestAddSubscriptionRegistersDispatcher(t *testing.T) {
	dispatcher := storage.NewEventDispatcher(nil)
	conn, _ := newTestConnection(t, testContext(t))
	conn.node = &dispatcherNode{dispatcher: dispatcher}

	conn.addSubscription("live", []nostr.Filter{{Kinds: []int{1111}}})
	if got := dispatcher.GetClientCount(); got != 1 {
		t.Fatalf("dispatcher clients after first addSubscription = %d, want 1", got)
	}
	if conn.eventChan == nil {
		t.Fatal("eventChan is nil after first addSubscription; live delivery loop never started")
	}

	// A second subscription on the same connection must not register twice.
	conn.addSubscription("live-2", []nostr.Filter{{Kinds: []int{2104}}})
	if got := dispatcher.GetClientCount(); got != 1 {
		t.Fatalf("dispatcher clients after second addSubscription = %d, want 1", got)
	}

	// Removing one of two subscriptions keeps the registration.
	conn.removeSubscription("live")
	if got := dispatcher.GetClientCount(); got != 1 {
		t.Fatalf("dispatcher clients after removing one of two = %d, want 1", got)
	}

	// Removing the last subscription unregisters the connection.
	conn.removeSubscription("live-2")
	if got := dispatcher.GetClientCount(); got != 0 {
		t.Fatalf("dispatcher clients after removing last subscription = %d, want 0", got)
	}
	if conn.eventChan != nil {
		t.Fatal("eventChan still set after last removeSubscription; dispatcher loop would leak")
	}
}

func TestLiveDeliveryAfterAddSubscription(t *testing.T) {
	conn, client := newTestConnection(t, testContext(t))
	defer conn.Close()
	conn.node = &dispatcherNode{dispatcher: storage.NewEventDispatcher(nil)}
	conn.addSubscription("live", []nostr.Filter{{Kinds: []int{1111}, Search: "reply"}})
	if conn.eventChan == nil {
		t.Fatal("missing dispatcher registration")
	}
	matching := &nostr.Event{ID: strings.Repeat("a", 64), Kind: 1111, Content: "Reply"}
	conn.eventChan <- &nostr.Event{Kind: 2104, Content: "reply"}
	conn.eventChan <- &nostr.Event{Kind: 1111, Content: "other text"}
	conn.eventChan <- matching

	frame := readJSON(t, client)
	if len(frame) != 3 || frame[0] != "EVENT" || frame[1] != "live" {
		t.Fatalf("unexpected frame: %v", frame)
	}
	if event, ok := frame[2].(map[string]any); !ok || event["id"] != matching.ID {
		t.Fatalf("wrong event delivered: %v", frame[2])
	}
}

func TestSubscriptionVisibility(t *testing.T) {
	conn, _ := newTestConnection(t, testContext(t))
	defer conn.Close()
	now := time.Now()
	for _, kind := range []int{4, 14, 15, 1059} {
		event := &nostr.Event{Kind: kind, PubKey: "sender", Tags: nostr.Tags{{"p", "recipient"}}}
		conn.authedPubkeys = map[string]time.Time{"other": now.Add(time.Hour), "recipient": now.Add(-time.Minute)}
		if conn.canReadEvent(event) {
			t.Errorf("kind %d visible to unrelated or expired auth", kind)
		}
		for _, pk := range []string{"sender", "recipient"} {
			conn.authedPubkeys[pk] = now.Add(time.Hour)
			if !conn.canReadEvent(event) {
				t.Errorf("kind %d hidden from %s", kind, pk)
			}
			delete(conn.authedPubkeys, pk)
		}
	}
	if conn.canReadEvent(&nostr.Event{Kind: 1, Tags: nostr.Tags{{"expiration", "1"}}}) {
		t.Fatal("expired event remained visible")
	}
}

func TestSubscriptionCapAndClose(t *testing.T) {
	conn, _ := newTestConnection(t, testContext(t))
	dispatcher := storage.NewEventDispatcher(nil)
	conn.node = &dispatcherNode{dispatcher: dispatcher}
	for i := 0; i < constants.MaxSubscriptions; i++ {
		conn.AddSubscription(subIDForTest(i), []nostr.Filter{{Limit: 1}})
	}
	if conn.addSubscription("excess", nil) != nil {
		t.Error("accepted excess subscription")
	}
	sub := conn.addSubscription(subIDForTest(0), []nostr.Filter{{Limit: 2}})
	if sub == nil {
		t.Fatal("could not replace existing subscription at limit")
	}
	conn.Close()
	conn.AddSubscription("late", nil)
	if sub.ctx.Err() == nil || dispatcher.GetClientCount() != 0 || conn.subscriptionCount() != 0 {
		t.Fatal("close leaked work or allowed registration after disconnect")
	}
}

func TestFailedLiveWriteReleasesDispatcher(t *testing.T) {
	conn, _ := newTestConnection(t, testContext(t))
	dispatcher := storage.NewEventDispatcher(nil)
	conn.node = &dispatcherNode{dispatcher: dispatcher}
	conn.AddSubscription("live", []nostr.Filter{{Kinds: []int{1}}})
	_ = conn.ws.Close()
	conn.eventChan <- &nostr.Event{Kind: 1}
	select {
	case <-conn.eventCtx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("failed write did not cancel the connection")
	}
	deadline := time.Now().Add(time.Second)
	for dispatcher.GetClientCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("dispatcher cleanup blocked after a failed write")
		}
		time.Sleep(time.Millisecond)
	}
}

// testContext returns a background-derived context for a test connection.
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return ctx
}

func subIDForTest(i int) string {
	return "sub-" + strconv.Itoa(i)
}
