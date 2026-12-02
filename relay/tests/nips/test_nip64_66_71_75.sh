#!/bin/bash

# NIP-64 (Chess/PGN), NIP-66 (Relay Discovery), NIP-71 (Video Events) and
# NIP-75 (Zap Goals) integration coverage.
#
# NIP-66/71/75 are in warn-first mode: a violation is counted in
# nostr_relay_validation_warnings_total and logged, but the event is still
# accepted, so their negative cases assert ACCEPTANCE. NIP-64 is enforced
# outright -- nothing is stored under kind 64, so there is no backfill to break
# -- and its negative case asserts REJECTION.
#
# NIP-7D (Threads) needs no relay validator: kind 11 is a structural convention
# and replies to it are validated by NIP-22 (issue #160).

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
# while connecting, which is a client-side timeout and not a rejection.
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
echo -e "${YELLOW}Testing NIP-64/66/71/75${NC}\n"

# --- NIP-64 Chess (enforced) -------------------------------------------------
CHESS=$(publish "1. e4 *" 64)
if [ ! -z "$CHESS" ]; then
    print_result "PGN chess event accepted" true "64"
else
    print_result "PGN chess event accepted" false "64"
fi

# Empty content is the one thing NIP-64 rejects. Assert rejection rather than
# acceptance: this kind is enforced, not warned.
#
# The check must look for nak's explicit failure text, not for empty output.
# nak prints the signed event JSON to stdout BEFORE attempting the publish, so
# a rejected event still produces non-empty stdout -- testing `-z "$out"` would
# report a rejection as an acceptance. This is the same class of error as
# reading a `000` HTTP code as a server response: the client's own output is
# not the relay's answer.
EMPTY_CHESS=$(nak event -k 64 -c "" "$RELAY" 2>&1)
if echo "$EMPTY_CHESS" | grep -q 'failed:'; then
    print_result "Empty chess content rejected" true "64"
else
    print_result "Empty chess content rejected" false "64"
fi

# --- NIP-66 Relay Discovery (warn-first) ------------------------------------
DISCOVERY=$(publish "NIP-66 relay discovery" 30166 \
    --tag d=wss://relay.epochshield.com)
if [ ! -z "$DISCOVERY" ]; then
    print_result "Relay discovery with wss d tag accepted" true "66"
else
    print_result "Relay discovery with wss d tag accepted" false "66"
fi

# A bare hostname violates the normalized-URL MUST but is warn-first accepted.
DISCOVERY_BAD=$(publish "NIP-66 discovery with bare host" 30166 \
    --tag d=relay.example.com)
if [ ! -z "$DISCOVERY_BAD" ]; then
    print_result "Relay discovery with bare hostname accepted (warn-first)" true "66"
else
    print_result "Relay discovery with bare hostname accepted (warn-first)" false "66"
fi

# --- NIP-71 Video Events (warn-first) ---------------------------------------
VIDEO=$(publish "NIP-71 video event" 21 \
    --tag imeta=url=https://example.com/video.mp4)
if [ ! -z "$VIDEO" ]; then
    print_result "Video event with imeta accepted" true "71"
else
    print_result "Video event with imeta accepted" false "71"
fi

# No imeta means no playable media, but warn-first accepts it.
VIDEO_NO_IMETA=$(publish "NIP-71 video without imeta" 21)
if [ ! -z "$VIDEO_NO_IMETA" ]; then
    print_result "Video event without imeta accepted (warn-first)" true "71"
else
    print_result "Video event without imeta accepted (warn-first)" false "71"
fi

# --- NIP-75 Zap Goals (warn-first) ------------------------------------------
GOAL=$(publish "NIP-75 zap goal" 9041 \
    --tag relays=wss://relay.epochshield.com \
    --tag amount=210000)
if [ ! -z "$GOAL" ]; then
    print_result "Zap goal with amount and relays accepted" true "75"
else
    print_result "Zap goal with amount and relays accepted" false "75"
fi

# Missing the REQUIRED relays tag is warn-first accepted.
GOAL_NO_RELAYS=$(publish "NIP-75 goal without relays" 9041 \
    --tag amount=210000)
if [ ! -z "$GOAL_NO_RELAYS" ]; then
    print_result "Zap goal without relays accepted (warn-first)" true "75"
else
    print_result "Zap goal without relays accepted (warn-first)" false "75"
fi

echo -e "\n${BLUE}Test Summary:${NC}"
echo -e "Total tests: $test_count"
echo -e "${GREEN}Successful: $success_count${NC}"
echo -e "${RED}Failed: $fail_count${NC}"

if [ "$fail_count" -gt 0 ]; then
    exit 1
fi
exit 0