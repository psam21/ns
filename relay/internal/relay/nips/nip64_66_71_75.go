package nips

import (
	"fmt"
	"strconv"
	"strings"

	nostr "github.com/nbd-wtf/go-nostr"
)

// NIP-64: Chess (Portable Game Notation)
// https://github.com/nostr-protocol/nips/blob/master/64.md
//
// The spec is deliberately thin: "Relays MAY validate PGN contents and reject
// invalid notes." A full PGN parser is out of scope, so this checks only that
// content is present and non-whitespace. The spec's own examples include a bare
// `*` (a game where nothing is known), so requiring a move list would reject
// conformant events.

const (
	// KindChess is the NIP-64 chess game kind.
	KindChess = 64
)

// ValidateChess validates a kind 64 chess event.
func ValidateChess(evt nostr.Event) error {
	if evt.Kind != KindChess {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindChess, evt.Kind)
	}
	if strings.TrimSpace(evt.Content) == "" {
		return fmt.Errorf("chess event content must not be empty")
	}
	return nil
}

// NIP-66: Relay Liveness Monitoring
// https://github.com/nostr-protocol/nips/blob/master/66.md
//
// The `d` tag MUST be the relay's normalized URL; a hex-encoded pubkey MAY be
// used for relays not reachable by URL. The relay already required the `d` tag's
// presence (plugin_validator.go RequiredTags) but never checked its value.
//
// Measured on production: all 534 stored kind 30166 events carry a `wss://` URL,
// so this rule is already satisfied in practice.

const (
	// KindRelayDiscovery is the NIP-66 relay discovery kind.
	KindRelayDiscovery = 30166
)

// ValidateRelayDiscovery validates a kind 30166 relay discovery event's `d` tag
// value. Tag presence is enforced separately by RequiredTags.
func ValidateRelayDiscovery(evt nostr.Event) error {
	if evt.Kind != KindRelayDiscovery {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindRelayDiscovery, evt.Kind)
	}

	for _, tag := range evt.Tags {
		if len(tag) == 0 || tag[0] != "d" {
			continue
		}
		if len(tag) < 2 || strings.TrimSpace(tag[1]) == "" {
			return fmt.Errorf("d tag must be the relay's normalized URL or a hex pubkey")
		}
		// A hex-encoded pubkey is the documented alternative for relays that
		// have no URL.
		if isHexPubkey(tag[1]) {
			continue
		}
		if !isRelayURLWithHost(tag[1]) {
			return fmt.Errorf("d tag must be a normalized ws:// or wss:// relay URL, or a 64-character hex pubkey: %q", tag[1])
		}
	}

	return nil
}

// isHexPubkey reports whether s is exactly 64 hexadecimal characters.
func isHexPubkey(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		isDigit := r >= '0' && r <= '9'
		isLower := r >= 'a' && r <= 'f'
		isUpper := r >= 'A' && r <= 'F'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}
	return true
}

// isRelayURLWithHost reports whether s is a ws:// or wss:// URL with a host.
//
// Stricter than the pre-existing isWebSocketURL in nip51.go, which is a bare
// prefix check and would accept "wss://" with nothing after it. Deliberately
// still minimal: RFC 3986 normalization (lowercasing the scheme and host,
// removing a default port) is a client concern, and rejecting a
// non-normalized-but-valid URL would refuse events a monitor published in good
// faith.
func isRelayURLWithHost(s string) bool {
	lower := strings.ToLower(s)
	var rest string
	switch {
	case strings.HasPrefix(lower, "wss://"):
		rest = s[len("wss://"):]
	case strings.HasPrefix(lower, "ws://"):
		rest = s[len("ws://"):]
	default:
		return false
	}
	return rest != "" && !strings.HasPrefix(rest, "/")
}

// NIP-71: Video Events
// https://github.com/nostr-protocol/nips/blob/master/71.md
//
// The primary source of video metadata is the `imeta` tag defined in NIP-92, so
// a video event with no `imeta` carries no playable media. Each `imeta` tag is
// validated by the existing NIP-92 validator rather than a second copy of its
// rules.
//
// Kinds: 21 and 34235 are normal video, 34236 is short-form vertical video.
// The spec text mentions 22/34237 in some places; only the kinds the relay
// actually allows are listed here.

const (
	// KindVideo is the NIP-71 normal video kind.
	KindVideo = 21

	// KindAddressableVideo is the NIP-71 addressable normal video kind.
	KindAddressableVideo = 34235

	// KindShortVideo is the NIP-71 short-form vertical video kind.
	KindShortVideo = 34236
)

// ValidateVideoEvent validates a NIP-71 video event.
func ValidateVideoEvent(evt nostr.Event) error {
	switch evt.Kind {
	case KindVideo, KindAddressableVideo, KindShortVideo:
	default:
		return fmt.Errorf("invalid event kind: expected %d, %d or %d, got %d",
			KindVideo, KindAddressableVideo, KindShortVideo, evt.Kind)
	}

	imetaCount := 0
	for _, tag := range evt.Tags {
		if len(tag) == 0 {
			continue
		}
		if tag[0] == "imeta" {
			imetaCount++
			if err := ValidateImetaTag(tag); err != nil {
				return fmt.Errorf("invalid imeta tag: %w", err)
			}
		}
	}

	if imetaCount == 0 {
		return fmt.Errorf("video event must have at least one imeta tag")
	}

	return nil
}

// NIP-75: Zap Goals
// https://github.com/nostr-protocol/nips/blob/master/75.md
//
// Both `amount` (target in millisats) and `relays` are REQUIRED by the spec.
// Measured on production: 193 stored kind 9041 events, of which 11 lack
// `amount` and 11 lack `relays` -- so this is a real MUST with a real
// violation rate, and warn-first is the correct rollout.

const (
	// KindZapGoal is the NIP-75 zap goal kind.
	KindZapGoal = 9041
)

// ValidateZapGoal validates a kind 9041 zap goal.
func ValidateZapGoal(evt nostr.Event) error {
	if evt.Kind != KindZapGoal {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindZapGoal, evt.Kind)
	}

	hasAmount := false
	hasRelays := false
	for _, tag := range evt.Tags {
		if len(tag) == 0 {
			continue
		}
		switch tag[0] {
		case "amount":
			hasAmount = true
			if len(tag) < 2 {
				return fmt.Errorf("amount tag must have a value in millisats")
			}
			if _, err := strconv.ParseInt(tag[1], 10, 64); err != nil {
				return fmt.Errorf("amount must be an integer number of millisats: %q", tag[1])
			}
		case "relays":
			// The spec's example puts every relay in ONE tag, so a single
			// `relays` tag with several values is the documented shape.
			if len(tag) < 2 {
				return fmt.Errorf("relays tag must list at least one relay URL")
			}
			hasRelays = true
		}
	}

	if !hasAmount {
		return fmt.Errorf("zap goal must have an amount tag")
	}
	if !hasRelays {
		return fmt.Errorf("zap goal must have a relays tag")
	}

	return nil
}
