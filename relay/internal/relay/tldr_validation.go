package relay

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	nostr "github.com/nbd-wtf/go-nostr"
	"github.com/rivo/uniseg"
)

const (
	tldrThoughtKind  = 2104
	tldrReplyKind    = 1111
	tldrMaxGraphemes = 210
	tldrMaxMentions  = 3
)

var (
	tldrHexPattern   = regexp.MustCompile(`(?i)^[0-9a-f]{64}$`)
	tldrLinkPattern  = regexp.MustCompile(`(?i)([\p{L}\p{N}]([\p{L}\p{N}\p{M}-]{0,61}[\p{L}\p{N}\p{M}])?\.)+[\p{L}\p{M}]{2,}(:[0-9]{1,5})?(/[^\p{Z}\s]*)?`)
	tldrURIPattern   = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*:[^\p{Z}\s<>()]+`)
	tldrEmailPattern = regexp.MustCompile(`[^\p{Z}\s@<>]+@[^\p{Z}\s@<>]+`)
)

type tldrReplyReference struct {
	id     string
	author string
}

func isTldrReply(event nostr.Event) bool {
	if event.Kind != tldrReplyKind {
		return false
	}
	for _, tag := range event.Tags {
		if len(tag) >= 2 && (tag[0] == "K" || tag[0] == "k") && tag[1] == "2104" {
			return true
		}
	}
	return false
}

func validateTldrEvent(event nostr.Event) (*tldrReplyReference, error) {
	if event.Kind != tldrThoughtKind && event.Kind != tldrReplyKind {
		return nil, fmt.Errorf("unsupported TLDR event kind")
	}

	if strings.TrimFunc(event.Content, unicode.IsSpace) == "" {
		return nil, fmt.Errorf("content must not be empty")
	}
	if uniseg.GraphemeClusterCount(event.Content) > tldrMaxGraphemes {
		return nil, fmt.Errorf("content exceeds %d grapheme clusters", tldrMaxGraphemes)
	}
	if tldrLinkPattern.MatchString(event.Content) ||
		tldrURIPattern.MatchString(event.Content) ||
		tldrEmailPattern.MatchString(event.Content) {
		return nil, fmt.Errorf("content must not contain links")
	}

	if event.Kind == tldrThoughtKind {
		return nil, validateTldrThoughtTags(event.Tags)
	}
	reply, err := validateTldrReplyTags(event.Tags)
	return &reply, err
}

func validateTldrThoughtTags(tags nostr.Tags) error {
	mentions := make(map[string]struct{}, tldrMaxMentions)
	repliesDisabled := false
	for _, tag := range tags {
		if len(tag) == 0 {
			return fmt.Errorf("invalid TLDR thought tags")
		}
		switch tag[0] {
		case "p":
			if (len(tag) != 2 && len(tag) != 3) || !tldrHexPattern.MatchString(tag[1]) {
				return fmt.Errorf("invalid TLDR mention tag")
			}
			pubkey := strings.ToLower(tag[1])
			if _, duplicate := mentions[pubkey]; duplicate {
				return fmt.Errorf("duplicate TLDR mention")
			}
			mentions[pubkey] = struct{}{}
			if len(mentions) > tldrMaxMentions {
				return fmt.Errorf("TLDR thoughts may mention at most %d people", tldrMaxMentions)
			}
		case "replies":
			if len(tag) != 2 || tag[1] != "disabled" || repliesDisabled {
				return fmt.Errorf("invalid TLDR reply policy tag")
			}
			repliesDisabled = true
		default:
			return fmt.Errorf("unsupported TLDR thought tag")
		}
	}
	return nil
}

func validateTldrReplyTags(tags nostr.Tags) (tldrReplyReference, error) {
	byName := make(map[string]nostr.Tag, 6)
	for _, tag := range tags {
		if len(tag) == 0 {
			return tldrReplyReference{}, fmt.Errorf("invalid TLDR reply tags")
		}
		switch tag[0] {
		case "E", "K", "P", "e", "k", "p":
			if _, duplicate := byName[tag[0]]; duplicate {
				return tldrReplyReference{}, fmt.Errorf("duplicate TLDR reply reference tag")
			}
			byName[tag[0]] = tag
		default:
			return tldrReplyReference{}, fmt.Errorf("unsupported TLDR reply tag")
		}
	}

	rootEvent, rootKind, rootAuthor := byName["E"], byName["K"], byName["P"]
	parentEvent, parentKind, parentAuthor := byName["e"], byName["k"], byName["p"]
	if len(rootEvent) != 4 || len(parentEvent) != 4 ||
		len(rootKind) != 2 || len(parentKind) != 2 ||
		(len(rootAuthor) != 2 && len(rootAuthor) != 3) ||
		(len(parentAuthor) != 2 && len(parentAuthor) != 3) {
		return tldrReplyReference{}, fmt.Errorf("incomplete TLDR reply references")
	}
	for _, value := range []string{
		rootEvent[1], parentEvent[1], rootEvent[3], parentEvent[3],
		rootAuthor[1], parentAuthor[1],
	} {
		if !tldrHexPattern.MatchString(value) {
			return tldrReplyReference{}, fmt.Errorf("invalid TLDR reply reference value")
		}
	}
	if rootEvent[1] != parentEvent[1] ||
		!strings.EqualFold(rootEvent[3], parentEvent[3]) ||
		rootKind[1] != "2104" || parentKind[1] != "2104" ||
		!strings.EqualFold(rootAuthor[1], rootEvent[3]) ||
		!strings.EqualFold(parentAuthor[1], parentEvent[3]) ||
		!strings.EqualFold(rootAuthor[1], parentAuthor[1]) {
		return tldrReplyReference{}, fmt.Errorf("TLDR replies must reference the same kind-2104 root and parent")
	}
	return tldrReplyReference{id: parentEvent[1], author: parentEvent[3]}, nil
}
