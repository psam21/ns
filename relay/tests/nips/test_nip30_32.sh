#!/bin/bash

# NIP-30 (Custom Emoji) and NIP-32 (Labeling) integration coverage.
#
# Both are in warn-first mode, so a violation is counted in
# nostr_relay_validation_warnings_total and logged but the event is still
# accepted. Every case below therefore asserts ACCEPTANCE; the negative cases
# must be inverted when either rule is promoted to enforcement.
#
# The violating fixtures are real: production holds 322 emoji shortcodes with
# characters the spec forbids (values like "Big Brain" and "F.W. Fly") and 2
# label marks matching no namespace.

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
echo -e "${YELLOW}Testing NIP-30/32 (warn-first)${NC}\n"

# --- NIP-30 Custom Emoji ----------------------------------------------------
EMOJI_OK=$(publish "Hello :smile_1:" 1 \
    --tag emoji=smile_1=https://example.com/smile.png)
if [ ! -z "$EMOJI_OK" ]; then
    print_result "Emoji with valid shortcode accepted" true "30"
else
    print_result "Emoji with valid shortcode accepted" false "30"
fi

# A shortcode with a space violates the spec's MUST but is warn-first accepted.
EMOJI_SPACE=$(publish "Hello :Big Brain:" 1 \
    --tag emoji="Big Brain=https://example.com/brain.png")
if [ ! -z "$EMOJI_SPACE" ]; then
    print_result "Emoji with spaced shortcode accepted (warn-first)" true "30"
else
    print_result "Emoji with spaced shortcode accepted (warn-first)" false "30"
fi

# The optional set address form.
EMOJI_SET=$(publish "Hello :ablobcatrainbow:" 1 \
    --tag emoji="ablobcatrainbow=https://example.com/a.png=30030:79c2cae114ea28a981e7559b4fe7854a473521a8d22a66bbab9fa248eb820ff6:blobcats")
if [ ! -z "$EMOJI_SET" ]; then
    print_result "Emoji with set address accepted" true "30"
else
    print_result "Emoji with set address accepted" false "30"
fi

# --- NIP-32 Labeling --------------------------------------------------------
LABEL=$(publish "NIP-32 label probe" 1985 \
    --tag L=com.example.ontology \
    --tag l=VI-hum=com.example.ontology \
    --tag p=3698dce79f3b443cb8d62877630c7954bbcf6b920f5b78b3d3e2a90cf18f1fed)
if [ ! -z "$LABEL" ]; then
    print_result "Label with matching namespace accepted" true "32"
else
    print_result "Label with matching namespace accepted" false "32"
fi

# A mark matching no L namespace violates the MUST but is warn-first accepted.
LABEL_MISMATCH=$(publish "NIP-32 label mismatch probe" 1985 \
    --tag L=one \
    --tag l=a=two \
    --tag p=3698dce79f3b443cb8d62877630c7954bbcf6b920f5b78b3d3e2a90cf18f1fed)
if [ ! -z "$LABEL_MISMATCH" ]; then
    print_result "Label with unmatched mark accepted (warn-first)" true "32"
else
    print_result "Label with unmatched mark accepted (warn-first)" false "32"
fi

# A label event with no target tag violates the second MUST.
LABEL_NO_TARGET=$(publish "NIP-32 label without target" 1985 \
    --tag L=one \
    --tag l=a=one)
if [ ! -z "$LABEL_NO_TARGET" ]; then
    print_result "Label without target accepted (warn-first)" true "32"
else
    print_result "Label without target accepted (warn-first)" false "32"
fi

echo -e "\n${BLUE}Test Summary:${NC}"
echo -e "Total tests: $test_count"
echo -e "${GREEN}Successful: $success_count${NC}"
echo -e "${RED}Failed: $fail_count${NC}"

if [ "$fail_count" -gt 0 ]; then
    exit 1
fi
exit 0