package nips

import (
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

// TestValidateHashtagsLowercase covers NIP-24's one MUST: "a hashtag. The
// value MUST be a lowercase string."
//
// The mixed-case cases are the real-world shape: measured on production, 6,657
// events carry a `t` tag with at least one uppercase character, and clients
// publish both cases side by side so the topic is reachable either way.
func TestValidateHashtagsLowercase(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{name: "lowercase", tags: nostr.Tags{{"t", "nostr"}}},
		{name: "lowercase with digits", tags: nostr.Tags{{"t", "nostr42"}}},
		{name: "lowercase with hyphen", tags: nostr.Tags{{"t", "ask-nostr"}}},
		{name: "multiple lowercase", tags: nostr.Tags{{"t", "a"}, {"t", "b"}}},

		{name: "capitalised", tags: nostr.Tags{{"t", "Nostr"}}, wantErr: "lowercase"},
		{name: "all caps", tags: nostr.Tags{{"t", "NOSTR"}}, wantErr: "lowercase"},
		{name: "camelCase", tags: nostr.Tags{{"t", "askNostr"}}, wantErr: "lowercase"},
		{name: "non-ascii uppercase", tags: nostr.Tags{{"t", "Ä"}}, wantErr: "lowercase"},
		{
			// One bad tag among good ones must still be reported.
			name:    "one uppercase among lowercase",
			tags:    nostr.Tags{{"t", "javelin"}, {"t", "Javelin"}},
			wantErr: "lowercase",
		},
		{
			// Non-`t` tags are none of this validator's business.
			name: "other tags ignored",
			tags: nostr.Tags{{"client", "Amethyst"}, {"p", testPubkey}},
		},
		{
			// A `t` tag with no value is skipped rather than rejected.
			name: "empty t value skipped",
			tags: nostr.Tags{{"t"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateHashtags(nostr.Event{Kind: 1, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateHashtags() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateHashtags() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateExtraMetadataKeepsNonceCheck guards the pre-existing rule against
// being lost while adding the hashtag rule.
func TestValidateExtraMetadataKeepsNonceCheck(t *testing.T) {
	if err := ValidateExtraMetadata(&nostr.Event{Kind: 1, Tags: nostr.Tags{{"nonce", ""}}}); err == nil {
		t.Error("ValidateExtraMetadata() accepted an empty nonce")
	}
	if err := ValidateExtraMetadata(&nostr.Event{Kind: 1, Tags: nostr.Tags{{"nonce", "12345"}}}); err != nil {
		t.Errorf("ValidateExtraMetadata() = %v, want nil", err)
	}
}

// TestValidateExtraMetadataChecksHashtags pins that the hashtag rule is reachable
// through the general NIP-24 entry point too, not only via ValidateHashtags.
func TestValidateExtraMetadataChecksHashtags(t *testing.T) {
	err := ValidateExtraMetadata(&nostr.Event{Kind: 1, Tags: nostr.Tags{{"t", "Nostr"}}})
	if err == nil || !strings.Contains(err.Error(), "lowercase") {
		t.Errorf("ValidateExtraMetadata() = %v, want a lowercase error", err)
	}
}
