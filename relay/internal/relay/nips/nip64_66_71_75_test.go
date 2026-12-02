package nips

import (
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

// TestValidateChess covers NIP-64. The spec is thin ("Relays MAY validate PGN
// contents"), and its own examples include a bare `*`, so only non-empty content
// is required.
func TestValidateChess(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr bool
	}{
		{name: "bare asterisk is a valid game", content: "*"},
		{name: "one move", content: "1. e4 *"},
		{name: "tag roster", content: "[Event \"F/S Return Match\"]\n\n1. e4 e5 *"},
		{name: "empty", content: "", wantErr: true},
		{name: "whitespace only", content: "  \n\t ", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateChess(nostr.Event{Kind: KindChess, Content: tt.content})
			if tt.wantErr && err == nil {
				t.Error("ValidateChess() = nil, want an error")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("ValidateChess() = %v, want nil", err)
			}
		})
	}
}

// TestValidateRelayDiscovery covers NIP-66's `d` value format. Measured on
// production: all 534 stored events use a wss:// URL, so the conformant cases
// below are the real-world shape.
func TestValidateRelayDiscovery(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "wss url",
			tags: nostr.Tags{{"d", "wss://relay.example.com"}},
		},
		{
			name: "ws url",
			tags: nostr.Tags{{"d", "ws://relay.example.com"}},
		},
		{
			name: "hex pubkey alternative",
			tags: nostr.Tags{{"d", "3698dce79f3b443cb8d62877630c7954bbcf6b920f5b78b3d3e2a90cf18f1fed"}},
		},
		{
			name:    "bare hostname without scheme",
			tags:    nostr.Tags{{"d", "relay.example.com"}},
			wantErr: "normalized",
		},
		{
			name:    "scheme with no host",
			tags:    nostr.Tags{{"d", "wss://"}},
			wantErr: "normalized",
		},
		{
			name:    "http scheme is not a relay url",
			tags:    nostr.Tags{{"d", "https://relay.example.com"}},
			wantErr: "normalized",
		},
		{
			name:    "short hex is not a pubkey",
			tags:    nostr.Tags{{"d", "3698dce7"}},
			wantErr: "normalized",
		},
		{
			// Presence of the `d` tag is enforced by RequiredTags; this
			// validator only judges the value, so an event without one is not
			// its concern.
			name: "no d tag is left to RequiredTags",
			tags: nostr.Tags{{"n", "clearnet"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateRelayDiscovery(nostr.Event{Kind: KindRelayDiscovery, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateRelayDiscovery() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateRelayDiscovery() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateVideoEvent covers NIP-71. The `imeta` tag is the primary source of
// video metadata, so an event with none carries no playable media.
func TestValidateVideoEvent(t *testing.T) {
	validImeta := nostr.Tag{"imeta", "url https://example.com/video.mp4", "m video/mp4"}

	tests := []struct {
		name    string
		kind    int
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "normal video with imeta",
			kind: KindVideo,
			tags: nostr.Tags{validImeta},
		},
		{
			name: "addressable video with imeta",
			kind: KindAddressableVideo,
			tags: nostr.Tags{validImeta},
		},
		{
			name: "short video with imeta",
			kind: KindShortVideo,
			tags: nostr.Tags{validImeta},
		},
		{
			// Multiple variants are the documented way to offer resolutions.
			name: "multiple imeta variants",
			kind: KindAddressableVideo,
			tags: nostr.Tags{
				{"imeta", "url https://example.com/1080.mp4", "m video/mp4"},
				{"imeta", "url https://example.com/720.mp4", "m video/mp4"},
			},
		},
		{
			name:    "no imeta",
			kind:    KindVideo,
			tags:    nostr.Tags{{"title", "no media"}},
			wantErr: "imeta",
		},
		{
			name:    "wrong kind",
			kind:    1,
			tags:    nostr.Tags{validImeta},
			wantErr: "invalid event kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateVideoEvent(nostr.Event{Kind: tt.kind, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateVideoEvent() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateVideoEvent() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateZapGoal covers NIP-75, where both `amount` and `relays` are
// REQUIRED. Measured on production: 11 of 193 stored goals lack one or the other.
func TestValidateZapGoal(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			// The spec's example puts every relay in one tag.
			name: "amount and multiple relays in one tag",
			tags: nostr.Tags{
				{"relays", "wss://alicerelay.example.com", "wss://bobrelay.example.com"},
				{"amount", "210000"},
			},
		},
		{
			name: "zero amount is still an amount",
			tags: nostr.Tags{
				{"relays", "wss://alicerelay.example.com"},
				{"amount", "0"},
			},
		},
		{
			name:    "missing amount",
			tags:    nostr.Tags{{"relays", "wss://alicerelay.example.com"}},
			wantErr: "amount",
		},
		{
			name:    "missing relays",
			tags:    nostr.Tags{{"amount", "210000"}},
			wantErr: "relays",
		},
		{
			name:    "non-numeric amount",
			tags:    nostr.Tags{{"relays", "wss://a.example.com"}, {"amount", "lots"}},
			wantErr: "millisats",
		},
		{
			name:    "relays tag with no value",
			tags:    nostr.Tags{{"relays"}, {"amount", "1"}},
			wantErr: "relay URL",
		},
		{
			name:    "wrong kind",
			tags:    nostr.Tags{{"relays", "wss://a.example.com"}, {"amount", "1"}},
			wantErr: "invalid event kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind := KindZapGoal
			if tt.wantErr == "invalid event kind" {
				kind = 1
			}
			err := ValidateZapGoal(nostr.Event{Kind: kind, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateZapGoal() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateZapGoal() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateChessRejectsWrongKind guards the kind check.
func TestValidateChessRejectsWrongKind(t *testing.T) {
	if err := ValidateChess(nostr.Event{Kind: 1, Content: "*"}); err == nil {
		t.Error("ValidateChess() accepted kind 1")
	}
}

// TestValidateRelayDiscoveryRejectsWrongKind guards the kind check.
func TestValidateRelayDiscoveryRejectsWrongKind(t *testing.T) {
	if err := ValidateRelayDiscovery(nostr.Event{Kind: 1}); err == nil {
		t.Error("ValidateRelayDiscovery() accepted kind 1")
	}
}
