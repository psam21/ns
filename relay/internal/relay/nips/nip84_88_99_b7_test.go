package nips

import (
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

const testPubkey = "3698dce79f3b443cb8d62877630c7954bbcf6b920f5b78b3d3e2a90cf18f1fed"

// TestValidateHighlightQuoteRules covers NIP-84's MUST, which is scoped to
// quote highlights -- events carrying a `comment` tag.
//
// The scoping is the whole subtlety. Measured on production: 668 highlights,
// 42 of them quote highlights, and 84 `p` tags without a `mention` attribute
// belong to NON-quote highlights. Applying the rule to those would reject
// legitimate events, so the non-quote cases below must stay valid.
func TestValidateHighlightQuoteRules(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "non-quote highlight with bare p tag is valid",
			tags: nostr.Tags{{"p", testPubkey}},
		},
		{
			name: "non-quote highlight with bare r tag is valid",
			tags: nostr.Tags{{"r", "https://example.com"}},
		},
		{
			name:    "quote highlight p tag without mention",
			tags:    nostr.Tags{{"comment", "nice"}, {"p", testPubkey}},
			wantErr: "mention",
		},
		{
			name:    "quote highlight r tag without mention",
			tags:    nostr.Tags{{"comment", "nice"}, {"r", "https://example.com"}},
			wantErr: "mention",
		},
		{
			name: "quote highlight p tag with mention",
			tags: nostr.Tags{{"comment", "nice"}, {"p", testPubkey, "wss://relay.example.com", "mention"}},
		},
		{
			name: "quote highlight r tag with mention",
			tags: nostr.Tags{{"comment", "nice"}, {"r", "https://example.com", "mention"}},
		},
		{
			// The attribute is positional after name and value, so a `mention`
			// in the value slot must not satisfy the rule.
			name:    "mention as the url value does not count",
			tags:    nostr.Tags{{"comment", "nice"}, {"p", "mention"}},
			wantErr: "mention",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := nostr.Event{Kind: KindHighlight, PubKey: testPubkey, Tags: tt.tags}
			err := ValidateHighlight(evt)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateHighlight() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateHighlight() = nil, want an error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateHighlightRejectsWrongKind keeps the validator from being applied
// to an arbitrary event kind.
func TestValidateHighlightRejectsWrongKind(t *testing.T) {
	if err := ValidateHighlight(nostr.Event{Kind: 1}); err == nil {
		t.Error("ValidateHighlight() accepted kind 1")
	}
}

// TestValidatePoll covers NIP-88's option shape. The spec requires an option id
// and label but states no minimum count, so one option is the floor.
func TestValidatePoll(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "two options",
			tags: nostr.Tags{{"option", "a1", "Yay"}, {"option", "b2", "Nay"}},
		},
		{
			name:    "option missing label",
			tags:    nostr.Tags{{"option", "a1"}},
			wantErr: "label",
		},
		{
			name:    "option with blank id",
			tags:    nostr.Tags{{"option", " ", "Yay"}},
			wantErr: "label",
		},
		{
			name:    "no options",
			tags:    nostr.Tags{{"relay", "wss://relay.example.com"}},
			wantErr: "at least one option",
		},
		{
			name: "valid polltype",
			tags: nostr.Tags{{"option", "a1", "Yay"}, {"option", "b2", "Nay"}, {"polltype", "multiplechoice"}},
		},
		{
			name:    "invalid polltype",
			tags:    nostr.Tags{{"option", "a1", "Yay"}, {"polltype", "weekly"}},
			wantErr: "polltype",
		},
		{
			name: "numeric endsAt",
			tags: nostr.Tags{{"option", "a1", "Yay"}, {"endsAt", "1719888496"}},
		},
		{
			name:    "non-numeric endsAt",
			tags:    nostr.Tags{{"option", "a1", "Yay"}, {"endsAt", "tomorrow"}},
			wantErr: "endsAt",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePoll(nostr.Event{Kind: KindPoll, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidatePoll() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidatePoll() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateClassified covers NIP-99's `price` grammar, which is the only
// normative requirement; title/summary/location are SHOULD.
func TestValidateClassified(t *testing.T) {
	tests := []struct {
		name    string
		kind    int
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "full price",
			kind: KindClassifiedListing,
			tags: nostr.Tags{{"d", "lorem"}, {"title", "Lorem"}, {"price", "100", "USD"}},
		},
		{
			// A free listing is still a valid price.
			name: "zero price",
			kind: KindClassifiedListing,
			tags: nostr.Tags{{"price", "0", "USD"}},
		},
		{
			name: "price with frequency",
			kind: KindClassifiedListing,
			tags: nostr.Tags{{"price", "15", "EUR", "month"}},
		},
		{
			name:    "non-numeric price",
			kind:    KindClassifiedListing,
			tags:    nostr.Tags{{"price", "free", "USD"}},
			wantErr: "numeric",
		},
		{
			// The spec allows "ISO 4217-like" codes, so a 4-letter code such as
			// SATS is conformant. Measured on production: 94 listings use
			// SATS/USDC/USDT, and rejecting them would be wrong.
			name: "four-letter ISO 4217-like currency",
			kind: KindClassifiedListing,
			tags: nostr.Tags{{"price", "21000", "SATS"}},
		},
		{
			name:    "non-alphabetic currency",
			kind:    KindClassifiedListing,
			tags:    nostr.Tags{{"price", "100", "12"}},
			wantErr: "currency",
		},
		{
			name:    "price missing currency",
			kind:    KindClassifiedListing,
			tags:    nostr.Tags{{"price", "100"}},
			wantErr: "price",
		},
		{
			name: "draft listing shares the shape",
			kind: KindClassifiedListingDraft,
			tags: nostr.Tags{{"price", "100", "USD"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateClassified(nostr.Event{Kind: tt.kind, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateClassified() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateClassified() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateBlossomServerList covers NIP-B7. The spec puts servers in
// `server` tags, not `r` tags -- measured on production as 1,631 `server` tags
// against 2 `r` tags, so validating `r` would have checked almost nothing.
func TestValidateBlossomServerList(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "two servers",
			tags: nostr.Tags{{"server", "https://blossom.self.hosted"}, {"server", "https://cdn.blossom.cloud"}},
		},
		{
			// A trailing slash is normal in the wild and must stay valid.
			name: "trailing slash",
			tags: nostr.Tags{{"server", "https://blossom.example.com/"}},
		},
		{
			name: "http scheme",
			tags: nostr.Tags{{"server", "http://blossom.example.com"}},
		},
		{
			name:    "non-http scheme",
			tags:    nostr.Tags{{"server", "ftp://blossom.example.com"}},
			wantErr: "http",
		},
		{
			name:    "missing host",
			tags:    nostr.Tags{{"server", "https://"}},
			wantErr: "host",
		},
		{
			name:    "empty value",
			tags:    nostr.Tags{{"server", ""}},
			wantErr: "URL",
		},
		{
			// Non-server tags are none of this validator's business.
			name: "unrelated tags ignored",
			tags: nostr.Tags{{"client", "coracle"}, {"alt", "my servers"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateBlossomServerList(nostr.Event{Kind: KindBlossomServerList, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateBlossomServerList() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateBlossomServerList() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateBlossomServerListRejectsWrongKind guards the kind check.
func TestValidateBlossomServerListRejectsWrongKind(t *testing.T) {
	if err := ValidateBlossomServerList(nostr.Event{Kind: 10002}); err == nil {
		t.Error("ValidateBlossomServerList() accepted kind 10002")
	}
}

// TestValidateClassifiedRejectsWrongKind guards the kind check.
func TestValidateClassifiedRejectsWrongKind(t *testing.T) {
	if err := ValidateClassified(nostr.Event{Kind: 1}); err == nil {
		t.Error("ValidateClassified() accepted kind 1")
	}
}

// TestValidatePollRejectsWrongKind guards the kind check.
func TestValidatePollRejectsWrongKind(t *testing.T) {
	if err := ValidatePoll(nostr.Event{Kind: 1}); err == nil {
		t.Error("ValidatePoll() accepted kind 1")
	}
}
