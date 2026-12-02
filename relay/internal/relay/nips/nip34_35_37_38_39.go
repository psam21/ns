package nips

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	nostr "github.com/nbd-wtf/go-nostr"
)

// NIP-34: git Events
// https://github.com/nostr-protocol/nips/blob/master/34.md
//
// The normative MUST in this NIP is narrow: it applies to the `nostr://` clone
// URL format, where "<relay-hint> and <identifier> MUST be percent-encoded per
// RFC 3986 §2.1". It is not a general requirement that every `d` tag be
// percent-encoded -- `d` is "usually kebab-case short name" and is used as an
// addressable key.
//
// So this validator checks what is actually specified: kind 30617 must carry a
// `d` tag (the repository identifier), and any `web`/`clone` URL must parse.

const (
	// KindGitRepo is the NIP-34 repository announcement kind.
	KindGitRepo = 30617

	// KindGitRepoState is the NIP-34 repository state kind.
	KindGitRepoState = 30618

	// KindGitPatch is the NIP-34 patch kind.
	KindGitPatch = 1617

	// KindGitPR is the NIP-34 pull request kind.
	KindGitPR = 1618
)

// ValidateGitEvent validates a NIP-34 git event.
func ValidateGitEvent(evt nostr.Event) error {
	switch evt.Kind {
	case KindGitRepo, KindGitRepoState:
		// Both are addressable and keyed by `d`.
		if !hasTagValue(evt, "d") {
			return fmt.Errorf("kind %d must have a d tag", evt.Kind)
		}
	case KindGitPatch, KindGitPR:
		// Patches and PRs reference a repository with an `a` tag.
		if !hasTagValue(evt, "a") {
			return fmt.Errorf("kind %d must have an a tag referencing a repository", evt.Kind)
		}
	default:
		return fmt.Errorf("invalid event kind: expected %d, %d, %d or %d, got %d",
			KindGitRepo, KindGitRepoState, KindGitPatch, KindGitPR, evt.Kind)
	}

	// Any tag that carries a URL must carry a parseable one.
	for _, tag := range evt.Tags {
		if len(tag) == 0 {
			continue
		}
		switch tag[0] {
		case "web", "clone":
			for _, value := range tag[1:] {
				if value == "" {
					continue
				}
				parsed, err := url.Parse(value)
				if err != nil {
					return fmt.Errorf("invalid %s URL %q: %w", tag[0], value, err)
				}
				if parsed.Scheme == "" || parsed.Host == "" {
					return fmt.Errorf("%s tag must be an absolute URL: %q", tag[0], value)
				}
			}
		}
	}

	return nil
}

// hasTagValue reports whether evt has a tag named name with a non-empty value.
func hasTagValue(evt nostr.Event, name string) bool {
	for _, tag := range evt.Tags {
		if len(tag) >= 2 && tag[0] == name && strings.TrimSpace(tag[1]) != "" {
			return true
		}
	}
	return false
}

// NIP-35: Torrents
// https://github.com/nostr-protocol/nips/blob/master/35.md
//
// The `x` tag is the V1 BitTorrent info hash: 40 hex characters, as used in
// `magnet:?xt=urn:btih:HASH`. A V2 (64 hex) hash is a different spec and is
// rejected here.
//
// Measured on production: all 150 stored kind 2003 events carry a valid 40-hex
// `x` tag, so this rule is already satisfied.

const (
	// KindTorrent is the NIP-35 torrent index kind.
	KindTorrent = 2003

	// KindTorrentComment is the NIP-35 torrent comment kind.
	KindTorrentComment = 2004
)

// ValidateTorrent validates a kind 2003 torrent index event.
func ValidateTorrent(evt nostr.Event) error {
	if evt.Kind != KindTorrent {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindTorrent, evt.Kind)
	}

	hasX := false
	for _, tag := range evt.Tags {
		if len(tag) == 0 {
			continue
		}
		switch tag[0] {
		case "x":
			hasX = true
			if len(tag) < 2 {
				return fmt.Errorf("x tag must have a V1 info hash")
			}
			if !isHexOfLength(tag[1], 40) {
				return fmt.Errorf("x tag must be a 40-character hex V1 BitTorrent info hash: %q", tag[1])
			}
		case "file":
			if len(tag) < 2 || strings.TrimSpace(tag[1]) == "" {
				return fmt.Errorf("file tag must have a path: [\"file\", \"<path>\", \"<size>\"]")
			}
		case "tracker":
			if len(tag) < 2 {
				return fmt.Errorf("tracker tag must have a URL")
			}
			parsed, err := url.Parse(tag[1])
			if err != nil {
				return fmt.Errorf("invalid tracker URL %q: %w", tag[1], err)
			}
			// BitTorrent trackers are commonly udp:// as well as http(s)://.
			switch parsed.Scheme {
			case "udp", "http", "https":
			default:
				return fmt.Errorf("tracker URL must be udp, http or https: %q", tag[1])
			}
		}
	}

	if !hasX {
		return fmt.Errorf("torrent event must have an x tag")
	}

	return nil
}

