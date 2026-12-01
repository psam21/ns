// Package nips contains NIP implementations. This file implements the hint
// vocabulary of NIP-67 ("EOSE Completeness Hint").
//
// NIP-67 is advertised in the relay's supported_nips registry, and sendEOSE
// already emits a hint array, but until now the only hint ever sent was
// "finish". This file holds the hint values and the one decision that is not
// purely mechanical: whether a subscription has stored events the client
// cannot currently read.
package nips

// NIP-67 hint values. Clients MUST ignore unknown values, so appending one is
// backward compatible with clients that predate this NIP.
const (
	// EOSEHintFinish states the relay has sent every stored event matching the
	// subscription's filters, so the client SHOULD NOT paginate further.
	EOSEHintFinish = "finish"

	// EOSEHintMore states the relay holds more matching stored events than it
	// sent, so the client SHOULD paginate.
	EOSEHintMore = "more"

	// EOSEHintAuth states the relay may have more matching stored events if the
	// client authenticates with NIP-42 AUTH. NIP-67 requires the AUTH challenge
	// to have been sent before the EOSE carrying this hint; HandleMessages sends
	// it at connection start, before any REQ can be processed.
	EOSEHintAuth = "auth"
)

// AuthGatedKinds are the event kinds whose stored events the relay only
// discloses to an authenticated client (NIP-17 DMs, gift wraps and seals).
//
// A filter naming one of these kinds is rejected with CLOSED auth-required
// before it ever reaches the stored-event query, so the "auth" hint cannot be
// attached there. What remains reachable is a filter that does NOT name them
// but can still match them -- one with no `kinds` at all, or one that lists
// gated kinds alongside others. Those queries succeed and silently omit every
// gated event, which is exactly the ambiguity the hint exists to remove.
var AuthGatedKinds = map[int]bool{
	4:    true, // NIP-04 encrypted direct message
	14:   true, // NIP-17 private direct message
	15:   true, // NIP-17 file message
	1059: true, // NIP-59 gift wrap
}

// IsAuthGatedKind reports whether kind is only disclosed to authenticated
// clients.
func IsAuthGatedKind(kind int) bool {
	return AuthGatedKinds[kind]
}

// FilterMayMatchAuthGatedEvents reports whether f can match stored events the
// relay withholds from unauthenticated clients.
//
// The rule is deliberately about what a filter can match, not about what it
// explicitly names:
//
//   - A filter with no `kinds` matches every kind, so it matches gated events.
//   - A filter listing a gated kind is rejected earlier with CLOSED
//     auth-required and never reaches EOSE, so it is not reported here.
//   - A filter listing only non-gated kinds cannot match a gated event.
func FilterMayMatchAuthGatedEvents(kinds []int) bool {
	if len(kinds) == 0 {
		return true
	}
	for _, kind := range kinds {
		if IsAuthGatedKind(kind) {
			return true
		}
	}
	return false
}

// EOSEHintsForSubscription builds the NIP-67 hint array for a completed
// stored-event query.
//
// authenticated and mayMatchGated are independent inputs on purpose: a client
// that has authenticated has nothing to unlock, so it never gets the "auth"
// hint even when the filter could match gated events.
//
// "finish" is always present, which preserves the existing behavior every
// current client already depends on.
func EOSEHintsForSubscription(authenticated, mayMatchGated bool) []string {
	hints := make([]string, 0, 2)
	if !authenticated && mayMatchGated {
		hints = append(hints, EOSEHintAuth)
	}
	return append(hints, EOSEHintFinish)
}
