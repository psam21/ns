package nips

import (
	"fmt"
	"strings"

	nostr "github.com/nbd-wtf/go-nostr"
)

// NIP-22: Comment
// https://github.com/nostr-protocol/nips/blob/master/22.md
//
// A comment is a threading note scoped to a root item. The scope distinction is
// carried ENTIRELY by tag-name case: uppercase names the root (`K`, `E`, `A`,
// `I`), lowercase names the immediate parent (`k`, `e`, `a`, `i`). That is the
// whole mechanism a client uses to place a comment in a tree, so a comment with
// no uppercase root is orphaned -- it cannot be rendered anywhere.
//
// Two rules from the spec are easy to get wrong and are called out here because
// the obvious reading is wrong:
//
//   - `K`/`k` MUST be present to give the kind of the root and parent items.
//     They are not optional hints; without them a client cannot tell a comment
//     on a blog post from one on a file.
//   - The `P`/`p` author tags are required only "when one is available (i.e.
//     tagging a nostr event)". An `I` root is an external id with no Nostr
//     author, so requiring `P` there would reject every comment on a URL.
//
// The uppercase `E`/`A` forms carry the root author as an optional 4th element;
// the lowercase `e` form does the same for the parent. Where present it is
// checked against the corresponding `P`/`p` tag, because two copies of the same
// fact that disagree mean one of them is wrong.

// nip22RootKinds are the uppercase tag names that can open a root scope.
var nip22RootKinds = map[string]bool{"K": true, "E": true, "A": true, "I": true}

// nip22ParentKinds are the lowercase tag names that can name the parent item.
var nip22ParentKinds = map[string]bool{"k": true, "e": true, "a": true, "i": true}

// nip22ScopeLetter maps a root tag name to the lowercase parent tag that must
// agree with it.
var nip22ScopeLetter = map[string]string{"E": "e", "A": "a", "I": "i"}

// ValidateComment validates a NIP-22 comment event (kind 1111).
//
// This is the ENFORCED subset: the checks that predate the warn-first rollout
// and must keep rejecting. The newly added root/parent case rules live in
// ValidateCommentScope and are warn-first, because wrapping this whole function
// in warnThen would also stop rejecting an empty comment -- a guard that was
// never part of the relaxed rule set and that clients rely on.
func ValidateComment(evt *nostr.Event) error {
	if evt.Kind != 1111 {
		return fmt.Errorf("invalid event kind for comment: %d", evt.Kind)
	}

	// Content is the comment body; the spec allows no formatting in it.
	if evt.Content == "" {
		return fmt.Errorf("comment must have content")
	}

	return nil
}

// ValidateCommentScope validates NIP-22's root/parent scope case rules.
//
// Split from ValidateComment so the warn-first rollout covers exactly the new
// rules. See the call site for the measured violation counts.
func ValidateCommentScope(evt *nostr.Event) error {
	rootTags := make([]nostr.Tag, 0, 2)
	for _, tag := range evt.Tags {
		if len(tag) >= 2 && nip22RootKinds[tag[0]] {
			rootTags = append(rootTags, tag)
		}
	}
	if len(rootTags) == 0 {
		return fmt.Errorf("comment must point to a root scope with an uppercase tag (K, E, A or I)")
	}

	// K is the root item kind and is a MUST.
	rootKind := ""
	for _, tag := range evt.Tags {
		if len(tag) >= 2 && tag[0] == "K" {
			rootKind = tag[1]
			break
		}
	}
	if rootKind == "" {
		return fmt.Errorf("comment must have a K tag naming the root item kind")
	}

	parentTags := make([]nostr.Tag, 0, 2)
	for _, tag := range evt.Tags {
		if len(tag) >= 2 && nip22ParentKinds[tag[0]] {
			parentTags = append(parentTags, tag)
		}
	}

	// k is the parent item kind and is a MUST.
	parentKind := ""
	for _, tag := range evt.Tags {
		if len(tag) >= 2 && tag[0] == "k" {
			parentKind = tag[1]
			break
		}
	}
	if parentKind == "" {
		return fmt.Errorf("comment must have a k tag naming the parent item kind")
	}

	if err := nip22ValidateValues(rootTags, parentTags); err != nil {
		return err
	}

	if err := nip22ValidateRootParentAgreement(rootTags, parentTags); err != nil {
		return err
	}

	// P/p authors are required when the scope is a Nostr event. An I root has no
	// Nostr author, so it is exempt -- see the comment above.
	return nip22ValidateAuthors(evt.Tags, rootTags, parentTags)
}

// nip22ValidateValues checks each scope tag's value against its own format.
func nip22ValidateValues(rootTags, parentTags []nostr.Tag) error {
	for _, tag := range rootTags {
		if err := nip22ValidateScopeValue(tag[0], tag[1]); err != nil {
			return err
		}
	}
	for _, tag := range parentTags {
		if err := nip22ValidateScopeValue(tag[0], tag[1]); err != nil {
			return err
		}
	}
	return nil
}

