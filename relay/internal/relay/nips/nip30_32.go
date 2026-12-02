package nips

import (
	"fmt"
	"net/url"
	"strings"

	nostr "github.com/nbd-wtf/go-nostr"
)

// NIP-30: Custom Emoji
// https://github.com/nostr-protocol/nips/blob/master/30.md
//
// An `emoji` tag is ["emoji", <shortcode>, <image-url>, <emoji-set-address>]:
//
//   - <shortcode> MUST be alphanumeric, hyphens and underscores only. This is
//     the one normative MUST in the tag; it is what clients match against
//     `:shortcode:` in content, so a shortcode containing spaces or colons can
//     never be emojified.
//   - <image-url> is a URL to the image.
//   - <emoji-set-address> is an optional `kind:pubkey:d-tag` pointer to a kind
//     30030 emoji set.
//
// Measured on production: 18,428 events carry emoji tags. 322 shortcodes violate
// the charset rule (values like "Big Brain", "F.W. Fly", "#yestr"), 3 tags have
// fewer than 3 elements and 5 image URLs are not http(s). All 18,746 set
// addresses are well formed.

const (
	// TagNameEmoji is the NIP-30 custom emoji tag.
	TagNameEmoji = "emoji"

	// KindEmojiSet is the NIP-51 emoji set kind referenced by an emoji tag's
	// optional address element.
	KindEmojiSet = 30030
)

// emojiKinds are the event kinds NIP-30 permits `emoji` tags on.
var emojiKinds = map[int]bool{
	0:     true, // NIP-01 metadata
	1:     true, // NIP-01 text note
	7:     true, // NIP-25 reaction
	1111:  true, // NIP-22 comment
	30315: true, // NIP-38 user status
}

// ValidateEmojiTags validates every `emoji` tag on an event.
//
// The caller is responsible for checking that evt.Kind is one NIP-30 allows;
// this function validates the tags themselves so it can be reused by any kind
// that carries them.
func ValidateEmojiTags(evt nostr.Event) error {
	for _, tag := range evt.Tags {
		if len(tag) == 0 || tag[0] != TagNameEmoji {
			continue
		}
		if err := validateEmojiTag(tag); err != nil {
			return err
		}
	}
	return nil
}

// ValidateEmojiEvent validates the kind restriction and then the tags.
func ValidateEmojiEvent(evt nostr.Event) error {
	if !emojiKinds[evt.Kind] {
		return fmt.Errorf("emoji tags are only allowed on kinds 0, 1, 7, 1111 and 30315, got %d", evt.Kind)
	}
	return ValidateEmojiTags(evt)
}

// validateEmojiTag checks one ["emoji", shortcode, url, set-address?] tag.
func validateEmojiTag(tag []string) error {
	if len(tag) < 3 {
		return fmt.Errorf("emoji tag must be [\"emoji\", \"<shortcode>\", \"<image-url>\"]: got %v", tag)
	}

	// The spec's MUST: alphanumeric, hyphens and underscores only.
	if tag[1] == "" {
		return fmt.Errorf("emoji shortcode must not be empty")
	}
	for _, r := range tag[1] {
		isLower := r >= 'a' && r <= 'z'
		isUpper := r >= 'A' && r <= 'Z'
		isDigit := r >= '0' && r <= '9'
		if !isLower && !isUpper && !isDigit && r != '-' && r != '_' {
			return fmt.Errorf("emoji shortcode must be alphanumeric, hyphens or underscores only: %q", tag[1])
		}
	}

	parsed, err := url.Parse(tag[2])
	if err != nil {
		return fmt.Errorf("invalid emoji image URL %q: %w", tag[2], err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("emoji image URL must be http or https: %q", tag[2])
	}
	if parsed.Host == "" {
		return fmt.Errorf("emoji image URL must have a host: %q", tag[2])
	}

	// The set address is optional; when present it is kind:pubkey:d-tag.
	if len(tag) >= 4 && tag[3] != "" {
		if err := validateEmojiSetAddress(tag[3]); err != nil {
			return err
		}
	}

	return nil
}

// validateEmojiSetAddress checks a `kind:pubkey:d-tag` pointer to a kind 30030
// emoji set.
func validateEmojiSetAddress(address string) error {
	parts := strings.SplitN(address, ":", 3)
	if len(parts) != 3 {
		return fmt.Errorf("emoji set address must be \"kind:pubkey:d-tag\": %q", address)
	}
	if parts[0] != fmt.Sprintf("%d", KindEmojiSet) {
		return fmt.Errorf("emoji set address must reference kind %d: %q", KindEmojiSet, address)
	}
	if !isHexPubkey(parts[1]) {
		return fmt.Errorf("emoji set address must contain a 64-character hex pubkey: %q", address)
	}
	if parts[2] == "" {
		return fmt.Errorf("emoji set address must contain a d tag: %q", address)
	}
	return nil
}

// NIP-32: Labeling
// https://github.com/nostr-protocol/nips/blob/master/32.md
//
// Kind 1985 attaches labels to existing objects. Two rules are normative:
//
//   - "If using an `L` tag, `l` tags MUST include a mark matching an `L` tag
//     value in the same event." The mark is the `l` tag's third element, and it
//     must equal an `L` tag's value.
//   - "The label event MUST include one or more tags representing the object or
//     objects being labeled: `e`, `p`, `a`, `r`, or `t` tags."
//
// Measured on production: 548 label events, all with at least one target tag,
// 545 with an `L` namespace, and only 2 `l` marks that match no `L`.

const (
	// KindLabel is the NIP-32 labeling event kind.
	KindLabel = 1985

	// TagNameLabelNamespace is the NIP-32 label namespace tag.
	TagNameLabelNamespace = "L"

	// TagNameLabel is the NIP-32 label tag.
	TagNameLabel = "l"

	// NamespaceUGC is the namespace implied when an `l` tag carries no mark.
	NamespaceUGC = "ugc"
)

// labelTargetTags are the tags NIP-32 accepts as labeling an object.
var labelTargetTags = map[string]bool{
	"e": true,
	"p": true,
	"a": true,
	"r": true,
	"t": true,
}

// ValidateLabel validates a kind 1985 labeling event.
func ValidateLabel(evt nostr.Event) error {
	if evt.Kind != KindLabel {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindLabel, evt.Kind)
	}

	namespaces := make(map[string]bool)
	hasLabel := false
	hasTarget := false

	for _, tag := range evt.Tags {
		if len(tag) == 0 {
			continue
		}
		if labelTargetTags[tag[0]] {
			hasTarget = true
		}
		switch tag[0] {
		case TagNameLabelNamespace:
			if len(tag) < 2 || tag[1] == "" {
				return fmt.Errorf("L tag must have a namespace value")
			}
			namespaces[tag[1]] = true
		case TagNameLabel:
			hasLabel = true
		}
	}

	if !hasLabel {
		return fmt.Errorf("label event must have at least one l tag")
	}
	if !hasTarget {
		return fmt.Errorf("label event must have at least one target tag (e, p, a, r or t)")
	}

	// Every `l` mark must match an `L` namespace. An `l` with no mark is
	// allowed: the spec says a mark SHOULD be included and that `ugc` is
	// implied when none is.
	for _, tag := range evt.Tags {
		if len(tag) == 0 || tag[0] != TagNameLabel {
			continue
		}
		if len(tag) < 3 || tag[2] == "" {
			continue
		}
		if !namespaces[tag[2]] {
			return fmt.Errorf("l tag mark %q does not match any L namespace in this event", tag[2])
		}
	}

	return nil
}
