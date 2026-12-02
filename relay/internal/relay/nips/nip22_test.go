package nips

import (
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

const (
	nip22EventID  = "768ac8720cdeb59227cf95e98b66560ef03d8bc9a90d721779e76e68fb42f5e6"
	nip22ParentID = "5c83da77af1dec6d7289834998ad7aafbd9e2191396d75ec3cc27f5a77226f36"
	nip22Pubkey   = "3721e07b079525289877c366ccab47112bdff3d1b44758ca333feb2dbbbbe5bb"
	nip22Addr     = "30023:3c9849383bdea883b0bd16fece1ed36d37e37cdde3ce43b17ea4e9192ec11289:f9347ca7"
)

// nip22RootEvent is the spec's own kind-1063 example.
func nip22RootEvent() *nostr.Event {
	return &nostr.Event{
		Kind:    1111,
		Content: "Great blog post!",
		Tags: nostr.Tags{
			{"E", nip22EventID, "wss://example.relay", nip22Pubkey},
			{"K", "1063"},
			{"P", nip22Pubkey, "wss://example.relay"},
			{"e", nip22EventID, "wss://example.relay", nip22Pubkey},
			{"k", "1063"},
			{"p", nip22Pubkey, "wss://example.relay"},
		},
	}
}

func TestValidateCommentAcceptsSpecExamples(t *testing.T) {
	t.Run("root comment on an event", func(t *testing.T) {
		if err := ValidateCommentScope(nip22RootEvent()); err != nil {
			t.Fatalf("spec example rejected: %v", err)
		}
	})

	t.Run("root comment on an addressable event", func(t *testing.T) {
		evt := nip22RootEvent()
		evt.Tags = nostr.Tags{
			{"A", nip22Addr, "wss://example.relay"},
			{"K", "30023"},
			{"P", "3c9849383bdea883b0bd16fece1ed36d37e37cdde3ce43b17ea4e9192ec11289"},
			{"a", nip22Addr, "wss://example.relay"},
			{"e", nip22EventID, "wss://example.relay"},
			{"k", "30023"},
			{"p", "3c9849383bdea883b0bd16fece1ed36d37e37cdde3ce43b17ea4e9192ec11289"},
		}
		if err := ValidateCommentScope(evt); err != nil {
			t.Fatalf("addressable root rejected: %v", err)
		}
	})

	t.Run("root comment on a profile", func(t *testing.T) {
		// K and k are both MUSTs, so a profile root still names the parent kind.
		evt := nip22RootEvent()
		evt.Tags = nostr.Tags{
			{"K", "0"},
			{"P", nip22Pubkey},
			{"k", "0"},
			{"p", nip22Pubkey},
		}
		if err := ValidateCommentScope(evt); err != nil {
			t.Fatalf("profile root rejected: %v", err)
		}
	})

	t.Run("reply to a comment", func(t *testing.T) {
		evt := nip22RootEvent()
		evt.Content = "This is a reply"
		evt.Tags = nostr.Tags{
			{"E", nip22EventID, "wss://example.relay", nip22Pubkey},
			{"K", "1063"},
			{"P", nip22Pubkey},
			{"e", nip22ParentID, "wss://example.relay", nip22Pubkey},
			{"k", "1111"},
			{"p", nip22Pubkey},
		}
		if err := ValidateCommentScope(evt); err != nil {
			t.Fatalf("reply rejected: %v", err)
		}
	})

	t.Run("I root with an external id has no P tag", func(t *testing.T) {
		evt := nip22RootEvent()
		evt.Tags = nostr.Tags{
			{"I", "https://abc.com/articles/1"},
			{"K", "web"},
			{"i", "https://abc.com/articles/1"},
			{"k", "web"},
		}
		if err := ValidateCommentScope(evt); err != nil {
			t.Fatalf("external root rejected: %v", err)
		}
	})
}

func TestValidateCommentRejectsMissingRootScope(t *testing.T) {
	evt := nip22RootEvent()
	evt.Tags = nostr.Tags{
		{"e", nip22EventID, "wss://example.relay", nip22Pubkey},
		{"k", "1063"},
		{"p", nip22Pubkey},
	}
	err := ValidateCommentScope(evt)
	if err == nil {
		t.Fatal("lowercase-only comment accepted")
	}
	if !strings.Contains(err.Error(), "root scope") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateCommentRequiresKindTags(t *testing.T) {
	t.Run("no K", func(t *testing.T) {
		evt := nip22RootEvent()
		evt.Tags = nostr.Tags{
			{"E", nip22EventID, "wss://example.relay", nip22Pubkey},
			{"P", nip22Pubkey},
			{"e", nip22EventID},
			{"k", "1063"},
		}
		if err := ValidateCommentScope(evt); err == nil || !strings.Contains(err.Error(), "K tag") {
			t.Fatalf("expected K tag error, got %v", err)
		}
	})

	t.Run("no k", func(t *testing.T) {
		evt := nip22RootEvent()
		evt.Tags = nostr.Tags{
			{"E", nip22EventID, "wss://example.relay", nip22Pubkey},
			{"K", "1063"},
			{"P", nip22Pubkey},
			{"e", nip22EventID},
		}
		if err := ValidateCommentScope(evt); err == nil || !strings.Contains(err.Error(), "k tag") {
			t.Fatalf("expected k tag error, got %v", err)
		}
	})
}

func TestValidateCommentRejectsCaseMismatch(t *testing.T) {
	// Root is an event (E) but the parent claims to be a community address (a).
	evt := nip22RootEvent()
	evt.Tags = nostr.Tags{
		{"E", nip22EventID, "wss://example.relay", nip22Pubkey},
		{"K", "1063"},
		{"P", nip22Pubkey},
		{"a", nip22Addr},
		{"k", "34550"},
	}
	err := ValidateCommentScope(evt)
	if err == nil {
		t.Fatal("case mismatch accepted")
	}
	if !strings.Contains(err.Error(), "does not match root scope") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateCommentRequiresRootAuthor(t *testing.T) {
	evt := nip22RootEvent()
	evt.Tags = nostr.Tags{
		{"E", nip22EventID, "wss://example.relay"},
		{"K", "1063"},
		{"e", nip22EventID},
		{"k", "1063"},
	}
	err := ValidateCommentScope(evt)
	if err == nil {
		t.Fatal("missing P accepted")
	}
	if !strings.Contains(err.Error(), "P tag") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateCommentRejectsAuthorDisagreement(t *testing.T) {
	t.Run("E element vs P", func(t *testing.T) {
		evt := nip22RootEvent()
		other := strings.Repeat("a", 64)
		evt.Tags = nostr.Tags{
			{"E", nip22EventID, "wss://example.relay", other},
			{"K", "1063"},
			{"P", nip22Pubkey},
			{"e", nip22EventID},
			{"k", "1063"},
			{"p", nip22Pubkey},
		}
		if err := ValidateCommentScope(evt); err == nil || !strings.Contains(err.Error(), "disagrees") {
			t.Fatalf("expected disagreement error, got %v", err)
		}
	})

	t.Run("e element vs p", func(t *testing.T) {
		evt := nip22RootEvent()
		other := strings.Repeat("b", 64)
		evt.Tags = nostr.Tags{
			{"E", nip22EventID, "wss://example.relay", nip22Pubkey},
			{"K", "1063"},
			{"P", nip22Pubkey},
			{"e", nip22ParentID, "wss://example.relay", other},
			{"k", "1111"},
			{"p", nip22Pubkey},
		}
		if err := ValidateCommentScope(evt); err == nil || !strings.Contains(err.Error(), "disagrees") {
			t.Fatalf("expected disagreement error, got %v", err)
		}
	})
}

func TestValidateCommentRejectsMalformedValues(t *testing.T) {
	cases := []struct {
		name string
		tags nostr.Tags
		want string
	}{
		{
			name: "short event id",
			tags: nostr.Tags{
				{"E", "abc"},
				{"K", "1063"},
				{"P", nip22Pubkey},
				{"e", nip22EventID},
				{"k", "1063"},
			},
			want: "invalid event ID",
		},
		{
			name: "non-hex event id",
			tags: nostr.Tags{
				{"E", strings.Repeat("z", 64)},
				{"K", "1063"},
				{"P", nip22Pubkey},
				{"e", nip22EventID},
				{"k", "1063"},
			},
			want: "invalid event ID",
		},
		{
			name: "address with two segments",
			tags: nostr.Tags{
				{"A", "30023:" + nip22Pubkey},
				{"K", "30023"},
				{"P", nip22Pubkey},
				{"a", nip22Addr},
				{"k", "30023"},
			},
			want: "invalid address",
		},
		{
			name: "address with a non-numeric kind",
			tags: nostr.Tags{
				{"A", "note:" + nip22Pubkey + ":x"},
				{"K", "30023"},
				{"P", nip22Pubkey},
				{"a", nip22Addr},
				{"k", "30023"},
			},
			want: "invalid kind",
		},
		{
			name: "address with an empty d tag",
			tags: nostr.Tags{
				{"A", "30023:" + nip22Pubkey + ":"},
				{"K", "30023"},
				{"P", nip22Pubkey},
				{"a", nip22Addr},
				{"k", "30023"},
			},
			want: "empty d-tag",
		},
		{
			name: "malformed P pubkey",
			tags: nostr.Tags{
				{"E", nip22EventID},
				{"K", "1063"},
				{"P", "not-a-pubkey"},
				{"e", nip22EventID},
				{"k", "1063"},
			},
			want: "invalid pubkey in 'P'",
		},
		{
			name: "malformed p pubkey",
			tags: nostr.Tags{
				{"E", nip22EventID},
				{"K", "1063"},
				{"P", nip22Pubkey},
				{"e", nip22EventID},
				{"k", "1063"},
				{"p", "nope"},
			},
			want: "invalid pubkey in 'p'",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evt := nip22RootEvent()
			evt.Tags = tc.tags
			err := ValidateCommentScope(evt)
			if err == nil {
				t.Fatalf("%s accepted", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestValidateCommentKeepsExistingChecks(t *testing.T) {
	t.Run("wrong kind", func(t *testing.T) {
		evt := nip22RootEvent()
		evt.Kind = 1
		if err := ValidateComment(evt); err == nil {
			t.Fatal("kind 1 accepted as a comment")
		}
	})

	t.Run("empty content", func(t *testing.T) {
		evt := nip22RootEvent()
		evt.Content = ""
		if err := ValidateComment(evt); err == nil {
			t.Fatal("empty content accepted")
		}
	})
}

func TestValidateCommentMultipleParentTags(t *testing.T) {
	evt := nip22RootEvent()
	evt.Tags = nostr.Tags{
		{"E", nip22EventID, "wss://example.relay", nip22Pubkey},
		{"K", "1063"},
		{"P", nip22Pubkey},
		{"e", nip22ParentID, "wss://example.relay", nip22Pubkey},
		{"e", nip22EventID, "wss://example.relay", nip22Pubkey},
		{"k", "1111"},
		{"p", nip22Pubkey},
	}
	if err := ValidateCommentScope(evt); err != nil {
		t.Fatalf("multiple parent tags rejected: %v", err)
	}
}

func TestIsComment(t *testing.T) {
	if !IsComment(&nostr.Event{Kind: 1111}) {
		t.Fatal("kind 1111 not recognised as a comment")
	}
	if IsComment(&nostr.Event{Kind: 1}) {
		t.Fatal("kind 1 reported as a comment")
	}
}
