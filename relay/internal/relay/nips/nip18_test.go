package nips

import (
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

const testEventID = "3affff80f8cf432829040a1a294c25b628aa8e56c2ad9ab0701024425d0ec7e0"

// TestValidateNIP18Event covers NIP-18's MUST: an `e` tag carrying a relay URL
// as its third entry.
//
// The empty-relay-URL cases are the real-world shape: measured on production,
// 96,446 repost `e` tags have an empty third element and 7,500 have none.
func TestValidateNIP18Event(t *testing.T) {
	tests := []struct {
		name    string
		kind    int
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "kind 6 with relay url",
			kind: KindRepost,
			tags: nostr.Tags{{"e", testEventID, "wss://relay.example.com"}},
		},
		{
			name: "kind 16 with relay url",
			kind: KindGenericRepost,
			tags: nostr.Tags{{"e", testEventID, "wss://relay.example.com"}, {"k", "30023"}},
		},
		{
			name: "http relay url accepted",
			kind: KindRepost,
			tags: nostr.Tags{{"e", testEventID, "https://relay.example.com"}},
		},
		{
			name:    "empty relay url",
			kind:    KindRepost,
			tags:    nostr.Tags{{"e", testEventID, ""}},
			wantErr: "relay URL as its third entry",
		},
		{
			name:    "missing third element",
			kind:    KindRepost,
			tags:    nostr.Tags{{"e", testEventID}},
			wantErr: "relay URL as its third entry",
		},
		{
			name:    "non-url third element",
			kind:    KindRepost,
			tags:    nostr.Tags{{"e", testEventID, "relay.example.com"}},
			wantErr: "ws, wss, http or https",
		},
		{
			name:    "no e tag",
			kind:    KindRepost,
			tags:    nostr.Tags{{"p", testPubkey}},
			wantErr: "must have an e tag",
		},
		{
			name:    "e tag with non-hex id",
			kind:    KindRepost,
			tags:    nostr.Tags{{"e", "not-an-id", "wss://relay.example.com"}},
			wantErr: "64-character event id",
		},
		{
			// `p` is SHOULD, so absent is fine but malformed is not.
			name: "absent p tag accepted",
			kind: KindRepost,
			tags: nostr.Tags{{"e", testEventID, "wss://relay.example.com"}},
		},
		{
			name: "valid p tag",
			kind: KindRepost,
			tags: nostr.Tags{
				{"e", testEventID, "wss://relay.example.com"},
				{"p", testPubkey},
			},
		},
		{
			name:    "malformed p tag",
			kind:    KindRepost,
			tags:    nostr.Tags{{"e", testEventID, "wss://relay.example.com"}, {"p", "short"}},
			wantErr: "64-character pubkey",
		},
		{
			name: "multiple e tags for a thread",
			kind: KindRepost,
			tags: nostr.Tags{
				{"e", testEventID, "wss://relay.example.com"},
				{"e", "74fa56a8f8cf432829040a1a294c25b628aa8e56c2ad9ab0701024425d0ec7e0", "wss://relay.example.com"},
			},
		},
		{
			name:    "wrong kind",
			kind:    1,
			tags:    nostr.Tags{{"e", testEventID, "wss://relay.example.com"}},
			wantErr: "invalid event kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateNIP18Event(nostr.Event{Kind: tt.kind, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateNIP18Event() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateNIP18Event() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateNIP18QuoteTag checks the `q` tag syntax, which reuses the NIP-53
// validator so the two cannot drift.
func TestValidateNIP18QuoteTag(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr bool
	}{
		{
			name: "quote with event id and relay",
			tags: nostr.Tags{
				{"e", testEventID, "wss://relay.example.com"},
				{"q", testEventID, "wss://relay.example.com"},
			},
		},
		{
			name: "quote with addressable reference",
			tags: nostr.Tags{
				{"e", testEventID, "wss://relay.example.com"},
				{"q", "30023:" + testPubkey + ":my-article"},
			},
		},
		{
			name: "quote with pubkey element",
			tags: nostr.Tags{
				{"e", testEventID, "wss://relay.example.com"},
				{"q", testEventID, "wss://relay.example.com", testPubkey},
			},
		},
		{
			name: "malformed quote",
			tags: nostr.Tags{
				{"e", testEventID, "wss://relay.example.com"},
				{"q", "short"},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateNIP18Event(nostr.Event{Kind: KindRepost, Tags: tt.tags})
			if tt.wantErr && err == nil {
				t.Error("ValidateNIP18Event() = nil, want an error")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("ValidateNIP18Event() = %v, want nil", err)
			}
		})
	}
}
