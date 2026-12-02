#!/bin/bash

# NIP-22 (Comments) integration coverage.
#
# This script previously tested NIP-09 deletion -- it published kind 5 events and
# asserted deletion behaviour, under a NIP-22 heading. Kind 1111 was never
# exercised at all, so the relay's comment path had no live coverage.
#
# The root/parent case rules are in warn-first mode: 425 of 9,537 stored comments
# (4.5%) violate at least one of them -- 388 with no `P` author tag, 79 with no
# `K`, 19 with no `p`, 9 with no uppercase root scope at all. Rejecting now would
# orphan existing clients' comments, so both the conformant and the non-conformant
# cases assert ACCEPTANCE. The negative cases must be inverted when the rule is
# promoted to enforcement.
#
# Events are built as JSON and fed to `nak event` on stdin rather than assembled
# from `--tag` flags: nak splits a `--tag` value on `=`, so a tag whose ELEMENTS
# contain `=` (a relay hint, or the 4th-element pubkey) arrives mangled. That
# produced a false "invalid event ID" rejection that looked like a relay bug.

set -u

GREEN='\033[0;32m'
RED='\033[0;31m'
NC='\033[0m'
BLUE='\033[0;34m'
YELLOW='\033[1;33m'

test_count=0
success_count=0
fail_count=0

RELAY="${RELAY:-${RELAY_URL:-ws://localhost:8080}}"

print_result() {
    local test_name=$1
    local success=$2

    if [ "$success" = true ]; then
        echo -e "${GREEN}✓ Test $test_count: $test_name (NIP-22)${NC}"
        ((success_count++))
    else
        echo -e "${RED}✗ Test $test_count: $test_name (NIP-22)${NC}"
        ((fail_count++))
    fi
    ((test_count++))
}

# publish <json>
#
# `nak event` prints the signed event JSON to STDOUT even when the relay rejects
# it, so non-empty stdout can never mean "accepted" -- the rejection appears on
# stderr as `failed: <reason>`. Every caller must go through this helper, or a
# rejected publish looks like a passing test.
publish() {
    local json=$1
    local attempt
    for attempt in 1 2 3 4; do
        local err out failed
        err=$(mktemp)
        out=$(printf '%s' "$json" | nak event "$RELAY" 2>"$err")
        failed=$(grep -c 'failed: ' "$err" 2>/dev/null || true)
        rm -f "$err"
        if [ -n "$out" ] && [ "${failed:-0}" -eq 0 ]; then
            printf '%s\n' "$out"
            return 0
        fi
        # A real rejection is not a rate-limit problem; retrying cannot help.
        if [ "${failed:-0}" -gt 0 ]; then
            return 1
        fi
        sleep 2
    done
    return 1
}

# comment <content> <tags-json>
comment() {
    printf '{"kind":1111,"content":"%s","tags":%s}' "$1" "$2"
}

echo -e "${BLUE}Starting relay.epochshield.com relay NIPs Tests${NC}\n"
echo -e "${YELLOW}Testing NIP-22: Comments (warn-first)${NC}\n"

# Seed a note for the comment to target, so the root scope references a real event.
SEED=$(nak event -k 1 -c 'NIP-22 seed note' "$RELAY" 2>/dev/null)
SEED_ID=$(printf '%s' "$SEED" | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])' 2>/dev/null)
SEED_PUBKEY=$(printf '%s' "$SEED" | python3 -c 'import sys,json; print(json.load(sys.stdin)["pubkey"])' 2>/dev/null)
if [ -z "$SEED_ID" ] || [ -z "$SEED_PUBKEY" ]; then
    SEED_ID="3affff80f8cf432829040a1a294c25b628aa8e56c2ad9ab0701024425d0ec7e0"
    SEED_PUBKEY="79be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798"
fi

# A conformant root comment on an event: E/K/P plus the matching e/k/p parent.
ROOT=$(publish "$(comment 'NIP-22 root comment' \
    "[[\"E\",\"$SEED_ID\",\"wss://relay.epochshield.com\",\"$SEED_PUBKEY\"],\
[\"K\",\"1\"],[\"P\",\"$SEED_PUBKEY\"],\
[\"e\",\"$SEED_ID\",\"wss://relay.epochshield.com\",\"$SEED_PUBKEY\"],\
[\"k\",\"1\"],[\"p\",\"$SEED_PUBKEY\"]]")")
if [ ! -z "$ROOT" ]; then
    print_result "Root comment on an event accepted" true
else
    print_result "Root comment on an event accepted" false
fi

ROOT_ID=$(printf '%s' "$ROOT" | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])' 2>/dev/null)

# A reply: the root stays uppercase, the parent is the comment just published.
if [ ! -z "$ROOT_ID" ]; then
    REPLY=$(publish "$(comment 'NIP-22 reply' \
        "[[\"E\",\"$SEED_ID\",\"wss://relay.epochshield.com\",\"$SEED_PUBKEY\"],\
[\"K\",\"1\"],[\"P\",\"$SEED_PUBKEY\"],\
[\"e\",\"$ROOT_ID\",\"wss://relay.epochshield.com\",\"$SEED_PUBKEY\"],\
[\"k\",\"1111\"],[\"p\",\"$SEED_PUBKEY\"]]")")
    if [ ! -z "$REPLY" ]; then
        print_result "Reply to a comment accepted" true
    else
        print_result "Reply to a comment accepted" false
    fi
fi

# An external-id root (NIP-73 `I` scope): no Nostr author, so no P tag.
EXTERNAL=$(publish "$(comment 'NIP-22 external root comment' \
    '[["I","https://example.com/articles/1"],["K","web"],["i","https://example.com/articles/1"],["k","web"]]')")
if [ ! -z "$EXTERNAL" ]; then
    print_result "Comment on an external id accepted" true
else
    print_result "Comment on an external id accepted" false
fi

# Warn-first: no uppercase root scope at all. 9 stored comments have this shape.
NO_ROOT=$(publish "$(comment 'NIP-22 comment without a root scope' \
    "[[\"e\",\"$SEED_ID\"],[\"k\",\"1\"],[\"p\",\"$SEED_PUBKEY\"]]")")
if [ ! -z "$NO_ROOT" ]; then
    print_result "Comment with no root scope accepted (warn-first)" true
else
    print_result "Comment with no root scope accepted (warn-first)" false
fi

# Warn-first: no P author tag. The most common violation, at 388 stored events.
NO_P=$(publish "$(comment 'NIP-22 comment without a root author' \
    "[[\"E\",\"$SEED_ID\"],[\"K\",\"1\"],[\"e\",\"$SEED_ID\"],[\"k\",\"1\"]]")")
if [ ! -z "$NO_P" ]; then
    print_result "Comment with no P tag accepted (warn-first)" true
else
    print_result "Comment with no P tag accepted (warn-first)" false
fi

# A comment with no content is still rejected: that check predates warn-first and
# is not part of the relaxed rule set.
NO_CONTENT=$(publish "$(comment '' \
    "[[\"E\",\"$SEED_ID\"],[\"K\",\"1\"],[\"P\",\"$SEED_PUBKEY\"],[\"e\",\"$SEED_ID\"],[\"k\",\"1\"]]")")
if [ -z "$NO_CONTENT" ]; then
    print_result "Comment with empty content rejected" true
else
    print_result "Comment with empty content rejected" false
fi

echo -e "\n${BLUE}Test Summary:${NC}"
echo -e "Total tests: $test_count"
echo -e "${GREEN}Successful: $success_count${NC}"
echo -e "${RED}Failed: $fail_count${NC}"

if [ "$fail_count" -gt 0 ]; then
    exit 1
fi
exit 0