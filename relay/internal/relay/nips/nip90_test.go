package nips

import (
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

const (
	nip90RequestID = "768ac8720cdeb59227cf95e98b66560ef03d8bc9a90d721779e76e68fb42f5e6"
	nip90Pubkey    = "3721e07b079525289877c366ccab47112bdff3d1b44758ca333feb2dbbbbe5bb"
	nip90Customer  = "3c9849383bdea883b0bd16fece1ed36d37e37cdde3ce43b17ea4e9192ec11289"
)

// nip90Request is the spec's speech-to-text request shape.
func nip90Request() nostr.Event {
	return nostr.Event{
		Kind:    5000,
		PubKey:  nip90Customer,
		Content: "",
		Tags: nostr.Tags{
			{"i", nip90RequestID, "event", "wss://relay.example.com", ""},
			{"output", "text/plain"},
			{"relays", "wss://relay.example.com"},
			{"bid", "1000"},
		},
	}
}

func TestValidateNIP90Request(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*nostr.Event)
		wantErr string
	}{
		{
			name:   "spec example",
			mutate: func(*nostr.Event) {},
		},
		{
			// The spec says "All tags are optional", so a bare request is valid.
			name: "no tags at all",
			mutate: func(e *nostr.Event) {
				e.Tags = nostr.Tags{}
			},
		},
		{
			name: "text input",
			mutate: func(e *nostr.Event) {
				e.Tags = nostr.Tags{{"i", "what is the capital of France?", "text"}}
			},
		},
		{
			// Production carries 47 of these; the spec does not define `route`,
			// but an unknown input type is not a malformed event.
			name: "unknown input type accepted",
			mutate: func(e *nostr.Event) {
				e.Tags = nostr.Tags{{"i", nip90RequestID, "route"}}
			},
		},
		{
			name: "empty output mime type",
			mutate: func(e *nostr.Event) {
				e.Tags = nostr.Tags{{"output", ""}}
			},
			wantErr: "mime type",
		},
		{
			name: "non-numeric bid",
			mutate: func(e *nostr.Event) {
				e.Tags = nostr.Tags{{"bid", "free"}}
			},
			wantErr: "millisats",
		},
		{
			name: "empty bid",
			mutate: func(e *nostr.Event) {
				e.Tags = nostr.Tags{{"bid", ""}}
			},
			wantErr: "millisats",
		},
		{
			name: "non-url relay",
			mutate: func(e *nostr.Event) {
				e.Tags = nostr.Tags{{"relays", "relay.example.com"}}
			},
			wantErr: "invalid relay URL",
		},
		{
			name: "encrypted params with p tag",
			mutate: func(e *nostr.Event) {
				e.Content = "BE2Y4xvS6HIY7TozIgbEl3sAHkdZoXyLRRkZv4fLPh3R7LtviLKAJM5qpkC7"
				e.Tags = nostr.Tags{{"p", nip90Pubkey}, {"encrypted"}}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := nip90Request()
			tt.mutate(&evt)
			err := ValidateNIP90Event(evt)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("valid request rejected: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("invalid request accepted, want %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestValidateNIP90Result(t *testing.T) {
	valid := func() nostr.Event {
		return nostr.Event{
			Kind:    6000,
			PubKey:  nip90Pubkey,
			Content: "the transcription",
			Tags: nostr.Tags{
				{"request", `{"kind":5000,"content":"","tags":[]}`},
				{"e", nip90RequestID, "wss://relay.example.com"},
				{"i", nip90RequestID},
				{"p", nip90Customer},
				{"amount", "1000", "lnbc1..."},
			},
		}
	}

	t.Run("spec example", func(t *testing.T) {
		if err := ValidateNIP90Event(valid()); err != nil {
			t.Fatalf("valid result rejected: %v", err)
		}
	})

	// 98 of 672 production results carry no `request` tag, so requiring one
	// would reject events clients are publishing now.
	t.Run("no request tag accepted", func(t *testing.T) {
		evt := valid()
		evt.Tags = nostr.Tags{{"e", nip90RequestID}, {"p", nip90Customer}}
		if err := ValidateNIP90Event(evt); err != nil {
			t.Fatalf("result without request tag rejected: %v", err)
		}
	})

	t.Run("encrypted output", func(t *testing.T) {
		evt := valid()
		evt.Content = "encrypted-payload"
		evt.Tags = nostr.Tags{
			{"request", `{"kind":5000,"content":"","tags":[]}`},
			{"e", nip90RequestID},
			{"p", nip90Customer},
			{"amount", "1000"},
			{"encrypted"},
		}
		if err := ValidateNIP90Event(evt); err != nil {
			t.Fatalf("encrypted result rejected: %v", err)
		}
	})

	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name:    "request tag is not JSON",
			tags:    nostr.Tags{{"request", "not json"}},
			wantErr: "as JSON",
		},
		{
			name:    "malformed e tag",
			tags:    nostr.Tags{{"e", "abc"}},
			wantErr: "invalid event ID",
		},
		{
			name:    "malformed p tag",
			tags:    nostr.Tags{{"p", "nope"}},
			wantErr: "invalid pubkey",
		},
		{
			name:    "non-numeric amount",
			tags:    nostr.Tags{{"amount", "lots"}},
			wantErr: "millisats",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := valid()
			evt.Tags = tt.tags
			err := ValidateNIP90Event(evt)
			if err == nil {
				t.Fatalf("invalid result accepted, want %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestValidateNIP90Feedback(t *testing.T) {
	valid := func() nostr.Event {
		return nostr.Event{
			Kind:    7000,
			PubKey:  nip90Pubkey,
			Content: "",
			Tags: nostr.Tags{
				{"status", "success", "done"},
				{"amount", "1000", "lnbc1..."},
				{"e", nip90RequestID, "wss://relay.example.com"},
				{"p", nip90Customer},
			},
		}
	}

	t.Run("spec example", func(t *testing.T) {
		if err := ValidateNIP90Event(valid()); err != nil {
			t.Fatalf("valid feedback rejected: %v", err)
		}
	})

	// Production has one `info` status that is not in the spec's table, and the
	// spec allows extra human-readable information.
	t.Run("unknown status accepted", func(t *testing.T) {
		evt := valid()
		evt.Tags = nostr.Tags{{"status", "info"}}
		if err := ValidateNIP90Event(evt); err != nil {
			t.Fatalf("unknown status rejected: %v", err)
		}
	})

	t.Run("no status tag accepted", func(t *testing.T) {
		evt := valid()
		evt.Tags = nostr.Tags{{"e", nip90RequestID}, {"p", nip90Customer}}
		if err := ValidateNIP90Event(evt); err != nil {
			t.Fatalf("feedback without status rejected: %v", err)
		}
	})

	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name:    "malformed e tag",
			tags:    nostr.Tags{{"e", "xyz"}},
			wantErr: "invalid event ID",
		},
		{
			name:    "malformed p tag",
			tags:    nostr.Tags{{"p", "xyz"}},
			wantErr: "invalid pubkey",
		},
		{
			// ParseInt accepts "-1", so the sign needs its own check.
			name:    "negative amount",
			tags:    nostr.Tags{{"amount", "-1"}},
			wantErr: "must not be negative",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := valid()
			evt.Tags = tt.tags
			err := ValidateNIP90Event(evt)
			if err == nil {
				t.Fatalf("invalid feedback accepted, want %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestValidateNIP90RejectsOtherKinds(t *testing.T) {
	// 7001 is outside the feedback kind and must not be treated as NIP-90.
	for _, kind := range []int{1, 4999, 7001, 7999} {
		if err := ValidateNIP90Event(nostr.Event{Kind: kind}); err == nil {
			t.Errorf("kind %d accepted as NIP-90", kind)
		}
	}
}

func TestNIP90ResultKindIsRequestPlusThousand(t *testing.T) {
	// The spec's one hard kind relationship: results are exactly 1000 above.
	for _, request := range []int{5000, 5001, 5999} {
		if got := nip90ResultKindForRequest(request); got != request+1000 {
			t.Errorf("request %d: result kind %d, want %d", request, got, request+1000)
		}
	}
}

func TestIsNIP90Event(t *testing.T) {
	for _, kind := range []int{5000, 5999, 6000, 6999, 7000} {
		if !IsNIP90Event(kind) {
			t.Errorf("kind %d not recognised as NIP-90", kind)
		}
	}
	for _, kind := range []int{4999, 7001, 1, 30023} {
		if IsNIP90Event(kind) {
			t.Errorf("kind %d wrongly recognised as NIP-90", kind)
		}
	}
}
