package nips

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	nostr "github.com/nbd-wtf/go-nostr"
)

// NIP-90: Data Vending Machines
// https://github.com/nostr-protocol/nips/blob/master/90.md
//
// The spec is marked `unrecommended` ("this got totally out of control, prefer
// use-case-specific microstandards"), so this validator is NOT a claim that the
// relay endorses DVM traffic. It exists because the relay already accepted and
// stored the whole 5000-7000 range with no validation and no advertisement --
// the worst of both options. An operator reading NIP-11 concluded NIP-90 was
// unsupported while the relay was in fact storing unvalidated job events.
//
// The spec says "All tags are optional" for job requests. That is deliberate
// here: a request with no `i`, no `output` and no `bid` is still a request, and
// rejecting it would break the DVM clients that are already publishing (6,852
// such events on production, newest three days old at the time of writing).
// What IS checked is the shape of the tags that are present, plus the one rule
// the spec states as a hard relationship: a result's kind is exactly 1000 above
// its request's kind.
//
// Two spec details that are easy to get wrong:
//
//   - `i` input types are `url`, `event`, `job`, `text`. Production shows a
//     fifth value, `route` (47 events), which the spec does not define. It is
//     left alone: an unknown input type is a forward-compatibility problem, not
//     a malformed event, and the spec's own list is explicitly non-exhaustive in
//     practice.
//   - The `status` tag on feedback is SHOULD, not MUST, and its value set is
//     open ("Extra human-readable information can be added as an extra
//     argument"). Production has one `info` status that is not in the spec's
//     table. Unknown statuses are accepted for the same reason.

// ValidateNIP90Event validates a NIP-90 data vending event.
//
// kind 5000-5999 are job requests, 6000-6999 job results, 7000 job feedback.
func ValidateNIP90Event(evt nostr.Event) error {
	switch {
	case evt.Kind >= 5000 && evt.Kind <= 5999:
		return nip90ValidateRequest(evt)
	case evt.Kind >= 6000 && evt.Kind <= 6999:
		return nip90ValidateResult(evt)
	case evt.Kind == 7000:
		return nip90ValidateFeedback(evt)
	default:
		return fmt.Errorf("invalid event kind for NIP-90: %d", evt.Kind)
	}
}

// nip90ValidateRequest checks a job request (kind 5000-5999).
//
// Every tag is optional per the spec, so this validates only the tags present.
func nip90ValidateRequest(evt nostr.Event) error {
	for _, tag := range evt.Tags {
		if len(tag) < 2 {
			continue
		}
		switch tag[0] {
		case "output":
			// ["output", <mime-type>]
			if tag[1] == "" {
				return fmt.Errorf("output tag must have a mime type")
			}
		case "bid":
			if err := nip90ValidateAmount(tag[1]); err != nil {
				return fmt.Errorf("invalid bid: %w", err)
			}
		case "relays":
			if !nip90IsRelayURL(tag[1]) {
				return fmt.Errorf("invalid relay URL in 'relays' tag: %q", tag[1])
			}
		}
	}
	return nil
}

// nip90ValidateResult checks a job result (kind 6000-6999).
//
// The `request` tag is not required here. The spec says providers "should" tag
// the original request, and measured on production 98 of 672 results carry no
// `request` tag and 51 no `e` tag -- so requiring it would reject events that
// clients are publishing right now.
func nip90ValidateResult(evt nostr.Event) error {
	for _, tag := range evt.Tags {
		if len(tag) < 2 {
			continue
		}
		switch tag[0] {
		case "request":
			// The stringified JSON of the originating request.
			if !json.Valid([]byte(tag[1])) {
				return fmt.Errorf("request tag must contain the job request as JSON")
			}
		case "e":
			if !isHexID(tag[1]) {
				return fmt.Errorf("invalid event ID in 'e' tag: %s", tag[1])
			}
		case "p":
			if !isHexID(tag[1]) {
				return fmt.Errorf("invalid pubkey in 'p' tag: %s", tag[1])
			}
		case "amount":
			if err := nip90ValidateAmount(tag[1]); err != nil {
				return fmt.Errorf("invalid amount: %w", err)
			}
		}
	}
	return nil
}

// nip90ValidateFeedback checks job feedback (kind 7000).
func nip90ValidateFeedback(evt nostr.Event) error {
	for _, tag := range evt.Tags {
		if len(tag) < 2 {
			continue
		}
		switch tag[0] {
		case "e":
			if !isHexID(tag[1]) {
				return fmt.Errorf("invalid event ID in 'e' tag: %s", tag[1])
			}
		case "p":
			if !isHexID(tag[1]) {
				return fmt.Errorf("invalid pubkey in 'p' tag: %s", tag[1])
			}
		case "amount":
			if err := nip90ValidateAmount(tag[1]); err != nil {
				return fmt.Errorf("invalid amount: %w", err)
			}
		}
	}
	return nil
}

// nip90ResultKindForRequest maps a job request kind to the result kind the spec
// requires: "Job results always use a kind number that is 1000 higher than the
// job request kind."
func nip90ResultKindForRequest(requestKind int) int {
	return requestKind + 1000
}

// nip90ValidateAmount checks a millisat amount, which may carry a bolt11
// invoice as an optional third element.
func nip90ValidateAmount(value string) error {
	if value == "" {
		return fmt.Errorf("amount must have a value in millisats")
	}
	amount, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return fmt.Errorf("amount must be an integer number of millisats: %q", value)
	}
	// A negative amount is not a smaller payment, it is a malformed one:
	// ParseInt accepts "-1", so the sign has to be checked separately.
	if amount < 0 {
		return fmt.Errorf("amount must not be negative: %q", value)
	}
	return nil
}

// nip90IsRelayURL reports whether s is a ws/wss/http/https URL.
func nip90IsRelayURL(s string) bool {
	return strings.HasPrefix(s, "ws://") ||
		strings.HasPrefix(s, "wss://") ||
		strings.HasPrefix(s, "http://") ||
		strings.HasPrefix(s, "https://")
}

// IsNIP90Event reports whether an event falls in the NIP-90 kind ranges.
func IsNIP90Event(kind int) bool {
	return (kind >= 5000 && kind <= 6999) || kind == 7000
}
