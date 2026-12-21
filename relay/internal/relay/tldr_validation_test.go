package relay

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	nostr "github.com/nbd-wtf/go-nostr"
	"github.com/psam21/ns/relay/internal/config"
)

const (
	testTldrEventID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testTldrAuthor  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestCanonicalTldrVectors(t *testing.T) {
	type vectors struct {
		Events         map[string]nostr.Event `json:"events"`
		InvalidVectors []struct {
			Name      string `json:"name"`
			Base      string `json:"base"`
			Overrides struct {
				Content *string     `json:"content"`
				Tags    *nostr.Tags `json:"tags"`
				Kind    *int        `json:"kind"`
			} `json:"overrides"`
			RepeatContent *struct {
				Character string `json:"character"`
				Count     int    `json:"count"`
			} `json:"repeatContent"`
			ExpectedCode string `json:"expectedCode"`
		} `json:"invalidVectors"`
	}
	data, err := os.ReadFile("testdata/tldr-event-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var canonical vectors
	if err := json.Unmarshal(data, &canonical); err != nil {
		t.Fatal(err)
	}
	if len(canonical.Events) != 4 {
		t.Fatalf("loaded %d canonical events, want 4", len(canonical.Events))
	}
	for name, event := range canonical.Events {
		t.Run(name, func(t *testing.T) {
			if got := event.GetID(); got != event.ID {
				t.Fatalf("canonical ID mismatch: got %s, want %s", got, event.ID)
			}
			valid, err := event.CheckSignature()
			if err != nil || !valid {
				t.Fatalf("canonical signature invalid: valid=%v err=%v", valid, err)
			}
			if _, err := validateTldrEvent(event); err != nil {
				t.Fatalf("canonical event rejected: %v", err)
			}
		})
	}
	for _, vector := range canonical.InvalidVectors {
		t.Run(vector.Name, func(t *testing.T) {
			event := canonical.Events[vector.Base]
			if vector.Overrides.Content != nil {
				event.Content = *vector.Overrides.Content
			}
			if vector.RepeatContent != nil {
				event.Content = strings.Repeat(vector.RepeatContent.Character, vector.RepeatContent.Count)
			}
			if vector.Overrides.Tags != nil {
				event.Tags = *vector.Overrides.Tags
			}
			if vector.Overrides.Kind != nil {
				event.Kind = *vector.Overrides.Kind
			}
			if vector.ExpectedCode == "invalid-signature" {
				valid, err := event.CheckSignature()
				if err == nil && valid && event.GetID() == event.ID {
					t.Fatal("tampered vector retained valid identity/signature")
				}
			} else if _, err := validateTldrEvent(event); err == nil {
				t.Fatal("invalid content/tag vector was accepted")
			}
		})
	}
}

func TestValidateTldrEventAcceptsThoughtAndDirectReply(t *testing.T) {
	thought := nostr.Event{Kind: tldrThoughtKind, Content: "A deliberate thought."}
	if _, err := validateTldrEvent(thought); err != nil {
		t.Fatalf("valid thought rejected: %v", err)
	}

	reply := nostr.Event{
		Kind:    tldrReplyKind,
		Content: "A direct reply.",
		Tags: nostr.Tags{
			{"E", testTldrEventID, "", testTldrAuthor},
			{"K", "2104"},
			{"P", testTldrAuthor},
			{"e", testTldrEventID, "", testTldrAuthor},
			{"k", "2104"},
			{"p", testTldrAuthor},
		},
	}
	parent, err := validateTldrEvent(reply)
	if err != nil {
		t.Fatalf("valid direct reply rejected: %v", err)
	}
	if parent.id != testTldrEventID || parent.author != testTldrAuthor {
		t.Fatalf("unexpected parent reference: %+v", parent)
	}
}

func TestValidateTldrContent(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr bool
	}{
		{name: "unicode whitespace", content: " \t\n\u00a0", wantErr: true},
		{name: "link", content: "See example.com", wantErr: true},
		{name: "URI", content: "Open custom:value", wantErr: true},
		{name: "email", content: "hello person@example.com", wantErr: true},
		{name: "210 graphemes", content: strings.Repeat("e\u0301", tldrMaxGraphemes)},
		{name: "211 graphemes", content: strings.Repeat("e\u0301", tldrMaxGraphemes+1), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateTldrEvent(nostr.Event{Kind: tldrThoughtKind, Content: tt.content})
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateTldrEvent() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestSharedTldrContentVectors(t *testing.T) {
	type vector struct {
		Name   string `json:"name"`
		Text   string `json:"text"`
		Repeat *struct {
			Text  string `json:"text"`
			Count int    `json:"count"`
		} `json:"repeat"`
		Valid bool   `json:"valid"`
		Code  string `json:"code"`
	}
	data, err := os.ReadFile("testdata/tldr-content-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []vector
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, vector := range vectors {
		t.Run(vector.Name, func(t *testing.T) {
			content := vector.Text
			if vector.Repeat != nil {
				content = strings.Repeat(vector.Repeat.Text, vector.Repeat.Count)
			}
			_, err := validateTldrEvent(nostr.Event{Kind: tldrThoughtKind, Content: content})
			if (err == nil) != vector.Valid {
				t.Fatalf("valid=%v, want %v; error=%v", err == nil, vector.Valid, err)
			}
			if err != nil && vector.Code == "content-too-long" && !strings.Contains(err.Error(), "grapheme clusters") {
				t.Fatalf("expected grapheme count rejection, got %v", err)
			}
			if err != nil && vector.Code == "content-has-link" && !strings.Contains(err.Error(), "links") {
				t.Fatalf("expected link rejection, got %v", err)
			}
			if err != nil && vector.Code == "content-empty" && !strings.Contains(err.Error(), "empty") {
				t.Fatalf("expected empty-content rejection, got %v", err)
			}
		})
	}
}

func TestValidateTldrThoughtTags(t *testing.T) {
	tests := []struct {
		name string
		tags nostr.Tags
		ok   bool
	}{
		{name: "three unique mentions", tags: nostr.Tags{{"p", testTldrAuthor}, {"p", testTldrEventID, "wss://relay.example"}, {"p", strings.Repeat("c", 64)}}, ok: true},
		{name: "four mentions", tags: nostr.Tags{{"p", testTldrAuthor}, {"p", testTldrEventID}, {"p", strings.Repeat("c", 64)}, {"p", strings.Repeat("d", 64)}}},
		{name: "empty tag", tags: nostr.Tags{{}}},
		{name: "invalid mention key", tags: nostr.Tags{{"p", "bad"}}},
		{name: "duplicate mention", tags: nostr.Tags{{"p", testTldrAuthor}, {"p", strings.ToUpper(testTldrAuthor)}}},
		{name: "unsupported tag", tags: nostr.Tags{{"e", testTldrEventID}}},
		{name: "valid disabled replies", tags: nostr.Tags{{"replies", "disabled"}}, ok: true},
		{name: "duplicate reply policy", tags: nostr.Tags{{"replies", "disabled"}, {"replies", "disabled"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateTldrThoughtTags(tt.tags)
			if (err == nil) != tt.ok {
				t.Fatalf("validateTldrThoughtTags() error = %v, want valid %v", err, tt.ok)
			}
		})
	}
}

func TestValidateTldrReplyTagsRejectsNestedAndUnknownReferences(t *testing.T) {
	tags := nostr.Tags{
		{"E", testTldrEventID, "", testTldrAuthor},
		{"K", "2104"},
		{"P", testTldrAuthor},
		{"e", testTldrEventID, "", testTldrAuthor},
		{"k", "1111"},
		{"p", testTldrAuthor},
	}
	if _, err := validateTldrReplyTags(tags); err == nil {
		t.Fatal("nested reply was accepted")
	}

	tags[4] = nostr.Tag{"k", "2104"}
	tags = append(tags, nostr.Tag{"t", "extra"})
	if _, err := validateTldrReplyTags(tags); err == nil {
		t.Fatal("unsupported reply tag was accepted")
	}
}

func TestValidateTldrReplyTagsRejectsMalformedReferences(t *testing.T) {
	valid := nostr.Tags{
		{"E", testTldrEventID, "", testTldrAuthor},
		{"K", "2104"},
		{"P", testTldrAuthor},
		{"e", testTldrEventID, "", testTldrAuthor},
		{"k", "2104"},
		{"p", testTldrAuthor},
	}
	tests := []struct {
		name string
		tags nostr.Tags
	}{
		{name: "empty tag", tags: append(append(nostr.Tags{}, valid...), nostr.Tag{})},
		{name: "duplicate root", tags: append(append(nostr.Tags{}, valid...), valid[0])},
		{name: "missing author", tags: append(nostr.Tags{}, valid[:2]...)},
		{name: "invalid event ID", tags: func() nostr.Tags {
			tags := append(nostr.Tags{}, valid...)
			tags[0][1] = "not-an-event-id"
			return tags
		}()},
		{name: "different root and parent", tags: func() nostr.Tags {
			tags := append(nostr.Tags{}, valid...)
			tags[3][1] = strings.Repeat("c", 64)
			return tags
		}()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := validateTldrReplyTags(test.tags); err == nil {
				t.Fatal("malformed TLDR reply references were accepted")
			}
		})
	}
}

func TestValidateAndProcessEventChecksSignatureBeforeDuplicateLookup(t *testing.T) {
	event := nostr.Event{
		Kind:      tldrThoughtKind,
		CreatedAt: nostr.Timestamp(1_700_000_000),
		Content:   "A deliberate thought.",
		PubKey:    strings.Repeat("0", 64),
		Sig:       strings.Repeat("0", 128),
	}
	event.ID = event.GetID()
	validator := &PluginValidator{limits: ValidationLimits{MaxContentLength: 1000}}

	valid, reason, err := validator.ValidateAndProcessEvent(t.Context(), event)
	if err != nil {
		t.Fatalf("signature rejection should not require database access: %v", err)
	}
	if valid || reason != "invalid: signature verification failed" {
		t.Fatalf("unexpected validation result: valid=%v reason=%q", valid, reason)
	}
}

func TestTldrUsesExistingTimestampLimits(t *testing.T) {
	validator := NewPluginValidator(&config.Config{
		Relay: config.RelayConfig{ThrottlingConfig: config.ThrottlingConfig{MaxContentLen: 64000}},
	}, nil)
	key := nostr.GeneratePrivateKey()
	for _, test := range []struct {
		name      string
		createdAt int64
		valid     bool
	}{
		{"oldest inclusive", 1609459200, true},
		{"before oldest", 1609459199, false},
		{"future boundary", time.Now().Unix() + 300, true},
		{"far future", time.Now().Unix() + 3600, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := nostr.Event{Kind: 2104, Content: "Timestamp boundary", Tags: nostr.Tags{}, CreatedAt: nostr.Timestamp(test.createdAt)}
			if err := event.Sign(key); err != nil {
				t.Fatal(err)
			}
			valid, reason := validator.ValidateEvent(t.Context(), event)
			if valid != test.valid {
				t.Fatalf("valid=%v reason=%s, want %v", valid, reason, test.valid)
			}
		})
	}
}
