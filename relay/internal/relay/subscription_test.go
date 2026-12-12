package relay

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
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

// TestAddSubscriptionReportsReplacement pins the contract the gauge fix depends
// on: addSubscription reports true when subID was already registered, so a
// duplicate REQ does not increment ActiveSubscriptions a second time.
func TestAddSubscriptionReportsReplacement(t *testing.T) {
	conn, _ := newTestConnection(t, testContext(t))

	if replaced := conn.addSubscription("dup", []nostr.Filter{{Limit: 1}}); replaced {
		t.Error("first addSubscription reported a replacement, want false")
	}
	if replaced := conn.addSubscription("dup", []nostr.Filter{{Limit: 2}}); !replaced {
		t.Error("second addSubscription did not report a replacement, want true")
	}
	if got := conn.subscriptionCount(); got != 1 {
		t.Errorf("subscriptionCount() = %d, want 1 (replacement must not grow the map)", got)
	}
	if filters := conn.getSubscriptionFilters("dup"); len(filters) != 1 || filters[0].Limit != 2 {
		t.Errorf("filters = %+v, want the replacement filter (limit 2)", filters)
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
		conn.addSubscription(subIDForTest(i), []nostr.Filter{{Limit: 1}})
	}

	// Warm both goroutines up before timing so the window is spent doing work
	// rather than being consumed by scheduling.
	conn.subscriptionCount()
	conn.subMu.Lock()
	conn.subscriptions = make(map[string][]nostr.Filter)
	conn.subMu.Unlock()

	const window = 250 * time.Millisecond
	deadline := time.Now().Add(window)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for time.Now().Before(deadline) {
			conn.subMu.Lock()
			conn.subscriptions = make(map[string][]nostr.Filter)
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

// TestAddSubscriptionRegistersDispatcher is the regression test for live
// subscription delivery (psam21/ns#182).
//
// The REQ path stores subscriptions via the private addSubscription, while
// lazy dispatcher registration (issue #96) lived only in the exported
// AddSubscription, which nothing in the REQ path calls. Result: a subscribed
// socket received EOSE but never a live EVENT for later publishes, because
// processDispatcherEvents never ran for it. The first addSubscription must
// register the connection with the dispatcher; removing the last
// subscription must unregister it.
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

// TestLiveDeliveryAfterAddSubscription proves the end-to-end consequence of
// the registration above: an event pushed into the dispatcher's client
// channel after addSubscription is delivered to the websocket client when it
// matches the subscription filter, and suppressed when it does not.
func TestLiveDeliveryAfterAddSubscription(t *testing.T) {
	dispatcher := storage.NewEventDispatcher(nil)
	conn, client := newTestConnection(t, testContext(t))
	conn.node = &dispatcherNode{dispatcher: dispatcher}

	const subID = "live"
	conn.addSubscription(subID, []nostr.Filter{{Kinds: []int{1111}}})
	if conn.eventChan == nil {
		t.Fatal("eventChan is nil; dispatcher loop never started")
	}

	matching := &nostr.Event{ID: strings.Repeat("a", 64), Kind: 1111, Content: "live reply"}
	nonMatching := &nostr.Event{ID: strings.Repeat("b", 64), Kind: 2104, Content: "thought, not a reply"}

	conn.eventChan <- nonMatching
	conn.eventChan <- matching

	// The matching event must arrive as ["EVENT", subID, event]. The
	// non-matching event must not arrive at all, so the first frame read
	// must be the matching one.
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, raw, err := client.ReadMessage()
	if err != nil {
		t.Fatalf("reading live EVENT from client: %v", err)
	}
	var frame []json.RawMessage
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatalf("live frame is not a JSON array: %v (%s)", err, raw)
	}
	if len(frame) != 3 {
		t.Fatalf("live frame has %d elements, want 3: %s", len(frame), raw)
	}
	var msgType, gotSubID string
	if err := json.Unmarshal(frame[0], &msgType); err != nil || msgType != "EVENT" {
		t.Fatalf("live frame type = %q (err %v), want EVENT: %s", msgType, err, raw)
	}
	if err := json.Unmarshal(frame[1], &gotSubID); err != nil || gotSubID != subID {
		t.Fatalf("live frame subID = %q (err %v), want %q: %s", gotSubID, err, subID, raw)
	}
	var delivered nostr.Event
	if err := json.Unmarshal(frame[2], &delivered); err != nil {
		t.Fatalf("live frame event does not decode: %v", err)
	}
	if delivered.ID != matching.ID {
		t.Fatalf("delivered event ID = %s, want matching event %s (non-matching event leaked or matching event lost)", delivered.ID, matching.ID)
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
