package relay

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Shugur-Network/relay/internal/config"
	"github.com/Shugur-Network/relay/internal/constants"
	"github.com/Shugur-Network/relay/internal/relay/nips"
	nostr "github.com/nbd-wtf/go-nostr"
)

func TestValidateEventRejectsMalformedExpirationTag(t *testing.T) {
	cfg := &config.Config{
		Relay: config.RelayConfig{
			MinPowDifficulty: 0,
			ThrottlingConfig: config.ThrottlingConfig{MaxContentLen: 64000},
		},
	}
	validator := NewPluginValidator(cfg, nil)
	secretKey := nostr.GeneratePrivateKey()
	event := nostr.Event{
		Kind:      1,
		CreatedAt: nostr.Now(),
		Tags:      nostr.Tags{nostr.Tag{"expiration", "not-a-timestamp"}},
		Content:   "malformed expiration regression",
	}
	if err := event.Sign(secretKey); err != nil {
		t.Fatalf("sign test event: %v", err)
	}

	valid, reason := validator.ValidateEvent(context.Background(), event)
	if valid {
		t.Fatalf("malformed expiration event was accepted: %s", reason)
	}
	if !strings.Contains(reason, "invalid expiration tag") {
		t.Fatalf("unexpected rejection reason: %s", reason)
	}
}

func TestValidateEventAllowsAddressableKeyPackageKind(t *testing.T) {
	cfg := &config.Config{
		Relay: config.RelayConfig{
			MinPowDifficulty: 0,
			ThrottlingConfig: config.ThrottlingConfig{MaxContentLen: 64000},
		},
	}
	validator := NewPluginValidator(cfg, nil)
	secretKey := nostr.GeneratePrivateKey()
	event := nostr.Event{
		Kind:      30443,
		CreatedAt: nostr.Now(),
		Tags: nostr.Tags{
			nostr.Tag{"d", "test-key-package"},
			nostr.Tag{"encoding", "base64"},
		},
		Content: "SGVsbG8=",
	}
	if err := event.Sign(secretKey); err != nil {
		t.Fatalf("sign test event: %v", err)
	}

	valid, reason := validator.ValidateEvent(context.Background(), event)
	if !valid {
		t.Fatalf("addressable KeyPackage event rejected: %s", reason)
	}
}

func TestValidateEventAllowsOpaqueNIP78ContentWithoutPTag(t *testing.T) {
	cfg := &config.Config{
		Relay: config.RelayConfig{
			MinPowDifficulty: 0,
			ThrottlingConfig: config.ThrottlingConfig{MaxContentLen: 64000},
		},
	}
	validator := NewPluginValidator(cfg, nil)
	secretKey := nostr.GeneratePrivateKey()
	event := nostr.Event{
		Kind:      30078,
		CreatedAt: nostr.Now(),
		Tags:      nostr.Tags{nostr.Tag{"d", "user-prefs"}},
		Content:   "AgFzdG9yZWQtY2lwaGVydGV4dA==",
	}
	if err := event.Sign(secretKey); err != nil {
		t.Fatalf("sign test event: %v", err)
	}

	valid, reason := validator.ValidateEvent(context.Background(), event)
	if !valid {
		t.Fatalf("opaque NIP-78 event rejected: %s", reason)
	}
}

