package nips

import (
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

// TestValidateEmojiShortcodeCharset covers NIP-30's one MUST: the shortcode may
// contain only alphanumerics, hyphens and underscores.
//
// The violating values below are real: measured on production, 322 stored emoji
// tags carry shortcodes like "Big Brain", "F.W. Fly" and "#yestr".
func TestValidateEmojiShortcodeCharset(t *testing.T) {
	tests := []struct {
		name      string
		shortcode string
		wantErr   bool
	}{
		{name: "lowercase", shortcode: "smile"},
		{name: "uppercase", shortcode: "GM"},
		{name: "digits", shortcode: "100percent"},
		{name: "underscore", shortcode: "turtlehappy_sm"},
		{name: "hyphen", shortcode: "my-emoji"},
		{name: "mixed", shortcode: "Kek_1-smile"},
		{name: "space", shortcode: "Big Brain", wantErr: true},
		{name: "dot", shortcode: "F.W. Fly", wantErr: true},
		{name: "leading hash", shortcode: "#yestr", wantErr: true},
		{name: "colon", shortcode: "no:colon", wantErr: true},
		{name: "unicode", shortcode: "emoji😀", wantErr: true},
		{name: "empty", shortcode: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := nostr.Event{
				Kind: 1,
				Tags: nostr.Tags{{TagNameEmoji, tt.shortcode, "https://example.com/e.png"}},
			}
			err := ValidateEmojiTags(evt)
			if tt.wantErr && err == nil {
				t.Errorf("ValidateEmojiTags() = nil, want an error for shortcode %q", tt.shortcode)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("ValidateEmojiTags() = %v, want nil", err)
			}
		})
	}
}

// TestValidateEmojiTagShape covers the remaining tag requirements.
func TestValidateEmojiTagShape(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "shortcode and url only",
			tags: nostr.Tags{{TagNameEmoji, "smile", "https://example.com/e.png"}},
		},
		{
			name: "with set address",
			tags: nostr.Tags{{TagNameEmoji, "ablobcatrainbow", "https://example.com/e.png",
				"30030:79c2cae114ea28a981e7559b4fe7854a473521a8d22a66bbab9fa248eb820ff6:blobcats"}},
		},
		{
			name:    "too few elements",
			tags:    nostr.Tags{{TagNameEmoji, "smile"}},
			wantErr: "shortcode",
		},
		{
			name:    "non-http url",
			tags:    nostr.Tags{{TagNameEmoji, "smile", "ftp://example.com/e.png"}},
			wantErr: "http",
		},
		{
			name:    "url without host",
			tags:    nostr.Tags{{TagNameEmoji, "smile", "https://"}},
			wantErr: "host",
		},
		{
			name:    "set address without kind prefix",
			tags:    nostr.Tags{{TagNameEmoji, "smile", "https://example.com/e.png", "79c2cae114ea28a981e7559b4fe7854a473521a8d22a66bbab9fa248eb820ff6:d"}},
			wantErr: "kind:pubkey:d-tag",
		},
		{
			name:    "set address wrong kind",
			tags:    nostr.Tags{{TagNameEmoji, "smile", "https://example.com/e.png", "1:79c2cae114ea28a981e7559b4fe7854a473521a8d22a66bbab9fa248eb820ff6:d"}},
			wantErr: "kind 30030",
		},
		{
			// Non-emoji tags are none of this validator's business.
			name: "unrelated tags ignored",
			tags: nostr.Tags{{"p", testPubkey}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateEmojiTags(nostr.Event{Kind: 1, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateEmojiTags() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateEmojiTags() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateEmojiEventKindRestriction pins the five kinds NIP-30 allows.
func TestValidateEmojiEventKindRestriction(t *testing.T) {
	tags := nostr.Tags{{TagNameEmoji, "smile", "https://example.com/e.png"}}
	for _, kind := range []int{0, 1, 7, 1111, 30315} {
		if err := ValidateEmojiEvent(nostr.Event{Kind: kind, Tags: tags}); err != nil {
			t.Errorf("kind %d should allow emoji tags, got %v", kind, err)
		}
	}
	for _, kind := range []int{2, 3, 5, 30030} {
		if err := ValidateEmojiEvent(nostr.Event{Kind: kind, Tags: tags}); err == nil {
			t.Errorf("kind %d should not allow emoji tags", kind)
		}
	}
}

// TestValidateLabel covers NIP-32's two MUSTs: a target tag, and every `l` mark
// matching an `L` namespace.
//
// The mark is the `l` tag's THIRD element, not its second -- the second is the
// label value. Measured on production: 548 label events, all with a target, and
// only 2 marks matching no namespace.
func TestValidateLabel(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "namespace and matching mark",
			tags: nostr.Tags{
				{"L", "com.example.ontology"},
				{"l", "VI-hum", "com.example.ontology"},
				{"p", testPubkey},
			},
		},
		{
			// The `#t` form attaches a standard nostr tag to the target.
			name: "hash namespace",
			tags: nostr.Tags{
				{"L", "#t"},
				{"l", "permies", "#t"},
				{"p", testPubkey},
			},
		},
		{
			// A mark is SHOULD, not MUST; ugc is implied when absent.
			name: "label with no mark",
			tags: nostr.Tags{
				{"L", "com.example.ontology"},
				{"l", "VI-hum"},
				{"e", "b3e392b11f5d4f28321cedd09303a748acfd0487aea5a7450b3481c60b6e4f87"},
			},
		},
		{
			name: "multiple namespaces",
			tags: nostr.Tags{
				{"L", "one"},
				{"L", "two"},
				{"l", "a", "one"},
				{"l", "b", "two"},
				{"r", "https://relay.example.com"},
			},
		},
		{
			name:    "mark matches no namespace",
			tags:    nostr.Tags{{"L", "one"}, {"l", "a", "two"}, {"p", testPubkey}},
			wantErr: "does not match",
		},
		{
			name:    "no target tag",
			tags:    nostr.Tags{{"L", "one"}, {"l", "a", "one"}},
			wantErr: "target tag",
		},
		{
			name:    "no label tag",
			tags:    nostr.Tags{{"L", "one"}, {"p", testPubkey}},
			wantErr: "l tag",
		},
		{
			name:    "empty namespace value",
			tags:    nostr.Tags{{"L", ""}, {"l", "a"}, {"p", testPubkey}},
			wantErr: "namespace value",
		},
		{
			name:    "wrong kind",
			tags:    nostr.Tags{{"L", "one"}, {"l", "a", "one"}, {"p", testPubkey}},
			wantErr: "invalid event kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind := KindLabel
			if tt.wantErr == "invalid event kind" {
				kind = 1
			}
			err := ValidateLabel(nostr.Event{Kind: kind, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateLabel() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateLabel() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateEmojiRejectsNonEmojiKinds guards the kind restriction helper.
func TestValidateEmojiRejectsNonEmojiKinds(t *testing.T) {
	if err := ValidateEmojiEvent(nostr.Event{Kind: 30030}); err == nil {
		t.Error("ValidateEmojiEvent() accepted kind 30030")
	}
}
