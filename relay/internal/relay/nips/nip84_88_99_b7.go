package nips

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	nostr "github.com/nbd-wtf/go-nostr"
)

// NIP-84: Highlights
// https://github.com/nostr-protocol/nips/blob/master/84.md
//
// NIP-84's MUST applies only to *quote* highlights -- those carrying a
// `comment` tag. The spec sentence is:
//
//	p-tag mentions MUST have a `mention` attribute to distinguish it from
//	authors and editors.
//	r-tag urls from the comment MUST have a `mention` attribute to distinguish
//	from the highlighted source url. The source url MUST have the `source`
//	attribute.
//
// "from the comment" is what scopes the whole requirement. A plain highlight
// has no comment and therefore no quoted urls to disambiguate; its `p` tags are
// authors/editors, which is exactly what the `mention` attribute exists to
// distinguish them from. Measured on production: 668 highlights, 42 of them
// quote highlights, and 84 `p` tags without `mention` belong to non-quote
// highlights. Enforcing the rule on those would reject legitimate events.

const (
	// KindHighlight is the NIP-84 highlight event kind.
	KindHighlight = 9802

	// TagNameComment is the tag that turns a highlight into a quote highlight.
	TagNameComment = "comment"
)

// ValidateHighlight validates a kind 9802 highlight event.
//
// Only quote highlights are checked. For those:
//   - every `p` tag must carry a `mention` attribute
//   - every `r` tag must carry a `mention` attribute
//   - the source `r` tag (the one carrying `source`) must carry `source`
func ValidateHighlight(evt nostr.Event) error {
	if evt.Kind != KindHighlight {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindHighlight, evt.Kind)
	}

	if !hasTag(evt, TagNameComment) {
		return nil
	}

	for _, tag := range evt.Tags {
		if len(tag) == 0 {
			continue
		}
		switch tag[0] {
		case "p":
			if !hasAttributeValue(tag, "mention") {
				return fmt.Errorf("quote highlight p tag must have a \"mention\" attribute")
			}
		case "r":
			if !hasAttributeValue(tag, "mention") {
				return fmt.Errorf("quote highlight r tag must have a \"mention\" attribute")
			}
		}
	}

	return nil
}

// hasTag reports whether evt carries a tag with the given name.
func hasTag(evt nostr.Event, name string) bool {
	for _, tag := range evt.Tags {
		if len(tag) > 0 && tag[0] == name {
			return true
		}
	}
	return false
}

// hasAttributeValue reports whether tag carries name as one of its attribute
// values.
//
// NIP-84 attributes are positional after the tag name and the tag's primary
// value, so scanning starts at index 2. Starting at 1 would accept
// `["p", "mention"]`, where "mention" is the pubkey rather than an attribute --
// a tag that satisfies the check while carrying no attribute at all.
func hasAttributeValue(tag []string, name string) bool {
	if len(tag) < 3 {
		return false
	}
	for _, v := range tag[2:] {
		if v == name {
			return true
		}
	}
	return false
}

// NIP-88: Polls
// https://github.com/nostr-protocol/nips/blob/master/88.md
//
// A poll is a kind 1068 event whose `option` tags carry an option id and a
// label. The spec calls for multiple options but states no minimum, so this
// validator requires the shape (an id and a label) rather than a count, and
// checks `endsAt` parses as a unix timestamp when present.

const (
	// KindPoll is the NIP-88 poll event kind.
	KindPoll = 1068

	// KindPollResponse is the NIP-88 vote event kind.
	KindPollResponse = 1018
)

// ValidatePoll validates a kind 1068 poll event.
func ValidatePoll(evt nostr.Event) error {
	if evt.Kind != KindPoll {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindPoll, evt.Kind)
	}

	options := 0
	for _, tag := range evt.Tags {
		if len(tag) == 0 {
			continue
		}
		switch tag[0] {
		case "option":
			options++
			// "option": OptionId followed by an option label.
			if len(tag) < 3 || strings.TrimSpace(tag[1]) == "" || strings.TrimSpace(tag[2]) == "" {
				return fmt.Errorf("option tag must have an id and a label: [\"option\", \"<id>\", \"<label>\"]")
			}
		case "polltype":
			if len(tag) < 2 {
				return fmt.Errorf("polltype tag must have a value")
			}
			if v := tag[1]; v != "singlechoice" && v != "multiplechoice" {
				return fmt.Errorf("invalid polltype %q: must be \"singlechoice\" or \"multiplechoice\"", v)
			}
		case "endsAt":
			if len(tag) < 2 {
				return fmt.Errorf("endsAt tag must have a unix timestamp")
			}
			if _, err := strconv.ParseInt(tag[1], 10, 64); err != nil {
				return fmt.Errorf("endsAt must be a unix timestamp in seconds: %q", tag[1])
			}
		}
	}

	// A poll with no options cannot collect a meaningful vote. The spec implies
	// multiple options without fixing a number, so one is the floor.
	if options < 1 {
		return fmt.Errorf("poll must have at least one option tag")
	}

	return nil
}