// TestValidateEventEnforcesAdvertisedCreatedAtWindow pins the validator to the
// same bounds NIP-11 advertises.
//
// The advertised window used to be `0`/`0` while the validator enforced a real
// one, so a client reading NIP-11 learned nothing. The lower bound is a fixed
// instant and the upper bound is relative to the receiving clock; asserting both
// against constants.OldestAcceptedEventTime and constants.MaxFutureEventSeconds
// is what keeps the document and the enforcement from drifting apart again.
func TestValidateEventEnforcesAdvertisedCreatedAtWindow(t *testing.T) {
	newValidator := func() *PluginValidator {
		cfg := &config.Config{
			Relay: config.RelayConfig{
				MinPowDifficulty: 0,
				ThrottlingConfig: config.ThrottlingConfig{MaxContentLen: 64000},
			},
		}
		return NewPluginValidator(cfg, nil)
	}

	tests := []struct {
		name      string
		createdAt int64
		wantValid bool
		wantIn    string
	}{
		{
			// One second inside the lower bound must still be accepted, or the
			// advertised bound is off by a second in the rejecting direction.
			name:      "one second newer than lower bound",
			createdAt: constants.OldestAcceptedEventTime + 1,
			wantValid: true,
		},
		{
			name:      "older than lower bound",
			createdAt: constants.OldestAcceptedEventTime - 1,
			wantValid: false,
			wantIn:    "too old",
		},
		{
			name:      "at future window edge",
			createdAt: time.Now().Unix() + constants.MaxFutureEventSeconds - 1,
			wantValid: true,
		},
		{
			name:      "beyond future window",
			createdAt: time.Now().Unix() + constants.MaxFutureEventSeconds + 60,
			wantValid: false,
			wantIn:    "too far in the future",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			secretKey := nostr.GeneratePrivateKey()
			event := nostr.Event{
				Kind:      1,
				CreatedAt: nostr.Timestamp(tt.createdAt),
				Content:   "created_at window regression",
			}
			if err := event.Sign(secretKey); err != nil {
				t.Fatalf("sign test event: %v", err)
			}

			valid, reason := newValidator().ValidateEvent(context.Background(), event)
			if valid != tt.wantValid {
				t.Fatalf("ValidateEvent() valid = %v (%s), want %v", valid, reason, tt.wantValid)
			}
			if !tt.wantValid && !strings.Contains(reason, tt.wantIn) {
				t.Errorf("rejection reason %q does not contain %q", reason, tt.wantIn)
			}
		})
	}
}

// warnFirstTestPubkey is a valid 32-byte hex pubkey for the warn-first fixtures.
const warnFirstTestPubkey = "3698dce79f3b443cb8d62877630c7954bbcf6b920f5b78b3d3e2a90cf18f1fed"

