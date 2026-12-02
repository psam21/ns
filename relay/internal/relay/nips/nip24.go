package nips

import (
	"fmt"
	"strings"

	nostr "github.com/nbd-wtf/go-nostr"
)

// NIP-24: Extra metadata fields and tags
// https://github.com/nostr-protocol/nips/blob/master/24.md

// ValidateExtraMetadata validates NIP-24 extra metadata in events
func ValidateExtraMetadata(evt *nostr.Event) error {
	// NIP-24 allows additional metadata fields and tags
	// Most validation is permissive as it extends existing event kinds

	for _, tag := range evt.Tags {
		if len(tag) < 2 {
			continue
		}
		switch tag[0] {
		case "nonce":
			// Nonce should be non-empty (for proof of work)
			if len(tag[1]) == 0 {
				return fmt.Errorf("invalid nonce tag: empty value")
			}
		case "t":
			// NIP-24's one MUST: "a hashtag. The value MUST be a lowercase
			// string."
			//
			// This matters because NIP-01 matches tags case-sensitively, so
			// `["t","Nostr"]` and `["t","nostr"]` are two different tags and
			// the same topic fragments across two subscriptions. Normalising
			// server-side is not an option: `tags` feeds the event id, so a
			// rewrite would invalidate the signature.
			//
			// Enforced in warn-first mode by the caller: measured on
			// production, 6,657 events carry a `t` tag with at least one
			// uppercase character, and real samples show clients publishing
			// BOTH cases side by side so the topic is reachable either way.
			// Rejecting now would silently stop those clients publishing.
			if strings.ToLower(tag[1]) != tag[1] {
				return fmt.Errorf("t tag value must be lowercase: %q", tag[1])
			}
		}
	}

	return nil
}

// HasExtraMetadata checks if an event has NIP-24 extra metadata
func HasExtraMetadata(evt *nostr.Event) bool {
	// Check for common NIP-24 tags
	for _, tag := range evt.Tags {
		if len(tag) >= 1 {
			switch tag[0] {
			case "nonce", "subject", "client", "relays":
				return true
			}
		}
	}
	return false
}

// ValidateHashtags checks only the `t` tag lowercase rule.
//
// Split out from ValidateExtraMetadata so it can be applied to every event:
// HasExtraMetadata intentionally ignores `t` tags, so a note whose only
// metadata is a hashtag would otherwise never reach the one MUST NIP-24
// states about them.
func ValidateHashtags(evt nostr.Event) error {
	for _, tag := range evt.Tags {
		if len(tag) < 2 || tag[0] != "t" {
			continue
		}
		if strings.ToLower(tag[1]) != tag[1] {
			return fmt.Errorf("t tag value must be lowercase: %q", tag[1])
		}
	}
	return nil
}
