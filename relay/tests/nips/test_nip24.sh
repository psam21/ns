#!/bin/bash

# NIP-24 (Extra Metadata Fields) integration coverage.
#
# The `t` hashtag lowercase rule is in warn-first mode: 6,657 production events
# carry a `t` tag with at least one uppercase character, and real samples show
# clients publishing BOTH cases side by side so the topic is reachable by either
# subscription. Rejecting now would silently stop those clients publishing, so
# both cases assert ACCEPTANCE; the negative case must be inverted when the rule
# is promoted to enforcement.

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
        echo -e "${GREEN}✓ Test $test_count: $test_name (NIP-24)${NC}"
        ((success_count++))
    else
        echo -e "${RED}✗ Test $test_count: $test_name (NIP-24)${NC}"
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
echo -e "${YELLOW}Testing NIP-24: Extra Metadata Fields (warn-first)${NC}\n"

LOWER=$(publish "NIP-24 lowercase hashtag" 1 --tag t=nip24probe)
if [ ! -z "$LOWER" ]; then
    print_result "Lowercase t tag accepted" true
else
    print_result "Lowercase t tag accepted" false
fi

# The real-world shape: camelCase, published alongside the lowercase form.
UPPER=$(publish "NIP-24 camelCase hashtag" 1 \
    --tag t=NIP24Probe --tag t=nip24probe)
if [ ! -z "$UPPER" ]; then
    print_result "Uppercase t tag accepted (warn-first)" true
else
    print_result "Uppercase t tag accepted (warn-first)" false
fi

# A nonce tag must still be accepted, guarding the pre-existing rule.
NONCE=$(publish "NIP-24 nonce tag" 1 --tag nonce=12345)
if [ ! -z "$NONCE" ]; then
    print_result "Nonce tag accepted" true
else
    print_result "Nonce tag accepted" false
fi

echo -e "\n${BLUE}Test Summary:${NC}"
echo -e "Total tests: $test_count"
echo -e "${GREEN}Successful: $success_count${NC}"
echo -e "${RED}Failed: $fail_count${NC}"

if [ "$fail_count" -gt 0 ]; then
    exit 1
fi
exit 0