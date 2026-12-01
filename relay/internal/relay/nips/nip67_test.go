package nips

import (
	"reflect"
	"testing"
)

// TestEOSEHintsForSubscription covers the hint array for each combination of
// authentication state and whether the filter can match withheld events.
//
// The "finish" hint must survive every case: it is the only hint this relay
// emitted before NIP-67 was implemented, so dropping it would silently change
// the meaning of every EOSE for existing clients.
func TestEOSEHintsForSubscription(t *testing.T) {
	tests := []struct {
		name          string
		authenticated bool
		mayMatchGated bool
		want          []string
	}{
		{
			name:          "unauthenticated and gated events possible",
			authenticated: false,
			mayMatchGated: true,
			want:          []string{EOSEHintAuth, EOSEHintFinish},
		},
		{
			name:          "authenticated has nothing to unlock",
			authenticated: true,
			mayMatchGated: true,
			want:          []string{EOSEHintFinish},
		},
		{
			name:          "unauthenticated but filter cannot match gated events",
			authenticated: false,
			mayMatchGated: false,
			want:          []string{EOSEHintFinish},
		},
		{
			name:          "authenticated and no gated events possible",
			authenticated: true,
			mayMatchGated: false,
			want:          []string{EOSEHintFinish},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EOSEHintsForSubscription(tt.authenticated, tt.mayMatchGated)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("EOSEHintsForSubscription(%v, %v) = %v, want %v",
					tt.authenticated, tt.mayMatchGated, got, tt.want)
			}
		})
	}
}

// TestEOSEHintsAlwaysIncludeFinish is the backward-compatibility guard: the
// pre-NIP-67 hint array was exactly ["finish"], and that has to remain the
// suffix of every array this relay emits.
func TestEOSEHintsAlwaysIncludeFinish(t *testing.T) {
	for _, authenticated := range []bool{true, false} {
		for _, mayMatchGated := range []bool{true, false} {
			hints := EOSEHintsForSubscription(authenticated, mayMatchGated)
			if len(hints) == 0 || hints[len(hints)-1] != EOSEHintFinish {
				t.Errorf("hints for (%v, %v) = %v, want finish last",
					authenticated, mayMatchGated, hints)
			}
		}
	}
}

// TestFilterMayMatchAuthGatedEvents pins the reachability rule.
//
// A filter that names a gated kind outright is rejected with CLOSED
// auth-required before EOSE, so reporting true for it would describe a hint that
// is never sent. What the hint is actually for is the filter that succeeds while
// still being able to match withheld events -- no `kinds` at all.
func TestFilterMayMatchAuthGatedEvents(t *testing.T) {
	tests := []struct {
		name  string
		kinds []int
		want  bool
	}{
		{"no kinds matches everything", nil, true},
		{"empty slice matches everything", []int{}, true},
		{"non-gated kind only", []int{1}, false},
		{"several non-gated kinds", []int{1, 7, 30023}, false},
		{"gated kind among non-gated", []int{1, 14}, true},
		{"gift wrap", []int{1059}, true},
		{"seal", []int{13}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FilterMayMatchAuthGatedEvents(tt.kinds); got != tt.want {
				t.Errorf("FilterMayMatchAuthGatedEvents(%v) = %v, want %v",
					tt.kinds, got, tt.want)
			}
		})
	}
}

// TestIsAuthGatedKind guards the kind set itself. NIP-17's private direct
// message (14), file message (15) and NIP-59's gift wrap (1059) are the kinds
// the relay withholds; NIP-04's kind 4 is included because the relay gates it
// on the same path.
func TestIsAuthGatedKind(t *testing.T) {
	gated := []int{4, 14, 15, 1059}
	for _, kind := range gated {
		if !IsAuthGatedKind(kind) {
			t.Errorf("kind %d must be auth-gated", kind)
		}
	}
	for _, kind := range []int{0, 1, 7, 13, 10050, 30023} {
		if IsAuthGatedKind(kind) {
			t.Errorf("kind %d must not be auth-gated", kind)
		}
	}
}
