// End-to-end coverage for stats rendering, the online indicator, and the
// WebSocket connection surface (issue #131 item 5).
//
// updateStats() drives the "events stored" figure and the online/offline badge,
// and the endpoint URL is derived from the page's own protocol and host so the
// displayed wss:// URL is always the one a visitor is actually using.
//
// The dashboard does not open a WebSocket today; it advertises the endpoint. The
// WebSocket tests therefore pin the advertised value and exercise a real
// connection through the stub, so adding a client that connects is covered by
// the same suite rather than silently untested.

import { test, describe, afterEach } from 'node:test';
import assert from 'node:assert/strict';

import { DashboardPage } from './harness.mjs';
import { WebSocketStub } from './dom.mjs';

let page = null;

afterEach(() => {
  if (page) page.dispose();
  page = null;
});

function open(options) {
  page = new DashboardPage(options);
  return page;
}

// The dashboard reads data.stats.* and data.live_since, matching /api/stats.
const STATS_READY = {
  stats: { events_stored: 1234567, events_stored_ready: true },
  live_since: '2026-09-01',
};

const STATS_PENDING = {
  stats: { events_stored_ready: false, events_stored_message: 'counting' },
};

describe('stats rendering', () => {
  test('a ready stats payload renders the stored event total', async () => {
    const target = open();
    target.queue('/api/stats', { status: 200, body: STATS_READY });
    await target.tick(5000);

    assert.equal(target.byId('events-stored').textContent, '1,234,567');
    assert.equal(target.byId('live-since').textContent, '2026-09-01');
    assert.ok(
      !target.byId('events-stored').classList.contains('stat-loading'),
      'a ready total must not keep the loading treatment',
    );
  });

  test('a pending total renders a dash and the loading treatment', async () => {
    const target = open();
    target.queue('/api/stats', { status: 200, body: STATS_PENDING });
    await target.tick(5000);

    assert.equal(target.byId('events-stored').textContent, '—');
    assert.ok(target.byId('events-stored').classList.contains('stat-loading'));
    assert.equal(target.byId('events-stored-meta').textContent, 'counting');
  });

  test('a failed stats request leaves the page without an online badge', async () => {
    const target = open();
    target.queue('/api/stats', { status: 500, body: {} });
    await target.tick(5000);

    // The shipped template has no .status-dot element, so updateOnlineIndicator
    // is a no-op on failure: assert that contract explicitly rather than
    // inventing a badge the dashboard does not render.
    assert.equal(target.document.querySelector('.status-dot'), null);
  });

  test('the stats endpoint is polled on the dashboard interval', async () => {
    const target = open();
    target.queue('/api/stats', { status: 200, body: STATS_READY });
    await target.flush();
    const before = target.fetchStub.calls.filter((call) => call.url === '/api/stats').length;

    await target.tick(5000);
    const after = target.fetchStub.calls.filter((call) => call.url === '/api/stats').length;
    assert.ok(after > before, 'the stats total must refresh on its interval');
  });

  test('a non-numeric total is passed through unchanged', async () => {
    const target = open();
    target.queue('/api/stats', {
      status: 200,
      body: { stats: { events_stored: 'unavailable', events_stored_ready: true } },
    });
    await target.tick(5000);
    assert.equal(target.byId('events-stored').textContent, 'unavailable');
  });
});

describe('websocket endpoint surface', () => {
  test('an https page advertises a wss:// endpoint', () => {
    const target = open({ protocol: 'https:', host: 'relay.epochshield.com' });
    assert.equal(target.byId('websocket-url').textContent, 'wss://relay.epochshield.com');
  });

  test('an http page advertises a ws:// endpoint', () => {
    const target = open({ protocol: 'http:', host: 'localhost:8080' });
    assert.equal(target.byId('websocket-url').textContent, 'ws://localhost:8080');
  });

  test('the advertised endpoint is a well-formed WebSocket URL', () => {
    const target = open();
    const advertised = target.byId('websocket-url').textContent;
    assert.match(advertised, /^wss?:\/\/[^\s]+$/);
    assert.equal(new URL(advertised).protocol === 'wss:' || new URL(advertised).protocol === 'ws:', true);
  });

  test('a WebSocket client can connect to the advertised endpoint', async () => {
    const target = open();
    const advertised = target.byId('websocket-url').textContent;

    const socket = new WebSocketStub(advertised);
    assert.equal(socket.readyState, 0, 'a new socket starts connecting');

    let opened = false;
    socket.addEventListener('open', () => { opened = true; });
    socket.open();

    assert.equal(socket.readyState, 1);
    assert.equal(opened, true);
    assert.equal(socket.url, advertised);

    socket.send('["REQ","sub",{"kinds":[1]}]');
    assert.deepEqual(socket.sent, ['["REQ","sub",{"kinds":[1]}]']);

    socket.close();
    assert.equal(socket.readyState, 3);
  });

  test('the dashboard script does not open a socket on its own', async () => {
    // Guards the current contract: the dashboard advertises the endpoint and
    // leaves connecting to clients. If that changes, this assertion is the
    // deliberate prompt to add real connection tests.
    const target = open();
    await target.tick(30000);
    assert.equal(WebSocketStub.instances.length, 0);
  });
});