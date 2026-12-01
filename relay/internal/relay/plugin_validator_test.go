package relay

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Shugur-Network/relay/internal/config"
	"github.com/Shugur-Network/relay/internal/constants"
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
