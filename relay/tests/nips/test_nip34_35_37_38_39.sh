#!/bin/bash

# NIP-34 (git), NIP-35 (Torrents), NIP-37 (Draft Wraps), NIP-38 (User
# Statuses) and NIP-39 (External Identities) integration coverage.
#
# All five are in warn-first mode, so a violation is counted and logged but the
# event is still accepted. Every case asserts ACCEPTANCE; the negative cases
# must be inverted when a rule is promoted to enforcement.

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
    local nip=$3

    if [ "$success" = true ]; then
        echo -e "${GREEN}✓ Test $test_count: $test_name (NIP-$nip)${NC}"
        ((success_count++))
    else
        echo -e "${RED}✗ Test $test_count: $test_name (NIP-$nip)${NC}"
        ((fail_count++))
    fi
    ((test_count++))
}

# publish <content> <kind> [extra nak args...]
#
# Retries because a burst of publishes from one host can hit the relay's
# per-connection accept rate: the failure mode is `context deadline exceeded`
# while connecting, which is a client-side timeout, not a rejection.
publish() {
    local content=$1
    local kind=$2
    shift 2
    local attempt
    for attempt in 1 2 3 4; do
        local out
        out=$(nak event -k "$kind" -c "$content" "$@" "$RELAY" 2>/dev/null)
        if [ ! -z "$out" ]; then
            printf '%s\n' "$out"
            return 0
        fi
        sleep 2
    done
    return 1
}

echo -e "${BLUE}Starting relay.epochshield.com relay NIPs Tests${NC}\n"
echo -e "${YELLOW}Testing NIP-34/35/37/38/39 (warn-first)${NC}\n"

# --- NIP-34 git --------------------------------------------------------------
REPO=$(publish "" 30617 \
    --tag d=nip34-probe \
    --tag name="NIP-34 probe repo")
if [ ! -z "$REPO" ]; then
    print_result "Repo announcement with d tag accepted" true "34"
else
    print_result "Repo announcement with d tag accepted" false "34"
fi

# Missing the d tag is warn-first accepted.
REPO_NO_D=$(publish "" 30617 --tag name="no identifier")
if [ ! -z "$REPO_NO_D" ]; then
    print_result "Repo announcement without d accepted (warn-first)" true "34"
else
    print_result "Repo announcement without d accepted (warn-first)" false "34"
fi

# --- NIP-35 torrents --------------------------------------------------------
TORRENT=$(publish "NIP-35 torrent probe" 2003 \
    --tag x=91b2a5b3e4f5061728394a5b6c7d8e9f00112233 \
    --tag file=info/example.txt=1024)
if [ ! -z "$TORRENT" ]; then
    print_result "Torrent with V1 info hash accepted" true "35"
else
    print_result "Torrent with V1 info hash accepted" false "35"
fi

# A V2 (64-hex) hash violates this NIP but is warn-first accepted.
TORRENT_V2=$(publish "NIP-35 torrent with v2 hash" 2003 \
    --tag x=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa)
if [ ! -z "$TORRENT_V2" ]; then
    print_result "Torrent with V2 hash accepted (warn-first)" true "35"
else
    print_result "Torrent with V2 hash accepted (warn-first)" false "35"
fi

# --- NIP-37 draft wraps ----------------------------------------------------
DRAFT=$(publish "AgAAc2FsdA==" 31234 \
    --tag d=nip37-probe \
    --tag k=1)
if [ ! -z "$DRAFT" ]; then
    print_result "Encrypted draft wrap accepted" true "37"
else
    print_result "Encrypted draft wrap accepted" false "37"
fi

# Plaintext content violates the encryption requirement but is warn-first
# accepted. NOTE: this publishes a deliberately non-secret string.
DRAFT_PLAIN=$(publish "not-encrypted-draft-content" 31234 \
    --tag d=nip37-plaintext \
    --tag k=1)
if [ ! -z "$DRAFT_PLAIN" ]; then
    print_result "Plaintext draft wrap accepted (warn-first)" true "37"
else
    print_result "Plaintext draft wrap accepted (warn-first)" false "37"
fi

# --- NIP-38 user statuses ---------------------------------------------------
STATUS=$(publish "NIP-38 status probe" 30315 --tag d=general)
if [ ! -z "$STATUS" ]; then
    print_result "Status with d tag accepted" true "38"
else
    print_result "Status with d tag accepted" false "38"
fi

STATUS_NO_D=$(publish "NIP-38 status without d" 30315)
if [ ! -z "$STATUS_NO_D" ]; then
    print_result "Status without d accepted (warn-first)" true "38"
else
    print_result "Status without d accepted (warn-first)" false "38"
fi

# --- NIP-39 external identities --------------------------------------------
IDENTITY=$(publish "" 10011 \
    --tag i=github:probe=abc123)
if [ ! -z "$IDENTITY" ]; then
    print_result "External identity with valid provider accepted" true "39"
else
    print_result "External identity with valid provider accepted" false "39"
fi

# An uppercase provider name violates the SHOULD but is warn-first accepted.
IDENTITY_UPPER=$(publish "" 10011 \
    --tag i=GitHub:probe=abc123)
if [ ! -z "$IDENTITY_UPPER" ]; then
    print_result "External identity with uppercase provider accepted (warn-first)" true "39"
else
    print_result "External identity with uppercase provider accepted (warn-first)" false "39"
fi

echo -e "\n${BLUE}Test Summary:${NC}"
echo -e "Total tests: $test_count"
echo -e "${GREEN}Successful: $success_count${NC}"
echo -e "${RED}Failed: $fail_count${NC}"

if [ "$fail_count" -gt 0 ]; then
    exit 1
fi
exit 0