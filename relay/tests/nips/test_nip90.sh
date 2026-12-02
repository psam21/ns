#!/bin/bash

# NIP-90 (Data Vending Machines) integration coverage.
#
# The relay accepted kinds 5000-7000 with no validation and did not advertise
# NIP-90, so an operator reading NIP-11 concluded DVM traffic was unsupported
# while the relay stored it. Production carries 6,852 such events (5,633
# requests, 672 results, 547 feedback), newest three days old -- so the fix is
# to validate AND advertise, not to reject.
#
# Every tag is optional for a job request per the spec, so the negative cases
# are on the SHAPE of a tag that is present: a non-numeric `bid`, a `relays`
# value that is not a URL, a `request` tag that is not JSON.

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
        echo -e "${GREEN}✓ Test $test_count: $test_name (NIP-90)${NC}"
        ((success_count++))
    else
        echo -e "${RED}✗ Test $test_count: $test_name (NIP-90)${NC}"
        ((fail_count++))
    fi
    ((test_count++))
}

# publish <json>
#
# `nak event` prints the signed event to STDOUT even when the relay rejects it,
# so non-empty stdout can never mean "accepted" -- the rejection is on stderr as
# `failed: <reason>`.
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
        if [ "${failed:-0}" -gt 0 ]; then
            return 1
        fi
        sleep 2
    done
    return 1
}

echo -e "${BLUE}Starting relay.epochshield.com relay NIPs Tests${NC}\n"
echo -e "${YELLOW}Testing NIP-90: Data Vending Machines (validated + advertised)${NC}\n"

REQUEST_ID="768ac8720cdeb59227cf95e98b66560ef03d8bc9a90d721779e76e68fb42f5e6"
CUSTOMER="3c9849383bdea883b0bd16fece1ed36d37e37cdde3ce43b17ea4e9192ec11289"

# A job request with an event input, an output mime type, a relay list and a bid.
REQUEST=$(publish "{\"kind\":5000,\"content\":\"\",\"tags\":[
[\"i\",\"$REQUEST_ID\",\"event\",\"wss://relay.epochshield.com\",\"\"],
[\"output\",\"text/plain\"],
[\"relays\",\"wss://relay.epochshield.com\"],
[\"bid\",\"1000\"]]}")
if [ ! -z "$REQUEST" ]; then
    print_result "Job request accepted" true
else
    print_result "Job request accepted" false
fi

# The spec says all tags are optional, so a bare request is valid.
BARE=$(publish '{"kind":5999,"content":"","tags":[]}')
if [ ! -z "$BARE" ]; then
    print_result "Bare job request accepted (all tags optional)" true
else
    print_result "Bare job request accepted (all tags optional)" false
fi

# A result kind is exactly 1000 above its request kind.
RESULT=$(publish "{\"kind\":6000,\"content\":\"the transcription\",\"tags\":[
[\"request\",\"{\\\"kind\\\":5000,\\\"content\\\":\\\"\\\",\\\"tags\\\":[]}\"],
[\"e\",\"$REQUEST_ID\",\"wss://relay.epochshield.com\"],
[\"p\",\"$CUSTOMER\"],
[\"amount\",\"1000\",\"lnbc1\"]]}")
if [ ! -z "$RESULT" ]; then
    print_result "Job result accepted" true
else
    print_result "Job result accepted" false
fi

# 98 of 672 production results carry no `request` tag, so it must stay optional.
RESULT_NO_REQUEST=$(publish "{\"kind\":6001,\"content\":\"partial\",\"tags\":[
[\"e\",\"$REQUEST_ID\"],
[\"p\",\"$CUSTOMER\"]]}")
if [ ! -z "$RESULT_NO_REQUEST" ]; then
    print_result "Job result without request tag accepted" true
else
    print_result "Job result without request tag accepted" false
fi

# Feedback with a status from the spec's table.
FEEDBACK=$(publish "{\"kind\":7000,\"content\":\"\",\"tags\":[
[\"status\",\"success\",\"done\"],
[\"e\",\"$REQUEST_ID\",\"wss://relay.epochshield.com\"],
[\"p\",\"$CUSTOMER\"]]}")
if [ ! -z "$FEEDBACK" ]; then
    print_result "Job feedback accepted" true
else
    print_result "Job feedback accepted" false
fi

# Unknown statuses are accepted: the spec allows extra human-readable info, and
# production carries one `info` status that is not in its table.
FEEDBACK_INFO=$(publish "{\"kind\":7000,\"content\":\"\",\"tags\":[[\"status\",\"info\"]]}")
if [ ! -z "$FEEDBACK_INFO" ]; then
    print_result "Job feedback with unknown status accepted" true
else
    print_result "Job feedback with unknown status accepted" false
fi

# Negative: a bid that is not a millisat integer.
BAD_BID=$(publish '{"kind":5000,"content":"","tags":[["bid","free"]]}')
if [ -z "$BAD_BID" ]; then
    print_result "Job request with non-numeric bid rejected" true
else
    print_result "Job request with non-numeric bid rejected" false
fi

# Negative: a relays value that is not a URL.
BAD_RELAYS=$(publish '{"kind":5000,"content":"","tags":[["relays","relay.example.com"]]}')
if [ -z "$BAD_RELAYS" ]; then
    print_result "Job request with non-url relays rejected" true
else
    print_result "Job request with non-url relays rejected" false
fi

# Negative: a result whose `request` tag is not JSON.
BAD_REQUEST=$(publish '{"kind":6000,"content":"x","tags":[["request","not json"]]}')
if [ -z "$BAD_REQUEST" ]; then
    print_result "Job result with non-JSON request tag rejected" true
else
    print_result "Job result with non-JSON request tag rejected" false
fi

# Boundary: 7001 is outside the reserved range and must stay unsupported.
KIND_7001=$(publish '{"kind":7001,"content":"","tags":[]}')
if [ -z "$KIND_7001" ]; then
    print_result "Kind 7001 rejected as unsupported" true
else
    print_result "Kind 7001 rejected as unsupported" false
fi

echo -e "\n${BLUE}Test Summary:${NC}"
echo -e "Total tests: $test_count"
echo -e "${GREEN}Successful: $success_count${NC}"
echo -e "${RED}Failed: $fail_count${NC}"

if [ "$fail_count" -gt 0 ]; then
    exit 1
fi
exit 0