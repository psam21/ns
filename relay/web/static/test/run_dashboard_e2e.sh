#!/usr/bin/env bash
# Run the relay dashboard end-to-end suite (issue #131).
#
# The suite loads the shipped web/static/script.js against a minimal DOM and
# drives it the way a user would: clicking the theme toggle, typing in the NIP
# and kind filters, copying the WebSocket endpoint, and rendering telemetry.
#
# It needs Node only -- no browser, no network, no live relay -- so it is safe
# to run on every change and in CI. A browser runner (Playwright/Cypress) would
# add a browser download to CI and to the deploy host for a dashboard whose
# whole state surface is a handful of element ids.

set -Eeuo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

log_info() {
    printf '[INFO] %s\n' "$1"
}

log_error() {
    printf '[ERROR] %s\n' "$1" >&2
    exit 1
}

command -v node >/dev/null 2>&1 || log_error "node is required to run the dashboard E2E suite"

log_info "Dashboard E2E suite: $SCRIPT_DIR"
log_info "Node: $(node --version)"

cd "$SCRIPT_DIR"
node --test

log_info "Dashboard E2E suite passed"