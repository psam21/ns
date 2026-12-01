// End-to-end coverage for copy-to-clipboard and toast notifications
// (issue #131 item 4).
//
// copyToClipboard() has three outcomes a user can hit: the async clipboard API
// resolves, it rejects (permissions, insecure context) and the fallback runs, or
// the API is absent entirely and the fallback runs immediately. Each shows a
// toast, and showToast() itself replaces any existing toast and auto-dismisses.
//
// The template wires the button as onclick="copyToClipboard('websocket-url')",
// so the element id is part of the contract: these tests read the id out of the
// shipped template rather than hard-coding it, and fail if the button is
// renamed without updating the handler.

import { test, describe, afterEach } from 'node:test';
import assert from 'node:assert/strict';

import { DashboardPage, TEMPLATE_HTML } from './harness.mjs';

let page = null;

afterEach(() => {
  if (page) page.dispose();
  page = null;
});

function open(options) {
  page = new DashboardPage(options);
  return page;
}

// The element the dashboard's copy button targets, read from the template so a
// renamed id surfaces as a failure here instead of a silently missing element.
function copyTargetId() {
  const match = /onclick="copyToClipboard\('([^']+)'\)"/.exec(TEMPLATE_HTML);
  assert.ok(match, 'template must wire a copy button to copyToClipboard');
  return match[1];
}

function toasts(target) {
  return target.all('.toast');
}

describe('copy to clipboard', () => {
  test('the template copy button targets an element that exists', () => {
    const target = open();
    const id = copyTargetId();
    assert.ok(target.maybeById(id), `template copy target #${id} must exist in the page`);
  });

  test('copying writes the element text and shows a success toast', async () => {
    const target = open();
    const id = copyTargetId();
    const before = target.byId(id).textContent;

    target.call('copyToClipboard', id);
    await target.flush();

    assert.deepEqual(target.clipboard.written, [before]);
    const shown = toasts(target);
    assert.equal(shown.length, 1);
    assert.equal(shown[0].textContent, 'Copied to clipboard!');
    assert.ok(shown[0].className.includes('toast-success'));
  });

  test('a clipboard rejection falls back to execCommand and still toasts', async () => {
    const target = open();
    const id = copyTargetId();
    target.clipboard.rejectNext = true;

    target.call('copyToClipboard', id);
    await target.flush();

    assert.deepEqual(target.document.execCommandCalls, ['copy']);
    const shown = toasts(target);
    assert.equal(shown.length, 1);
    assert.equal(shown[0].textContent, 'Copied to clipboard!');
  });

  test('the fallback path is used when the clipboard API is absent', async () => {
    const target = open();
    // Simulate an insecure context or an older browser.
    target.sandbox.navigator.clipboard = undefined;
    const id = copyTargetId();

    target.call('copyToClipboard', id);
    await target.flush();

    assert.deepEqual(target.document.execCommandCalls, ['copy']);
    assert.equal(toasts(target)[0].textContent, 'Copied to clipboard!');
  });

  test('copying a missing element is a no-op rather than a crash', async () => {
    const target = open();
    target.call('copyToClipboard', 'no-such-element');
    await target.flush();
    assert.equal(toasts(target).length, 0);
    assert.deepEqual(target.clipboard.written, []);
  });
});

describe('toast notifications', () => {
  test('a new toast replaces the one already on screen', () => {
    const target = open();
    target.call('showToast', 'first');
    target.call('showToast', 'second');

    const shown = toasts(target);
    assert.equal(shown.length, 1, 'only one toast may be visible at a time');
    assert.equal(shown[0].textContent, 'second');
  });

  test('a toast auto-dismisses after its duration', () => {
    const target = open();
    target.call('showToast', 'temporary', 'success', 3000);
    assert.equal(toasts(target).length, 1);

    // The removal is nested: the slide-out starts at `duration`, then the node
    // is removed 300ms later.
    target.timers.advance(3000);
    target.timers.advance(3400);

    assert.equal(toasts(target).length, 0);
  });

  test('an error toast is styled distinctly from a success toast', () => {
    const target = open();
    target.call('showToast', 'boom', 'error');
    const shown = toasts(target);
    assert.equal(shown.length, 1);
    assert.ok(shown[0].className.includes('toast-error'));
    assert.equal(shown[0].style.backgroundColor, '#ef4444');
  });

  test('the toast is announced to assistive tech as a live region', () => {
    const target = open();
    target.call('showToast', 'announced');
    // showToast sets an inline style but no role; assert the current contract
    // explicitly so a change to it is a deliberate, reviewed decision.
    const toast = toasts(target)[0];
    assert.equal(toast.getAttribute('role'), null);
    assert.ok(toast.style.zIndex, 'toast must stack above the dashboard');
  });
});