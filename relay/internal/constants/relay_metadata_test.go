package constants

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Shugur-Network/relay/internal/config"
)

func TestDefaultSupportedNIPsCanonicalRegistry(t *testing.T) {
	expected := []string{
		"NIP-01", "NIP-02", "NIP-05", "NIP-07", "NIP-09", "NIP-10", "NIP-11", "NIP-13", "NIP-17", "NIP-18",
		"NIP-19", "NIP-21", "NIP-22", "NIP-23", "NIP-24", "NIP-25", "NIP-27", "NIP-29", "NIP-30", "NIP-32",
		"NIP-34", "NIP-35", "NIP-36", "NIP-37", "NIP-38", "NIP-39", "NIP-40", "NIP-42", "NIP-43", "NIP-44",
		"NIP-45", "NIP-46", "NIP-47", "NIP-48", "NIP-49", "NIP-50", "NIP-51", "NIP-52", "NIP-53", "NIP-5A",
		"NIP-54", "NIP-56", "NIP-57", "NIP-58", "NIP-59", "NIP-60", "NIP-61", "NIP-62", "NIP-64", "NIP-65",
		"NIP-66", "NIP-67", "NIP-69", "NIP-70", "NIP-71", "NIP-73", "NIP-75", "NIP-77", "NIP-78", "NIP-84", "NIP-85",
		"NIP-86", "NIP-87", "NIP-88", "NIP-89", "NIP-90", "NIP-92", "NIP-94", "NIP-98", "NIP-99", "NIP-7D", "NIP-A0",
		"NIP-A4", "NIP-B0", "NIP-C0", "NIP-F4", "NIP-CC", "NIP-C7", "NIP-B7",
	}

	actual := make([]string, 0, len(DefaultSupportedNIPs))
	for _, raw := range DefaultSupportedNIPs {
		switch value := raw.(type) {
		case int:
			actual = append(actual, fmt.Sprintf("NIP-%02d", value))
		case string:
			actual = append(actual, "NIP-"+value)
		default:
			t.Fatalf("unsupported registry value type %T", raw)
		}
	}

	if len(actual) != 79 {
		t.Fatalf("DefaultSupportedNIPs contains %d entries, want 79", len(actual))
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("DefaultSupportedNIPs drifted\n got: %v\nwant: %v", actual, expected)
	}
}

// TestAdvertisedCreatedAtWindowMatchesEnforcedWindow is the regression test for
// a NIP-11 document that advertised `created_at_lower_limit: 0` and
// `created_at_upper_limit: 0` while the validator enforced a real window.
//
// The two fields are non-omitempty in go-nostr, so an unpopulated document still
// carries them -- as 0, which a client cannot tell apart from "no limit". The
// bounds advertised here are the same constants PluginValidator rejects against,
// so the assertion is that the advertised window is non-degenerate and ordered,
// not merely that the fields exist.
func TestAdvertisedCreatedAtWindowMatchesEnforcedWindow(t *testing.T) {
	if OldestAcceptedEventTime <= 0 {
		t.Errorf("created_at_lower_limit is %d; a client reads 0 as \"no limit\"",
			OldestAcceptedEventTime)
	}
	if MaxFutureEventSeconds <= 0 {
		t.Errorf("MaxFutureEventSeconds is %d, want a positive window",
			MaxFutureEventSeconds)
	}

	// The lower bound has to be in the past and the upper bound in the future,
	// or the window excludes the present and nothing could ever be published.
	now := time.Now().Unix()
	if OldestAcceptedEventTime >= now {
		t.Errorf("created_at_lower_limit %d is not in the past (now %d)",
			OldestAcceptedEventTime, now)
	}
	if upper := now + MaxFutureEventSeconds; upper <= now {
		t.Errorf("created_at_upper_limit %d is not in the future (now %d)", upper, now)
	}
}

// TestMaxLimitIsAdvertisedAndEnforced keeps the advertised `max_limit` and the
// cap applied to REQ filters reading one constant. They were 100 and 500
// respectively, so a client that sized a page from the relay's own NIP-11
// document was capped at a fifth of what it asked for.
//
// The assertion is that the advertised document reports the same number the
// enforcement path uses, which is what makes the two impossible to drift.
func TestMaxLimitIsAdvertisedAndEnforced(t *testing.T) {
	if MaxLimit <= 0 {
		t.Fatalf("MaxLimit is %d, want a positive cap", MaxLimit)
	}

	// A configured public key keeps identity loading off the filesystem: with an
	// empty key GetOrCreateRelayIdentityWithConfig reads and possibly creates a
	// key file, which a unit test must not do.
	cfg := &config.Config{}
	cfg.Relay.PublicKey = strings.Repeat("ab", 32)

	doc := DefaultRelayMetadata(cfg)
	if doc.Limitation == nil {
		t.Fatal("NIP-11 document has no limitation block")
	}
	if doc.Limitation.MaxLimit != MaxLimit {
		t.Errorf("advertised max_limit is %d, enforced cap is %d",
			doc.Limitation.MaxLimit, MaxLimit)
	}
	// An omitted `limit` resolves to the cap, so the advertised default must
	// equal it rather than being absent (omitempty would hide it).
	if doc.Limitation.DefaultLimit != MaxLimit {
		t.Errorf("advertised default_limit is %d, want %d",
			doc.Limitation.DefaultLimit, MaxLimit)
	}
	if doc.Limitation.CreatedAtLowerLimit != OldestAcceptedEventTime {
		t.Errorf("advertised created_at_lower_limit is %d, enforced bound is %d",
			doc.Limitation.CreatedAtLowerLimit, OldestAcceptedEventTime)
	}
	// The upper bound is relative to now, so it must be within the window
	// rather than exactly equal to a value captured at build time.
	if got, want := doc.Limitation.CreatedAtUpperLimit,
		time.Now().Unix()+MaxFutureEventSeconds; got < want-5 || got > want+5 {
		t.Errorf("advertised created_at_upper_limit is %d, want ~%d", got, want)
	}
}