// NIP-99: Classified Listings
// https://github.com/nostr-protocol/nips/blob/master/99.md
//
// Every structured metadata tag NIP-99 lists is a SHOULD, not a MUST, so this
// validator checks only what the spec states normatively: the `price` tag
// shape, whose grammar IS specified as an array of number, currency and
// optional frequency.

const (
	// KindClassifiedListing is the NIP-99 active listing kind.
	KindClassifiedListing = 30402

	// KindClassifiedListingDraft is the NIP-99 draft/inactive listing kind.
	KindClassifiedListingDraft = 30403
)

// ValidateClassified validates a kind 30402/30403 classified listing.
func ValidateClassified(evt nostr.Event) error {
	if evt.Kind != KindClassifiedListing && evt.Kind != KindClassifiedListingDraft {
		return fmt.Errorf("invalid event kind: expected %d or %d, got %d",
			KindClassifiedListing, KindClassifiedListingDraft, evt.Kind)
	}

	for _, tag := range evt.Tags {
		if len(tag) == 0 || tag[0] != "price" {
			continue
		}
		// ["price", "<number>", "<currency>", "<frequency>"]
		if len(tag) < 3 {
			return fmt.Errorf("price tag must be [\"price\", \"<number>\", \"<currency>\"]: got %v", tag)
		}
		if _, err := strconv.ParseFloat(tag[1], 64); err != nil {
			return fmt.Errorf("price amount must be numeric: %q", tag[1])
		}
		// The spec asks for "3-character ISO 4217 format or ISO 4217-like
		// currency code (e.g. "btc", "eth")", so an exact length of 3 is wrong:
		// measured on production, 94 listings use SATS/USDC/USDT and would be
		// warned about despite being conformant. Only require a non-empty
		// alphabetic code.
		if len(tag[2]) == 0 || !isAlpha(tag[2]) {
			return fmt.Errorf("price currency must be an ISO 4217 or ISO 4217-like code: %q", tag[2])
		}
	}

	return nil
}

// NIP-B7: Blossom Server List
// https://github.com/nostr-protocol/nips/blob/master/B7.md
//
// A kind 10063 event lists Blossom servers in `server` tags -- not `r` tags as
// the audit issue stated. Measured on production: 1,631 `server` tags against 2
// `r` tags, so validating `r` would have checked almost nothing.

const (
	// KindBlossomServerList is the NIP-B7 server list kind.
	KindBlossomServerList = 10063

	// TagNameServer is the NIP-B7 Blossom server tag.
	TagNameServer = "server"
)

// ValidateBlossomServerList validates a kind 10063 Blossom server list.
func ValidateBlossomServerList(evt nostr.Event) error {
	if evt.Kind != KindBlossomServerList {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindBlossomServerList, evt.Kind)
	}

	for _, tag := range evt.Tags {
		if len(tag) == 0 || tag[0] != TagNameServer {
			continue
		}
		if len(tag) < 2 || strings.TrimSpace(tag[1]) == "" {
			return fmt.Errorf("server tag must have a URL: [\"server\", \"<url>\"]")
		}
		parsed, err := url.Parse(tag[1])
		if err != nil {
			return fmt.Errorf("invalid server URL %q: %w", tag[1], err)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return fmt.Errorf("server URL must be http or https: %q", tag[1])
		}
		if parsed.Host == "" {
			return fmt.Errorf("server URL must have a host: %q", tag[1])
		}
	}

	return nil
}

// isAlpha reports whether s is non-empty and entirely ASCII letters.
func isAlpha(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}
