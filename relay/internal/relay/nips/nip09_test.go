package nips

import (
	"errors"
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

func TestValidateDeletionAuthUsesOwnerLookup(t *testing.T) {
	const target = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tests := []struct {
		name       string
		authorized bool
		lookupErr  error
		wantErr    string
	}{
		{name: "owned target", authorized: true},
		{name: "unknown or foreign target", wantErr: "unauthorized or unknown"},
		{name: "database failure", lookupErr: errors.New("database offline"), wantErr: "database offline"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateDeletionAuth(
				[]nostr.Tag{{"e", target}}, "deleter",
				func(eventID, pubkey string) (bool, error) {
					if eventID != target || pubkey != "deleter" {
						t.Fatalf("unexpected owner lookup: %s %s", eventID, pubkey)
					}
					return test.authorized, test.lookupErr
				},
			)
			if test.wantErr == "" && err != nil {
				t.Fatalf("owned deletion rejected: %v", err)
			}
			if test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)) {
				t.Fatalf("error %v does not contain %q", err, test.wantErr)
			}
		})
	}
}

func TestValidateDeletionAuthChecksAddressableOwner(t *testing.T) {
	err := ValidateDeletionAuth(
		[]nostr.Tag{{"a", "30000:deleter:profile"}}, "deleter",
		func(string, string) (bool, error) {
			t.Fatal("addressable deletion must not query an event ID")
			return false, nil
		},
	)
	if err != nil {
		t.Fatalf("author-owned addressable deletion rejected: %v", err)
	}
}
