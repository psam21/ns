package nips

import (
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

// TestValidateExternalIDNormalisation covers the spec's normalisation table.
// Each form is what makes two clients able to find each other's events, so a
// silently different normalisation is a real interop break rather than a nit.
func TestValidateExternalIDNormalisation(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		kind    string
		wantErr string
	}{
		{name: "web url", id: "https://example.com/post/1", kind: "web"},
		{name: "isbn without hyphens", id: "isbn:9780765382030", kind: "isbn"},
		{name: "geohash lowercase", id: "geo:ezs42e44yx96", kind: "geo"},
		{name: "osm node", id: "osm:node:240949599", kind: "osm"},
		{name: "osm way", id: "osm:way:5013364", kind: "osm"},
		{name: "osm relation", id: "osm:relation:62422", kind: "osm"},
		{name: "iso3166 country uppercase", id: "iso3166:VE", kind: "iso3166"},
		{name: "iso3166 subdivision", id: "iso3166:US-CA", kind: "iso3166"},
		{name: "isan without version", id: "isan:000000004010000007", kind: "isan"},
		{name: "doi lowercase", id: "doi:10.1000/xyz", kind: "doi"},
		{name: "hashtag lowercase", id: "#nostr", kind: "#"},
		{name: "podcast guid", id: "podcast:guid:c90e609a-df1e-596a-bd5e-57bcc8aad6cc", kind: "podcast:guid"},
		{name: "podcast item guid", id: "podcast:item:guid:d98d189b-dc7b-45b1-8720-d4b98690f31f", kind: "podcast:item:guid"},

		{name: "web url with fragment", id: "https://example.com/post#frag", kind: "web", wantErr: "fragment"},
		{name: "web url not a url", id: "example.com", kind: "web", wantErr: "http(s) URL"},
		{name: "isbn with hyphens", id: "isbn:978-0-7653-8203-0", kind: "isbn", wantErr: "hyphens"},
		{name: "uppercase geohash", id: "geo:EZS42E44YX96", kind: "geo", wantErr: "lowercase"},
		{name: "osm bad type", id: "osm:house:123", kind: "osm", wantErr: "node, way or relation"},
		{name: "osm non-numeric id", id: "osm:node:abc", kind: "osm", wantErr: "numeric"},
		{name: "osm too few parts", id: "osm:node", kind: "osm", wantErr: "osm:<type>:<id>"},
		{name: "lowercase iso3166", id: "iso3166:ve", kind: "iso3166", wantErr: "uppercase"},
		{name: "isan with version", id: "isan:0000-0000-401A-0000-7", kind: "isan", wantErr: "version part"},
		{name: "uppercase doi", id: "doi:10.1000/XYZ", kind: "doi", wantErr: "lowercase"},
		{name: "uppercase hashtag", id: "#Nostr", kind: "#", wantErr: "lowercase"},
		{name: "podcast guid missing value", id: "podcast:guid:", kind: "podcast:guid", wantErr: "guid"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateExternalID(tt.id, tt.kind)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("validateExternalID(%q, %q) = %v, want nil", tt.id, tt.kind, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("validateExternalID(%q, %q) = %v, want an error containing %q",
					tt.id, tt.kind, err, tt.wantErr)
			}
		})
	}
}

// TestValidateExternalContentTagsScoping pins the two scoping rules that keep
// this validator from breaking unrelated events.
func TestValidateExternalContentTagsScoping(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			// A paired i/k is validated.
			name:    "paired isbn with hyphens",
			tags:    nostr.Tags{{"i", "isbn:978-0-7653-8203-0"}, {"k", "isbn"}},
			wantErr: "hyphens",
		},
		{
			name: "paired isbn valid",
			tags: nostr.Tags{{"i", "isbn:9780765382030"}, {"k", "isbn"}},
		},
		{
			// An `i` with no `k` is left alone: 19 production kind-1 events
			// carry one and their values are not NIP-73 ids at all.
			name: "bare i tag ignored",
			tags: nostr.Tags{{"i", "1GL3Y2nwsGziOW"}},
		},
		{
			// Unknown kinds are accepted: the spec adds kinds over time.
			name: "unknown k accepted",
			tags: nostr.Tags{{"i", "isbn:978-0-7653-8203-0"}, {"k", "futurekind"}},
		},
		{
			name:    "empty i value",
			tags:    nostr.Tags{{"i", ""}, {"k", "isbn"}},
			wantErr: "must have a value",
		},
		{
			// `imeta` is a different tag entirely and must not be inspected.
			name: "imeta tags untouched",
			tags: nostr.Tags{{"imeta", "i 91b2a5b3e4f5061728394a5b6c7d8e9f00112233", "m video/mp4"}},
		},
		{
			name: "multiple kinds with distinct prefixes",
			tags: nostr.Tags{
				{"i", "isbn:9780765382030"}, {"k", "isbn"},
				{"i", "geo:ezs42e44yx96"}, {"k", "geo"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateExternalContentTags(nostr.Event{Kind: 1, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateExternalContentTags() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateExternalContentTags() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateExternalContentTagsSkipsImetaEmbeddedI is the explicit regression
// test for the NIP-92/94 collision.
//
// Inside `imeta`, `i` is a torrent infohash with a completely different shape
// (40 or 64 hex). If the NIP-73 validator ever inspected the embedded form it
// would reject every torrent-using event, because a bare 40-hex value matches
// no NIP-73 kind prefix.
func TestValidateExternalContentTagsSkipsImetaEmbeddedI(t *testing.T) {
	evt := nostr.Event{
		Kind: 1,
		Tags: nostr.Tags{
			{"imeta", "i 91b2a5b3e4f5061728394a5b6c7d8e9f00112233", "m video/mp4", "url https://example.com/v.mp4"},
			{"k", "isbn"},
		},
	}
	if err := ValidateExternalContentTags(evt); err != nil {
		t.Errorf("imeta-embedded i tag was rejected: %v", err)
	}
}
