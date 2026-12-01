package relay

import (
	"testing"

	"github.com/Shugur-Network/relay/internal/constants"
)

// TestParseFilterPreservesExplicitLimitZero is the regression test for the
// omitted-vs-zero collapse described on normalizeFilter.
//
// parseFilterFromRaw is the single entry point for REQ and COUNT filters, so it
// is the only place the presence of `"limit"` can be observed. Once the raw JSON
// has been through this function the distinction is carried by LimitZero, and
// any later coercion that ignores it turns `limit:0` back into a full page.
func TestParseFilterPreservesExplicitLimitZero(t *testing.T) {
	f, err := parseFilterFromRaw(map[string]interface{}{
		"kinds": []interface{}{1},
		"limit": 0,
	})
	if err != nil {
		t.Fatalf("parseFilterFromRaw: %v", err)
	}
	if !f.LimitZero {
		t.Error("explicit \"limit\":0 lost its presence flag")
	}
	if f.Limit != 0 {
		t.Errorf("explicit \"limit\":0 resolved to %d, want 0", f.Limit)
	}
}

// TestParseFilterOmittedLimitUsesDefault is the other half of the pair: a filter
// with no `limit` key at all must still receive the relay default, otherwise
// every ordinary REQ would return no stored events.
func TestParseFilterOmittedLimitUsesDefault(t *testing.T) {
	f, err := parseFilterFromRaw(map[string]interface{}{
		"kinds": []interface{}{1},
	})
	if err != nil {
		t.Fatalf("parseFilterFromRaw: %v", err)
	}
	if f.LimitZero {
		t.Error("an omitted limit was reported as an explicit limit:0")
	}
	if f.Limit != constants.MaxLimit {
		t.Errorf("omitted limit resolved to %d, want %d", f.Limit, constants.MaxLimit)
	}
}

// TestParseFilterCapsOversizedLimit keeps the accepted limit within the value
// advertised as NIP-11 `max_limit`.
func TestParseFilterCapsOversizedLimit(t *testing.T) {
	f, err := parseFilterFromRaw(map[string]interface{}{
		"kinds": []interface{}{1},
		"limit": constants.MaxLimit * 10,
	})
	if err != nil {
		t.Fatalf("parseFilterFromRaw: %v", err)
	}
	if f.Limit != constants.MaxLimit {
		t.Errorf("oversized limit resolved to %d, want %d", f.Limit, constants.MaxLimit)
	}
}
