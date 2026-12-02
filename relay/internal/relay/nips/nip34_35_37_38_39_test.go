package nips

import (
	"strings"
	"testing"

	nostr "github.com/nbd-wtf/go-nostr"
)

// TestValidateGitEvent covers NIP-34. The spec's only MUST is about
// percent-encoding inside the `nostr://` clone URL format; the checks here are
// the structural requirements the kinds actually have.
func TestValidateGitEvent(t *testing.T) {
	tests := []struct {
		name    string
		kind    int
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "repo announcement with d",
			kind: KindGitRepo,
			tags: nostr.Tags{{"d", "ngit"}, {"name", "ngit"}},
		},
		{
			name: "repo state with d",
			kind: KindGitRepoState,
			tags: nostr.Tags{{"d", "ngit"}, {"HEAD", "ref: refs/heads/main"}},
		},
		{
			name:    "repo announcement without d",
			kind:    KindGitRepo,
			tags:    nostr.Tags{{"name", "ngit"}},
			wantErr: "d tag",
		},
		{
			name: "patch with a tag",
			kind: KindGitPatch,
			tags: nostr.Tags{{"a", "30617:3698dce79f3b443cb8d62877630c7954bbcf6b920f5b78b3d3e2a90cf18f1fed:ngit"}},
		},
		{
			name:    "patch without a tag",
			kind:    KindGitPatch,
			tags:    nostr.Tags{{"t", "root"}},
			wantErr: "a tag",
		},
		{
			name: "absolute clone url",
			kind: KindGitRepo,
			tags: nostr.Tags{{"d", "ngit"}, {"clone", "https://git.example.com/ngit.git"}},
		},
		{
			name:    "relative clone url",
			kind:    KindGitRepo,
			tags:    nostr.Tags{{"d", "ngit"}, {"clone", "/ngit.git"}},
			wantErr: "absolute URL",
		},
		{
			name:    "wrong kind",
			kind:    1,
			tags:    nostr.Tags{{"d", "x"}},
			wantErr: "invalid event kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateGitEvent(nostr.Event{Kind: tt.kind, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateGitEvent() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateGitEvent() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateTorrent covers NIP-35's V1 info hash rule.
//
// Measured on production: all 150 stored kind 2003 events carry a valid 40-hex
// `x` tag.
func TestValidateTorrent(t *testing.T) {
	const v1Hash = "91b2a5b3e4f5061728394a5b6c7d8e9f00112233"

	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "v1 hash",
			tags: nostr.Tags{{"x", v1Hash}, {"file", "info/example.txt", "1024"}},
		},
		{
			name:    "v2 64-hex hash is not this nip",
			tags:    nostr.Tags{{"x", strings.Repeat("a", 64)}},
			wantErr: "40-character",
		},
		{
			name:    "non-hex hash",
			tags:    nostr.Tags{{"x", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"}},
			wantErr: "40-character",
		},
		{
			name:    "missing x tag",
			tags:    nostr.Tags{{"file", "info/example.txt"}},
			wantErr: "x tag",
		},
		{
			name:    "file without path",
			tags:    nostr.Tags{{"x", v1Hash}, {"file"}},
			wantErr: "path",
		},
		{
			name: "udp tracker",
			tags: nostr.Tags{{"x", v1Hash}, {"tracker", "udp://tracker.example.com:1337"}},
		},
		{
			name:    "unsupported tracker scheme",
			tags:    nostr.Tags{{"x", v1Hash}, {"tracker", "ftp://tracker.example.com"}},
			wantErr: "udp, http or https",
		},
		{
			name:    "wrong kind",
			tags:    nostr.Tags{{"x", v1Hash}},
			wantErr: "invalid event kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind := KindTorrent
			if tt.wantErr == "invalid event kind" {
				kind = 1
			}
			err := ValidateTorrent(nostr.Event{Kind: kind, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateTorrent() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateTorrent() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateDraftWrap covers NIP-37. A blank content means deletion and is
// valid; non-blank content must be base64 NIP-44 ciphertext.
func TestValidateDraftWrap(t *testing.T) {
	tests := []struct {
		name    string
		content string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name:    "encrypted content with k tag",
			content: "AgAAc2FsdA==",
			tags:    nostr.Tags{{"d", "draft-1"}, {"k", "1"}},
		},
		{
			// A blanked content signals deletion.
			name:    "blank content means deleted",
			content: "",
			tags:    nostr.Tags{{"d", "draft-1"}, {"k", "1"}},
		},
		{
			name:    "plaintext content",
			content: `{"content":"secret draft"}`,
			tags:    nostr.Tags{{"d", "draft-1"}, {"k", "1"}},
			wantErr: "base64",
		},
		{
			name:    "missing k tag",
			content: "AgAAc2FsdA==",
			tags:    nostr.Tags{{"d", "draft-1"}},
			wantErr: "k tag",
		},
		{
			name:    "wrong kind",
			content: "AgAAc2FsdA==",
			tags:    nostr.Tags{{"k", "1"}},
			wantErr: "invalid event kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind := KindDraftWrap
			if tt.wantErr == "invalid event kind" {
				kind = 1
			}
			err := ValidateDraftWrap(nostr.Event{Kind: kind, Content: tt.content, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateDraftWrap() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateDraftWrap() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateUserStatus covers NIP-38's `d` tag requirement. An empty content
// clears the status and is valid.
func TestValidateUserStatus(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{name: "general status", tags: nostr.Tags{{"d", "general"}}},
		{name: "music status", tags: nostr.Tags{{"d", "music"}, {"r", "spotify:search:x"}}},
		{
			name:    "missing d tag",
			tags:    nostr.Tags{{"r", "https://example.com"}},
			wantErr: "d tag",
		},
		{
			name:    "empty d value",
			tags:    nostr.Tags{{"d", ""}},
			wantErr: "d tag",
		},
		{
			name:    "wrong kind",
			tags:    nostr.Tags{{"d", "general"}},
			wantErr: "invalid event kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind := KindUserStatus
			if tt.wantErr == "invalid event kind" {
				kind = 1
			}
			err := ValidateUserStatus(nostr.Event{Kind: kind, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateUserStatus() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateUserStatus() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestValidateExternalIdentity covers NIP-39's `i` tag shape.
//
// The spec's MUST is that the provider NAME must not include `:` -- the colon
// is the separator between provider and identity, so a rule rejecting any colon
// in the parameter would reject every conformant tag. Measured on production: 48
// stored `i` tags on kind 10011, all with a valid provider name.
func TestValidateExternalIdentity(t *testing.T) {
	tests := []struct {
		name    string
		tags    nostr.Tags
		wantErr string
	}{
		{
			name: "github identity",
			tags: nostr.Tags{{"i", "github:semisol", "9721ce4ee4fceb91c9711ca2a6c9a5ab"}},
		},
		{
			name: "provider with dot and slash",
			tags: nostr.Tags{{"i", "mastodon:bitcoinhackers.org/@semisol", "109775066355589974"}},
		},
		{
			name:    "only one parameter",
			tags:    nostr.Tags{{"i", "github:semisol"}},
			wantErr: "two parameters",
		},
		{
			name:    "no platform separator",
			tags:    nostr.Tags{{"i", "githubsemisol", "proof"}},
			wantErr: "platform:identity",
		},
		{
			name:    "uppercase provider",
			tags:    nostr.Tags{{"i", "GitHub:semisol", "proof"}},
			wantErr: "provider name",
		},
		{
			name:    "provider with a space",
			tags:    nostr.Tags{{"i", "git hub:semisol", "proof"}},
			wantErr: "provider name",
		},
		{
			name:    "empty proof",
			tags:    nostr.Tags{{"i", "github:semisol", ""}},
			wantErr: "proof",
		},
		{
			// Non-`i` tags are none of this validator's business.
			name: "unrelated tags ignored",
			tags: nostr.Tags{{"p", testPubkey}},
		},
		{
			name:    "wrong kind",
			tags:    nostr.Tags{{"i", "github:semisol", "proof"}},
			wantErr: "invalid event kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind := KindExternalIdentity
			if tt.wantErr == "invalid event kind" {
				kind = 1
			}
			err := ValidateExternalIdentity(nostr.Event{Kind: kind, Tags: tt.tags})
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ValidateExternalIdentity() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ValidateExternalIdentity() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}