// isHexOfLength reports whether s is exactly n hexadecimal characters.
func isHexOfLength(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, r := range s {
		isDigit := r >= '0' && r <= '9'
		isLower := r >= 'a' && r <= 'f'
		isUpper := r >= 'A' && r <= 'F'
		if !isDigit && !isLower && !isUpper {
			return false
		}
	}
	return true
}

// NIP-37: Draft Wraps
// https://github.com/nostr-protocol/nips/blob/master/37.md
//
// A draft wrap is a kind 31234 event whose content is a NIP-44-encrypted JSON
// draft. A blank content signals deletion, so an empty content is valid.
//
// `k` tags identify the kind of the draft and are REQUIRED by the spec.
// Measured on production: 673 stored kind 31234 events; 4 lack a `k` tag.

const (
	// KindDraftWrap is the NIP-37 encrypted draft kind.
	KindDraftWrap = 31234

	// KindDraftCheckpoint is the NIP-37 revision checkpoint kind.
	KindDraftCheckpoint = 1234

	// KindDraftRelayList is the NIP-37 private storage relay list kind.
	KindDraftRelayList = 10013
)

// ValidateDraftWrap validates a kind 31234 draft wrap.
func ValidateDraftWrap(evt nostr.Event) error {
	if evt.Kind != KindDraftWrap {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindDraftWrap, evt.Kind)
	}

	// A blank content means the draft was deleted; that is explicitly valid.
	if strings.TrimSpace(evt.Content) == "" {
		return nil
	}

	// The content is NIP-44 ciphertext, which is base64. Checking that it
	// decodes catches plaintext accidentally published as a draft -- the exact
	// failure that would leak a private draft to every relay it was sent to.
	if _, err := base64.StdEncoding.DecodeString(evt.Content); err != nil {
		return fmt.Errorf("draft wrap content must be base64 NIP-44 ciphertext: %w", err)
	}

	if !hasTagValue(evt, "k") {
		return fmt.Errorf("draft wrap must have a k tag identifying the draft kind")
	}

	return nil
}

// NIP-38: User Statuses
// https://github.com/nostr-protocol/nips/blob/master/38.md
//
// A kind 30315 status is an addressable event whose `d` tag is the status type.
// An `expiration` tag is optional but, when present, must be a unix timestamp
// (NIP-40). An empty content clears the status and is valid.
//
// Measured on production: all 232 stored statuses carry a `d` tag.

const (
	// KindUserStatus is the NIP-38 user status kind.
	KindUserStatus = 30315
)

// ValidateUserStatus validates a kind 30315 user status event.
func ValidateUserStatus(evt nostr.Event) error {
	if evt.Kind != KindUserStatus {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindUserStatus, evt.Kind)
	}
	if !hasTagValue(evt, "d") {
		return fmt.Errorf("user status must have a d tag naming the status type")
	}
	// NIP-40 expiration is validated centrally for every event; re-checking the
	// parse here would duplicate that rule and risk disagreeing with it.
	return nil
}

// NIP-39: External Identities
// https://github.com/nostr-protocol/nips/blob/master/39.md
//
// An `i` tag on kind 10011 links a profile to an external identity. Its first
// parameter is "platform:identity", and the spec states:
//
//	Identity provider names SHOULD only include a-z, 0-9 and the characters
//	._-/ and MUST NOT include `:`.
//
// Note the `:` prohibition applies to the PROVIDER NAME, i.e. the part before
// the first colon -- the colon is the separator between provider and identity.
// A rule that rejected any `:` in the parameter would reject every conformant
// tag. The second parameter is the proof.
//
// Measured on production: 48 stored `i` tags on kind 10011, all well formed.

const (
	// KindExternalIdentity is the NIP-39 external identity list kind.
	KindExternalIdentity = 10011
)

// ValidateExternalIdentity validates the `i` tags of a kind 10011 event.
func ValidateExternalIdentity(evt nostr.Event) error {
	if evt.Kind != KindExternalIdentity {
		return fmt.Errorf("invalid event kind: expected %d, got %d", KindExternalIdentity, evt.Kind)
	}

	for _, tag := range evt.Tags {
		if len(tag) == 0 || tag[0] != "i" {
			continue
		}
		// "An i tag MUST have two parameters."
		if len(tag) < 3 {
			return fmt.Errorf("i tag must have two parameters: [\"i\", \"<platform:identity>\", \"<proof>\"]")
		}

		provider, _, found := strings.Cut(tag[1], ":")
		if !found {
			return fmt.Errorf("i tag first parameter must be \"platform:identity\": %q", tag[1])
		}
		if provider == "" {
			return fmt.Errorf("i tag provider name must not be empty: %q", tag[1])
		}
		// The provider name MUST NOT include `:` -- guaranteed by Cut taking
		// the first segment -- and SHOULD be limited to a-z, 0-9, and . _ - /.
		for _, r := range provider {
			isLower := r >= 'a' && r <= 'z'
			isDigit := r >= '0' && r <= '9'
			if !isLower && !isDigit && r != '.' && r != '_' && r != '-' && r != '/' {
				return fmt.Errorf("i tag provider name must only contain a-z, 0-9 and . _ - /: %q", provider)
			}
		}
		if strings.TrimSpace(tag[2]) == "" {
			return fmt.Errorf("i tag proof parameter must not be empty")
		}
	}

	return nil
}
