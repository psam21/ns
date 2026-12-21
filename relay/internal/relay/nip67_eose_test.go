package relay

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	nostr "github.com/nbd-wtf/go-nostr"
	"github.com/psam21/ns/relay/internal/relay/nips"
	"golang.org/x/time/rate"
)

// readJSON reads one message from the client end of the socket pair and decodes
// it into a generic slice, so assertions can index EOSE positionally the way a
// real client does.
func readJSON(t *testing.T, client *websocket.Conn) []interface{} {
	t.Helper()

	type result struct {
		msg []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		_, msg, err := client.ReadMessage()
		ch <- result{msg, err}
	}()

	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("read message: %v", r.err)
		}
		var decoded []interface{}
		if err := json.Unmarshal(r.msg, &decoded); err != nil {
			t.Fatalf("decode %q: %v", r.msg, err)
		}
		return decoded
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a message")
		return nil
	}
}

// eoseHints reads one frame and asserts it is an EOSE for subID, returning its
// hint array.
func eoseHints(t *testing.T, client *websocket.Conn, subID string) []interface{} {
	t.Helper()

	frame := readJSON(t, client)
	if len(frame) < 2 || frame[0] != "EOSE" {
		t.Fatalf("expected an EOSE frame, got %v", frame)
	}
	if frame[1] != subID {
		t.Fatalf("EOSE subscription id = %v, want %q", frame[1], subID)
	}
	if len(frame) < 3 {
		return nil
	}
	hints, ok := frame[2].([]interface{})
	if !ok {
		t.Fatalf("EOSE third element is %T, want an array", frame[2])
	}
	return hints
}

func containsHint(hints []interface{}, want string) bool {
	for _, h := range hints {
		if s, ok := h.(string); ok && s == want {
			return true
		}
	}
	return false
}

// TestEOSEWireHintsMatchSubscriptionState drives the real sendEOSE over a real
// websocket and asserts the serialized hint array.
//
// processSubscription itself cannot be driven here: it returns before EOSE when
// the database handle is nil, which is always the case in a unit test. The
// decision under test is eoseHintsFor and the wire format is sendEOSE, so the
// two are composed directly -- which is exactly how processSubscription uses
// them.
func TestEOSEWireHintsMatchSubscriptionState(t *testing.T) {
	tests := []struct {
		name          string
		subID         string
		authenticated bool
		filter        nostr.Filter
		wantAuth      bool
	}{
		{
			// A kind-less filter can match the NIP-17 kinds the relay withholds
			// from unauthenticated clients, which is the only reachable case with
			// something to unlock: naming a gated kind is rejected with CLOSED
			// auth-required before EOSE.
			name:     "unauthenticated kind-less filter",
			subID:    "sub-gated",
			filter:   nostr.Filter{Limit: 10},
			wantAuth: true,
		},
		{
			name:          "authenticated kind-less filter",
			subID:         "sub-authed",
			authenticated: true,
			filter:        nostr.Filter{Limit: 10},
			wantAuth:      false,
		},
		{
			name:     "unauthenticated non-gated filter",
			subID:    "sub-notes",
			filter:   nostr.Filter{Kinds: []int{1}, Limit: 10},
			wantAuth: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn, client := newTestConnection(t, context.Background())
			conn.authChallenge = "test-challenge"
			// sendEOSE goes through SendMessage, which applies the outbound rate
			// limiter; a nil limiter panics. A generous limiter keeps the test
			// about hints rather than throttling.
			conn.limiter = rate.NewLimiter(rate.Inf, 1000)
			if tt.authenticated {
				conn.authedPubkeys["deadbeef"] = time.Now().Add(AuthTTL)
			}

			go conn.sendEOSE(conn.eventCtx, tt.subID, conn.eoseHintsFor(tt.filter)...)

			hints := eoseHints(t, client, tt.subID)
			if got := containsHint(hints, nips.EOSEHintAuth); got != tt.wantAuth {
				t.Errorf("hints = %v, auth hint present = %v, want %v",
					hints, got, tt.wantAuth)
			}
			// "finish" must survive every case: it is the only hint this relay
			// emitted before NIP-67, so losing it would silently change the
			// meaning of every EOSE for existing clients.
			if !containsHint(hints, nips.EOSEHintFinish) {
				t.Errorf("hints = %v, want it to still contain %q",
					hints, nips.EOSEHintFinish)
			}
		})
	}
}
