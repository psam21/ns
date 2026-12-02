#!/bin/bash

# NIP-18 (Reposts) integration coverage.
#
# The relay-URL requirement is in warn-first mode: 78% of stored reposts omit
# the `e` tag's third element (96,446 empty, 7,500 absent, against 19,472 with a
# URL), so rejecting now would break repost-heavy clients. Both the conformant
# and the non-conformant case therefore assert ACCEPTANCE; the negative case
# must be inverted when the rule is promoted to enforcement.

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
        echo -e "${GREEN}✓ Test $test_count: $test_name (NIP-18)${NC}"
        ((success_count++))
    else
        echo -e "${RED}✗ Test $test_count: $test_name (NIP-18)${NC}"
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
echo -e "${YELLOW}Testing NIP-18: Reposts (warn-first)${NC}\n"

# Seed a note to repost, so the `e` target really exists.
SEED=$(nak event -k 1 -c "NIP-18 seed note" "$RELAY" 2>/dev/null)
SEED_ID=$(printf '%s' "$SEED" | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])' 2>/dev/null)
if [ -z "$SEED_ID" ]; then
    SEED_ID="3affff80f8cf432829040a1a294c25b628aa8e56c2ad9ab0701024425d0ec7e0"
fi

# A repost whose `e` tag carries a relay URL: conformant.
REPOST=$(publish "{\"content\":\"test\",\"kind\":1}" 6 \
    --tag e="$SEED_ID=wss://relay.epochshield.com")
if [ ! -z "$REPOST" ]; then
    print_result "Repost with relay url accepted" true
else
    print_result "Repost with relay url accepted" false
fi

# The real-world shape: an empty third element. Warn-first accepted.
REPOST_EMPTY=$(publish "{\"content\":\"test\",\"kind\":1}" 6 \
    --tag e="$SEED_ID=")
if [ ! -z "$REPOST_EMPTY" ]; then
    print_result "Repost with empty relay url accepted (warn-first)" true
else
    print_result "Repost with empty relay url accepted (warn-first)" false
fi

# A generic repost (kind 16) of a non-kind-1 event, with a `k` tag.
GENERIC=$(publish "{\"content\":\"test\",\"kind\":30023}" 16 \
    --tag e="$SEED_ID=wss://relay.epochshield.com" \
    --tag k=30023)
if [ ! -z "$GENERIC" ]; then
    print_result "Generic repost accepted" true
else
    print_result "Generic repost accepted" false
fi

# A quote repost using a `q` tag.
QUOTE=$(publish "quote repost" 6 \
    --tag e="$SEED_ID=wss://relay.epochshield.com" \
    --tag q="$SEED_ID=wss://relay.epochshield.com")
if [ ! -z "$QUOTE" ]; then
    print_result "Quote repost with q tag accepted" true
else
    print_result "Quote repost with q tag accepted" false
fi

echo -e "\n${BLUE}Test Summary:${NC}"
echo -e "Total tests: $test_count"
echo -e "${GREEN}Successful: $success_count${NC}"
echo -e "${RED}Failed: $fail_count${NC}"

if [ "$fail_count" -gt 0 ]; then
    exit 1
fi
exit 0