package nips

import (
	"fmt"
	"strings"

	nostr "github.com/nbd-wtf/go-nostr"
)

// NIP-73: External Content IDs
// https://github.com/nostr-protocol/nips/blob/master/73.md
//
// An `i` tag references an identifier from outside Nostr, and a `k` tag names
// its kind so clients can subscribe by `#k`. The normalisation rules are the
// point of the spec: two clients that normalise the same ISBN differently will
// never find each other's events.
//
// Two scoping rules matter:
//
//   - Only STANDALONE `i` tags are external content ids. Inside an `imeta` tag
//     `i` means a torrent infohash (NIP-92/94), a completely different shape.
//     Validating the embedded form here would reject every torrent-using event.
//   - An `i` with no corresponding `k` is left alone. The spec's table pairs
//     them, but a bare `i` is not necessarily an external content id at all --
//     measured on production, 19 kind-1 events carry an `i` with no `k`, and
//     values like "1GL3Y2nwsGziOW" are not NIP-73 ids in any form. Rejecting
//     those would break unrelated events.
//
// An unknown `k` value is accepted: the spec adds kinds over time (the OSM
// kinds are recent), and rejecting them would break clients on every addition.

const (
	// TagNameExternalID is the NIP-73 external content id tag.
	TagNameExternalID = "i"

	// TagNameExternalKind is the NIP-73 external content kind tag.
	TagNameExternalKind = "k"
)

// externalKinds are the `k` values documented by the spec's supported-id table.
// Unknown values are accepted, so this set is used only to decide whether a
// normalisation rule applies -- not to reject.
var externalKinds = map[string]bool{
	"web":                    true,
	"isbn":                   true,
	"geo":                    true,
	"osm":                    true,
	"iso3166":                true,
	"isan":                   true,
	"doi":                    true,
	"#":                      true,
	"podcast:guid":           true,
	"podcast:item:guid":      true,
	"podcast:publisher:guid": true,
}

// ValidateExternalContentTags validates the standalone `i`/`k` external content
// id pairs on an event.
//
// It is deliberately NOT applied to every kind: it is wired to the content kinds
// where external references are meaningful (kind 1 and kind 30023).
func ValidateExternalContentTags(evt nostr.Event) error {
	// Collect the declared kinds and the standalone `i` values. `imeta` tags are
	// skipped entirely, and their embedded `i` elements are never inspected.
	kinds := make(map[string]bool)
	var ids []string
	for _, tag := range evt.Tags {
		if len(tag) == 0 {
			continue
		}
		switch tag[0] {
		case TagNameExternalKind:
			if len(tag) >= 2 {
				kinds[tag[1]] = true
			}
		case TagNameExternalID:
			// An `i` tag with no value is malformed on its own.
			if len(tag) < 2 || strings.TrimSpace(tag[1]) == "" {
				return fmt.Errorf("i tag must have a value")
			}
			ids = append(ids, tag[1])
		}
	}

	for _, id := range ids {
		kind, ok := externalKindOf(id, kinds)
		if !ok {
			// No declared kind applies: leave the tag alone rather than guess.
			continue
		}
		if err := validateExternalID(id, kind); err != nil {
			return err
		}
	}

	return nil
}

// externalKindOf returns the declared kind governing id.
//
// A single-kind declaration is unambiguous. When several kinds are declared,
// only an exact prefix match counts -- guessing from the id's shape would
// reject a valid id that happens to resemble another kind.
func externalKindOf(id string, kinds map[string]bool) (string, bool) {
	if len(kinds) == 1 {
		for kind := range kinds {
			if externalKinds[kind] {
				return kind, true
			}
			// Unknown kinds are accepted and not normalised.
			return "", false
		}
	}
	for kind := range kinds {
		if kind == "#" && strings.HasPrefix(id, "#") {
			return kind, true
		}
		if kind != "#" && strings.HasPrefix(id, kind+":") {
			return kind, true
		}
	}
	return "", false
}

// validateExternalID applies the spec's normalisation rule for kind.
func validateExternalID(id, kind string) error {
	switch kind {
	case "web":
		// A normalized URL with no fragment.
		if strings.Contains(id, "#") {
			return fmt.Errorf("web external id must not contain a fragment: %q", id)
		}
		if !strings.HasPrefix(id, "http://") && !strings.HasPrefix(id, "https://") {
			return fmt.Errorf("web external id must be an http(s) URL: %q", id)
		}
	case "isbn":
		if strings.Contains(id, "-") {
			return fmt.Errorf("isbn external id must be referenced without hyphens: %q", id)
		}
	case "geo":
		if id != strings.ToLower(id) {
			return fmt.Errorf("geo external id must be lowercase: %q", id)
		}
	case "osm":
		// osm:<node|way|relation>:<numeric id>, all lowercase.
		parts := strings.Split(id, ":")
		if len(parts) != 3 {
			return fmt.Errorf("osm external id must be \"osm:<type>:<id>\": %q", id)
		}
		switch parts[1] {
		case "node", "way", "relation":
		default:
			return fmt.Errorf("osm external id type must be node, way or relation: %q", id)
		}
		if parts[2] == "" || !isAllDigits(parts[2]) {
			return fmt.Errorf("osm external id must have a numeric id: %q", id)
		}
	case "iso3166":
		// The rule applies to the code, not the "iso3166:" prefix -- the whole
		// `i` value can never be uppercase while the prefix is lowercase.
		if value := strings.TrimPrefix(id, kind+":"); value != strings.ToUpper(value) {
			return fmt.Errorf("iso3166 external id must be uppercase: %q", id)
		}
	case "isan":
		if strings.Contains(id, "-") {
			return fmt.Errorf("isan external id must be referenced without the version part: %q", id)
		}
	case "doi":
		if id != strings.ToLower(id) {
			return fmt.Errorf("doi external id must be lowercase: %q", id)
		}
	case "#":
		if id != strings.ToLower(id) {
			return fmt.Errorf("hashtag external id must be lowercase: %q", id)
		}
	case "podcast:guid", "podcast:item:guid", "podcast:publisher:guid":
		// A GUID; only the prefix shape is checked here.
		if !strings.HasPrefix(id, kind+":") || len(id) <= len(kind)+1 {
			return fmt.Errorf("podcast external id must be %q followed by a guid: %q", kind+":", id)
		}
	}

	return nil
}

// isAllDigits reports whether s is non-empty and entirely ASCII digits.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