// nip22ValidateScopeValue checks one scope tag's value format.
func nip22ValidateScopeValue(name, value string) error {
	switch name {
	case "E", "e":
		if !isHexID(value) {
			return fmt.Errorf("invalid event ID in '%s' tag: %s", name, value)
		}
	case "A", "a":
		// <kind>:<pubkey>:<d-tag>
		parts := strings.Split(value, ":")
		if len(parts) != 3 {
			return fmt.Errorf("invalid address in '%s' tag: %s", name, value)
		}
		if !isDecimal(parts[0]) {
			return fmt.Errorf("invalid kind in '%s' tag: %s", name, parts[0])
		}
		if !isHexID(parts[1]) {
			return fmt.Errorf("invalid pubkey in '%s' tag: %s", name, parts[1])
		}
		if parts[2] == "" {
			return fmt.Errorf("empty d-tag in '%s' tag: %s", name, value)
		}
	case "I", "i":
		// NIP-73 external ids: a URL, or <type>:<value>. The type set grows over
		// time, so only the shape is checked here.
		if value == "" {
			return fmt.Errorf("empty value in '%s' tag", name)
		}
	}
	return nil
}

// isHexID reports whether s is exactly 64 hexadecimal characters -- a Nostr
// event id or pubkey.
//
// This is deliberately not the package's existing `isHex64`, which checks the
// character set but not the length and so accepts "abc". Scope tags carry ids
// and pubkeys, and a short value there is exactly the malformed input worth
// rejecting.
func isHexID(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f':
		case r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// isDecimal reports whether s is a non-empty run of decimal digits.
func isDecimal(s string) bool {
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

// nip22ValidateRootParentAgreement checks that the parent scope, when present,
// names the same entity type as the root.
//
// A reply points at its immediate parent, which is normally a different event
// from the root -- so "same id" is NOT required. What must agree is the entity
// TYPE: a comment whose root is an event (`E`) cannot have a parent that is a
// community address (`a`).
func nip22ValidateRootParentAgreement(rootTags, parentTags []nostr.Tag) error {
	rootName := rootTags[0][0]
	wantParent := nip22ScopeLetter[rootName]
	if wantParent == "" {
		// K root: the kind is the scope, there is no letter to pair.
		return nil
	}

	for _, tag := range parentTags {
		if tag[0] == wantParent {
			return nil
		}
	}
	// A parent of a different type than the root is the case worth rejecting.
	for _, tag := range parentTags {
		return fmt.Errorf("parent tag '%s' does not match root scope '%s'", tag[0], rootName)
	}
	return nil
}

// nip22ValidateAuthors checks the P/p author tags.
func nip22ValidateAuthors(allTags, rootTags, parentTags []nostr.Tag) error {
	rootPubkey := nip22TagPubkey(allTags, "P")
	for _, tag := range allTags {
		if len(tag) >= 2 && tag[0] == "P" && !isHexID(tag[1]) {
			return fmt.Errorf("invalid pubkey in 'P' tag: %s", tag[1])
		}
		if len(tag) >= 2 && tag[0] == "p" && !isHexID(tag[1]) {
			return fmt.Errorf("invalid pubkey in 'p' tag: %s", tag[1])
		}
	}

	// The root author is required for event and address roots.
	rootIsNostr := false
	for _, tag := range rootTags {
		if tag[0] == "E" || tag[0] == "A" {
			rootIsNostr = true
		}
	}
	if rootIsNostr && rootPubkey == "" {
		return fmt.Errorf("comment on a nostr event must have a P tag naming the root author")
	}

	// The 4th element of E/A duplicates the P tag; if both are present they must
	// agree, otherwise one of them is wrong.
	for _, tag := range rootTags {
		if (tag[0] == "E" || tag[0] == "A") && len(tag) >= 4 && tag[3] != "" {
			if rootPubkey == "" {
				return fmt.Errorf("comment has an author in the '%s' tag but no P tag", tag[0])
			}
			if tag[3] != rootPubkey {
				return fmt.Errorf("'%s' tag author %s disagrees with P tag %s", tag[0], tag[3], rootPubkey)
			}
		}
	}

	// Same rule one level down: a parent event reference names its author in the
	// 4th element, which must agree with `p` when both are present.
	parentPubkey := nip22TagPubkey(allTags, "p")
	for _, tag := range parentTags {
		if tag[0] == "e" && len(tag) >= 4 && tag[3] != "" {
			if parentPubkey == "" {
				return fmt.Errorf("comment has a parent author in the 'e' tag but no p tag")
			}
			if tag[3] != parentPubkey {
				return fmt.Errorf("'e' tag author %s disagrees with p tag %s", tag[3], parentPubkey)
			}
		}
	}
	return nil
}

// nip22TagPubkey returns the first value of the named tag, or "".
func nip22TagPubkey(tags []nostr.Tag, name string) string {
	for _, tag := range tags {
		if len(tag) >= 2 && tag[0] == name {
			return tag[1]
		}
	}
	return ""
}

// IsComment checks if an event is a comment.
func IsComment(evt *nostr.Event) bool {
	return evt.Kind == 1111
}
