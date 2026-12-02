#!/bin/bash

# NIP-84 (Highlights), NIP-88 (Polls), NIP-99 (Classified Listings) and
# NIP-B7 (Blossom server list) integration coverage.
#
# All four are in warn-first mode on the relay: a violation is counted in
# nostr_relay_validation_warnings_total and logged, but the event is still
# accepted. So these tests assert ACCEPTANCE of both conformant and
# deliberately non-conformant events -- the latter must not be rejected while
# warn-first is in effect. When a rule is promoted to enforcement, the
# corresponding negative case below must be inverted.
#
# NIP-85 (trusted assertions) and NIP-98 (HTTP auth) have no relay validator by
# design: NIP-85 is client-side key management and NIP-98 is implemented in
# blossom/. They are recorded in coverage.tsv, not tested here.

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
# Prints the accepted event id on success. A warn-first relay accepts every
# well-formed signed event, so a non-empty id is the pass condition.
#
# Retries because a burst of publishes from one host can hit the relay's
# per-connection accept rate: the failure mode is `context deadline exceeded`
# while connecting, which is a client-side timeout and not a rejection. Without
# the retry that shows up as a flaky validator failure -- the same class of
# mistake as reading a `000` HTTP code as a server error.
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
echo -e "${YELLOW}Testing NIP-84/88/99/B7: warn-first validators${NC}\n"

# --- NIP-84 Highlights -------------------------------------------------------
# A plain highlight with a bare p tag: conformant, and the common case (84 such
# tags exist on production).
HIGHLIGHT_PLAIN=$(publish "NIP-84 plain highlight" 9802 -t p=3698dce79f3b443cb8d62877630c7954bbcf6b920f5b78b3d3e2a90cf18f1fed)
if [ ! -z "$HIGHLIGHT_PLAIN" ]; then
    print_result "Plain highlight accepted" true "84"
else
    print_result "Plain highlight accepted" false "84"
fi

# A quote highlight whose p tag lacks the `mention` attribute. This violates the
# NIP-84 MUST but must still be accepted while warn-first is in effect.
HIGHLIGHT_QUOTE=$(publish "NIP-84 quote highlight" 9802 \
    --tag comment="quoted" \
    --tag p=3698dce79f3b443cb8d62877630c7954bbcf6b920f5b78b3d3e2a90cf18f1fed)
if [ ! -z "$HIGHLIGHT_QUOTE" ]; then
    print_result "Quote highlight missing mention accepted (warn-first)" true "84"
else
    print_result "Quote highlight missing mention accepted (warn-first)" false "84"
fi

# --- NIP-88 Polls ------------------------------------------------------------
POLL=$(publish "NIP-88 poll" 1068 \
    --tag option=a1=Yay --tag option=b2=Nay)
if [ ! -z "$POLL" ]; then
    print_result "Poll with two options accepted" true "88"
else
    print_result "Poll with two options accepted" false "88"
fi

# A poll with no option tags violates the shape but is warn-first accepted.
POLL_NO_OPTS=$(publish "NIP-88 poll without options" 1068)
if [ ! -z "$POLL_NO_OPTS" ]; then
    print_result "Poll without options accepted (warn-first)" true "88"
else
    print_result "Poll without options accepted (warn-first)" false "88"
fi

# --- NIP-99 Classified Listings ---------------------------------------------
LISTING=$(publish "NIP-99 classified listing" 30402 \
    --tag d=nip99-probe \
    --tag title="Probe listing" \
    --tag summary="Integration probe" \
    --tag price=100=USD)
if [ ! -z "$LISTING" ]; then
    print_result "Classified listing with price accepted" true "99"
else
    print_result "Classified listing with price accepted" false "99"
fi

# An ISO 4217-like 4-letter currency (SATS). 94 production listings use codes
# like this, so rejecting it would be a real compatibility break.
LISTING_SATS=$(publish "NIP-99 listing in SATS" 30402 \
    --tag d=nip99-sats \
    --tag title="SATS listing" \
    --tag price=21000=SATS)
if [ ! -z "$LISTING_SATS" ]; then
    print_result "Classified listing with ISO 4217-like currency accepted" true "99"
else
    print_result "Classified listing with ISO 4217-like currency accepted" false "99"
fi

# A non-numeric price violates the specified grammar but is warn-first accepted.
LISTING_BAD_PRICE=$(publish "NIP-99 listing with bad price" 30402 \
    --tag d=nip99-bad-price \
    --tag title="Bad price" \
    --tag price=free=USD)
if [ ! -z "$LISTING_BAD_PRICE" ]; then
    print_result "Classified listing with non-numeric price accepted (warn-first)" true "99"
else
    print_result "Classified listing with non-numeric price accepted (warn-first)" false "99"
fi

# --- NIP-B7 Blossom server list ---------------------------------------------
# Servers go in `server` tags per the spec -- not `r` tags.
BLOSSOM_LIST=$(publish "NIP-B7 blossom server list" 10063 \
    --tag server=https://blossom.example.com)
if [ ! -z "$BLOSSOM_LIST" ]; then
    print_result "Blossom server list accepted" true "B7"
else
    print_result "Blossom server list accepted" false "B7"
fi

# A non-http server URL violates the format but is warn-first accepted.
BLOSSOM_BAD=$(publish "NIP-B7 blossom list with bad URL" 10063 \
    --tag server=ftp://blossom.example.com)
if [ ! -z "$BLOSSOM_BAD" ]; then
    print_result "Blossom list with non-http URL accepted (warn-first)" true "B7"
else
    print_result "Blossom list with non-http URL accepted (warn-first)" false "B7"
fi

echo -e "\n${BLUE}Test Summary:${NC}"
echo -e "Total tests: $test_count"
echo -e "${GREEN}Successful: $success_count${NC}"
echo -e "${RED}Failed: $fail_count${NC}"

if [ "$fail_count" -gt 0 ]; then
    exit 1
fi
exit 0