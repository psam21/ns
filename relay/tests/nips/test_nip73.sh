#!/bin/bash

# NIP-73 (External Content IDs) integration coverage.
#
# The `i`/`k` pair validation is in warn-first mode, so a malformed pair is
# counted and logged but the event is still accepted. The positive case asserts
# the event is stored and then retrieved by its `#k` filter, which is the whole
# point of the spec: two clients that normalise the same id the same way can
# find each other's events.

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
        echo -e "${GREEN}✓ Test $test_count: $test_name (NIP-73)${NC}"
        ((success_count++))
    else
        echo -e "${RED}✗ Test $test_count: $test_name (NIP-73)${NC}"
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
echo -e "${YELLOW}Testing NIP-73: External Content IDs${NC}\n"

ISBN="978076538203$((RANDOM % 10))"
ISBN_EVENT=$(publish "NIP-73 book reference" 1 \
    --tag i="isbn:$ISBN" \
    --tag k=isbn)
if [ ! -z "$ISBN_EVENT" ]; then
    print_result "Event with isbn external id accepted" true
else
    print_result "Event with isbn external id accepted" false
fi

# The same event must be findable by its external kind, which is what `k` is for.
#
# Note `-k` is nak's KIND flag; the tag filter is `--tag k=<value>`. Using
# `-k isbn` filters on event kind 0 (isbn parses as 0) and returns nothing,
# which looks exactly like a broken index.
sleep "${NIP73_INDEX_DELAY:-1}"
K_FILTER=$(nak req --tag k=isbn -l 5 "$RELAY" 2>/dev/null)
# Match the `i` tag inside the tags array. The separator is `","` because the
# tag is a JSON array element, not an object member -- grepping for `"i":"..."`
# (object form) reports a working index as broken.
if echo "$K_FILTER" | grep -Fq "\"i\",\"isbn:$ISBN\""; then
    print_result "Event retrievable by #k isbn filter" true
else
    print_result "Event retrievable by #k isbn filter" false
fi

# A geohash external id, which MUST be lowercase.
GEO_EVENT=$(publish "NIP-73 geohash reference" 1 \
    --tag i=geo:ezs42e44yx96 \
    --tag k=geo)
if [ ! -z "$GEO_EVENT" ]; then
    print_result "Event with geo external id accepted" true
else
    print_result "Event with geo external id accepted" false
fi

# An uppercase geohash violates the normalisation MUST but is warn-first accepted.
GEO_UPPER=$(publish "NIP-73 geohash uppercase" 1 \
    --tag i=geo:EZS42E44YX96 \
    --tag k=geo)
if [ ! -z "$GEO_UPPER" ]; then
    print_result "Uppercase geohash accepted (warn-first)" true
else
    print_result "Uppercase geohash accepted (warn-first)" false
fi

# An OSM object reference, one of the newest kinds added to the spec.
OSM_EVENT=$(publish "NIP-73 osm reference" 1 \
    --tag i=osm:node:240949599 \
    --tag k=osm)
if [ ! -z "$OSM_EVENT" ]; then
    print_result "Event with osm external id accepted" true
else
    print_result "Event with osm external id accepted" false
fi

# An `i` tag with no `k` is deliberately left alone: 19 production events carry
# one, and their values are not NIP-73 ids in any form.
BARE_I=$(publish "NIP-73 bare i tag" 1 --tag i=1GL3Y2nwsGziOW)
if [ ! -z "$BARE_I" ]; then
    print_result "Bare i tag without k accepted" true
else
    print_result "Bare i tag without k accepted" false
fi

echo -e "\n${BLUE}Test Summary:${NC}"
echo -e "Total tests: $test_count"
echo -e "${GREEN}Successful: $success_count${NC}"
echo -e "${RED}Failed: $fail_count${NC}"

if [ "$fail_count" -gt 0 ]; then
    exit 1
fi
exit 0