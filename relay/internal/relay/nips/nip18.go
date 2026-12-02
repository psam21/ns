package nips

import (
	"fmt"
	"strings"

	nostr "github.com/nbd-wtf/go-nostr"
)

// NIP-18: Reposts
// https://github.com/nostr-protocol/nips/blob/master/18.md
//
// A kind 6 repost signals that a kind 1 note is worth reading; kind 16 is the
// generic form for any other kind. The spec is explicit:
//
//	The repost event MUST include an `e` tag with the `id` of the note that is
//	being reposted. That tag MUST include a relay URL as its third entry to
//	indicate where it can be fetched.
//
// The relay URL is not decorative: it is how a client that never saw the
// original event learns where to fetch it.
//
// This rule is violated by most stored reposts -- measured on production, 96,446
// `e` tags have an empty third element and 7,500 have no third element at all,
// against 19,472 that carry a URL. The validator is therefore wired in
// warn-first: it reports the violation without rejecting, so repost-heavy
// clients keep working while the real rate is measured.

const (
	// KindRepost is the NIP-18 kind 1 repost kind.
	KindRepost = 6

	// KindGenericRepost is the NIP-18 generic repost kind.
	KindGenericRepost = 16
)

// ValidateNIP18Event validates a kind 6 or kind 16 repost.
func ValidateNIP18Event(evt nostr.Event) error {
	switch evt.Kind {
	case KindRepost, KindGenericRepost:
	default:
		return fmt.Errorf("invalid event kind: expected %d or %d, got %d",
			KindRepost, KindGenericRepost, evt.Kind)
	}

	hasE := false
	for _, tag := range evt.Tags {
		if len(tag) == 0 {
			continue
		}
		switch tag[0] {
		case "e":
			hasE = true
			if len(tag) < 2 || !isHexOfLength(tag[1], 64) {
				return fmt.Errorf("repost e tag must have a 64-character event id: %v", tag)
			}
			// The spec's MUST: a relay URL as the third entry.
			if len(tag) < 3 || strings.TrimSpace(tag[2]) == "" {
				return fmt.Errorf("repost e tag must include a relay URL as its third entry")
			}
			if !isRelayURL(tag[2]) {
				return fmt.Errorf("repost e tag relay URL must be ws, wss, http or https: %q", tag[2])
			}
		case "p":
			// SHOULD-level: validate the format when present, do not require it.
			if len(tag) < 2 || !isHexOfLength(tag[1], 64) {
				return fmt.Errorf("repost p tag must have a 64-character pubkey: %v", tag)
			}
		case "q":
			// Reuse the NIP-53 quote-tag validator rather than keeping a
			// second copy of the syntax rules that would drift from it.
			if err := validateQuoteTag(tag); err != nil {
				return err
			}
		}
	}

	if !hasE {
		return fmt.Errorf("repost event must have an e tag")
	}

	return nil
}

// isRelayURL reports whether s is a ws/wss/http/https URL with a host.
func isRelayURL(s string) bool {
	lower := strings.ToLower(s)
	var rest string
	switch {
	case strings.HasPrefix(lower, "wss://"):
		rest = s[len("wss://"):]
	case strings.HasPrefix(lower, "ws://"):
		rest = s[len("ws://"):]
	case strings.HasPrefix(lower, "https://"):
		rest = s[len("https://"):]
	case strings.HasPrefix(lower, "http://"):
		rest = s[len("http://"):]
	default:
		return false
	}
	return rest != "" && !strings.HasPrefix(rest, "/")
}