// TestWarnFirstValidatorsDoNotReject pins the warn-first rollout contract.
//
// NIP-84/88/99/B7 are newly enforced against populations whose real-world
// conformance was measured but is not guaranteed. warnThen must therefore
// count and log a violation without rejecting the event; rejecting now would
// silently drop events from clients that predate the rule.
//
// The assertion is on the observable outcome: a malformed event of each kind
// still validates, while the same malformed event is rejected when the
// underlying validator is called directly. That second half is the negative
// control -- without it, a warnThen that swallowed every error unconditionally
// would pass.
func TestWarnFirstValidatorsDoNotReject(t *testing.T) {
	cfg := &config.Config{
		Relay: config.RelayConfig{
			MinPowDifficulty: 0,
			ThrottlingConfig: config.ThrottlingConfig{MaxContentLen: 64000},
		},
	}
	validator := NewPluginValidator(cfg, nil)

	tests := []struct {
		name    string
		kind    int
		content string
		tags    nostr.Tags
		check   func(nostr.Event) error
	}{
		{
			name:  "NIP-84 quote highlight missing mention",
			kind:  9802,
			tags:  nostr.Tags{{"comment", "nice"}, {"p", warnFirstTestPubkey}},
			check: nips.ValidateHighlight,
		},
		{
			name:  "NIP-88 poll with no options",
			kind:  1068,
			tags:  nostr.Tags{{"relay", "wss://relay.example.com"}},
			check: nips.ValidatePoll,
		},
		{
			name:  "NIP-99 non-numeric price",
			kind:  30402,
			tags:  nostr.Tags{{"price", "free", "USD"}},
			check: nips.ValidateClassified,
		},
		{
			name:  "NIP-B7 non-http server URL",
			kind:  10063,
			tags:  nostr.Tags{{"server", "ftp://blossom.example.com"}},
			check: nips.ValidateBlossomServerList,
		},
		{
			name:  "NIP-66 bare hostname d tag",
			kind:  30166,
			tags:  nostr.Tags{{"d", "relay.example.com"}},
			check: nips.ValidateRelayDiscovery,
		},
		{
			name:  "NIP-71 video without imeta",
			kind:  21,
			tags:  nostr.Tags{{"title", "no media"}},
			check: nips.ValidateVideoEvent,
		},
		{
			name:  "NIP-75 goal without relays",
			kind:  9041,
			tags:  nostr.Tags{{"amount", "210000"}},
			check: nips.ValidateZapGoal,
		},
		{
			name:  "NIP-30 emoji shortcode with a space",
			kind:  1,
			tags:  nostr.Tags{{"emoji", "Big Brain", "https://example.com/e.png"}},
			check: nips.ValidateEmojiEvent,
		},
		{
			name: "NIP-32 label mark matching no namespace",
			kind: 1985,
			tags: nostr.Tags{
				{"L", "one"},
				{"l", "a", "two"},
				{"p", warnFirstTestPubkey},
			},
			check: nips.ValidateLabel,
		},
		{
			name:  "NIP-34 repo announcement without d",
			kind:  30617,
			tags:  nostr.Tags{{"name", "ngit"}},
			check: nips.ValidateGitEvent,
		},
		{
			name:  "NIP-35 torrent with a v2 hash",
			kind:  2003,
			tags:  nostr.Tags{{"x", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
			check: nips.ValidateTorrent,
		},
		{
			// Content must be non-empty, or a blank deletion is assumed and the
			// base64 check is skipped by design.
			name:    "NIP-37 draft wrap with plaintext content",
			kind:    31234,
			content: `{"content":"secret draft"}`,
			tags:    nostr.Tags{{"d", "draft-1"}, {"k", "1"}},
			check:   nips.ValidateDraftWrap,
		},
		{
			name:  "NIP-38 status without d",
			kind:  30315,
			tags:  nostr.Tags{{"r", "https://example.com"}},
			check: nips.ValidateUserStatus,
		},
		{
			name:  "NIP-39 i tag with uppercase provider",
			kind:  10011,
			tags:  nostr.Tags{{"i", "GitHub:semisol", "proof"}},
			check: nips.ValidateExternalIdentity,
		},
		{
			name:  "NIP-73 isbn with hyphens",
			kind:  1,
			tags:  nostr.Tags{{"i", "isbn:978-0-7653-8203-0"}, {"k", "isbn"}},
			check: nips.ValidateExternalContentTags,
		},
		{
			// The real-world shape: 96,446 stored repost `e` tags have an empty
			// third element, so this must stay accepted during warn-first.
			name:  "NIP-18 repost with empty relay url",
			kind:  6,
			tags:  nostr.Tags{{"e", "3affff80f8cf432829040a1a294c25b628aa8e56c2ad9ab0701024425d0ec7e0", ""}},
			check: nips.ValidateNIP18Event,
		},
		{
			// 6,657 production events carry a camelCase `t` tag; clients
			// publish both cases side by side, so this must stay accepted.
			name:  "NIP-24 camelCase hashtag",
			kind:  1,
			tags:  nostr.Tags{{"t", "Javelin"}, {"t", "javelin"}},
			check: nips.ValidateHashtags,
		},
		{
			// 425 of 9,537 stored comments (4.5%) violate at least one NIP-22
			// case rule -- 388 have no `P` author tag, 79 no `K`, 19 no `p`, 9
			// no root scope at all. This is the shape the relay must keep
			// accepting while the rule is warn-first.
			name:    "NIP-22 lowercase-only scope",
			kind:    1111,
			content: "comment without a root scope",
			tags:    nostr.Tags{{"e", "3affff80f8cf432829040a1a294c25b628aa8e56c2ad9ab0701024425d0ec7e0"}, {"k", "1"}, {"p", warnFirstTestPubkey}},
			check:   func(e nostr.Event) error { return nips.ValidateCommentScope(&e) },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Negative control: the raw validator must reject this event, or the
			// test below proves nothing.
			if err := tt.check(nostr.Event{Kind: tt.kind, PubKey: warnFirstTestPubkey, Content: tt.content, Tags: tt.tags}); err == nil {
				t.Fatalf("%s: raw validator accepted the malformed event; the warn-first assertion would be vacuous", tt.name)
			}

			secretKey := nostr.GeneratePrivateKey()
			content := tt.content
			if content == "" {
				content = "warn-first regression"
			}
			event := nostr.Event{
				Kind:      tt.kind,
				CreatedAt: nostr.Now(),
				PubKey:    warnFirstTestPubkey,
				Tags:      tt.tags,
				Content:   content,
			}
			if err := event.Sign(secretKey); err != nil {
				t.Fatalf("sign test event: %v", err)
			}

			valid, reason := validator.ValidateEvent(context.Background(), event)
			if !valid {
				t.Errorf("warn-first validator rejected the event: %s", reason)
			}
		})
	}
}

// TestWarnFirstDoesNotRelaxEnforcedChecks is the other half of the NIP-22
// rollout: warnThen must cover only the NEW scope rules, not the checks that
// were already rejecting.
//
// The first attempt wrapped the whole of ValidateComment in warnThen, which made
// an empty comment acceptable -- a guard clients rely on, silently dropped by a
// change that was only meant to relax the root/parent case rules. This test
// fails against that version.
func TestWarnFirstDoesNotRelaxEnforcedChecks(t *testing.T) {
	cfg := &config.Config{
		Relay: config.RelayConfig{
			MinPowDifficulty: 0,
			ThrottlingConfig: config.ThrottlingConfig{MaxContentLen: 64000},
		},
	}
	validator := NewPluginValidator(cfg, nil)

	// A comment that satisfies every scope rule but has no content.
	event := nostr.Event{
		Kind:      1111,
		CreatedAt: nostr.Now(),
		PubKey:    warnFirstTestPubkey,
		Content:   "",
		Tags: nostr.Tags{
			{"E", "3affff80f8cf432829040a1a294c25b628aa8e56c2ad9ab0701024425d0ec7e0"},
			{"K", "1"},
			{"P", warnFirstTestPubkey},
			{"e", "3affff80f8cf432829040a1a294c25b628aa8e56c2ad9ab0701024425d0ec7e0"},
			{"k", "1"},
			{"p", warnFirstTestPubkey},
		},
	}
	if err := event.Sign(nostr.GeneratePrivateKey()); err != nil {
		t.Fatalf("sign test event: %v", err)
	}

	valid, reason := validator.ValidateEvent(context.Background(), event)
	if valid {
		t.Fatal("empty comment accepted: warnThen is covering an enforced check")
	}
	if !strings.Contains(reason, "content") {
		t.Fatalf("unexpected rejection reason: %s", reason)
	}
}

// TestValidateEventEnforcesNIP90TagShapes pins that the NIP-90 ranges reach the
// validator instead of being accepted unconditionally.
//
// These kinds were accepted with no validation at all while NIP-11 did not
// advertise NIP-90, so an operator could not tell what the relay was storing.
// The base ValidateEvent only gates the kind; the tag-shape checks live in
// ValidateAndProcessEvent, so this asserts the kind is admitted and the
// malformed shapes are caught by the NIP-90 validator directly.
func TestValidateEventEnforcesNIP90TagShapes(t *testing.T) {
	cfg := &config.Config{
		Relay: config.RelayConfig{
			MinPowDifficulty: 0,
			ThrottlingConfig: config.ThrottlingConfig{MaxContentLen: 64000},
		},
	}
	validator := NewPluginValidator(cfg, nil)

	for _, kind := range []int{5000, 5999, 6000, 6999, 7000} {
		event := nostr.Event{Kind: kind, CreatedAt: nostr.Now(), Content: ""}
		if err := event.Sign(nostr.GeneratePrivateKey()); err != nil {
			t.Fatalf("sign kind %d: %v", kind, err)
		}
		if valid, reason := validator.ValidateEvent(context.Background(), event); !valid {
			t.Errorf("NIP-90 kind %d rejected as unsupported: %s", kind, reason)
		}
	}

	// The tag-shape rules must actually be enforced, not just the kind admitted.
	// Without these the test above would pass against a build that accepts
	// everything in the range.
	bad := nostr.Event{
		Kind:      5000,
		CreatedAt: nostr.Now(),
		Tags:      nostr.Tags{{"bid", "free"}},
	}
	if err := bad.Sign(nostr.GeneratePrivateKey()); err != nil {
		t.Fatalf("sign malformed request: %v", err)
	}
	if valid, reason := validator.ValidateEvent(context.Background(), bad); valid {
		t.Error("job request with a non-numeric bid accepted")
	} else if !strings.Contains(reason, "NIP-90") {
		t.Errorf("unexpected reason for malformed request: %s", reason)
	}

	// 7001 is outside the reserved range and must stay unsupported.
	event := nostr.Event{Kind: 7001, CreatedAt: nostr.Now()}
	if err := event.Sign(nostr.GeneratePrivateKey()); err != nil {
		t.Fatalf("sign kind 7001: %v", err)
	}
	if valid, reason := validator.ValidateEvent(context.Background(), event); valid {
		t.Error("kind 7001 accepted; it is outside the NIP-90 range")
	} else if !strings.Contains(reason, "unsupported event kind") {
		t.Errorf("unexpected reason for kind 7001: %s", reason)
	}
}
