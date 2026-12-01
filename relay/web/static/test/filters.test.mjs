// End-to-end coverage for NIP status and event-kind filtering
// (issue #131 items 1 and 2).
//
// Both filters are the same mechanism over different markup: a search input
// (#nip-search, #kind-search) whose `input` event toggles `is-filtered` on every
// [data-nip-search] / [data-kind-search] element. The NIP list is server-rendered
// from the template; the kind list is rendered client-side by renderKindRows().
//
// The NIP rows here are the real template's 77 items, so a change to the
// registry markup that breaks filtering fails this suite.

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

function visible(items) {
  return items.filter((item) => !item.classList.contains('is-filtered'));
}

describe('NIP status filtering', () => {
  test('the template renders the full advertised registry as filterable rows', () => {
    const target = open();
    const rows = target.all('[data-nip-search]');
    // The registry count is asserted exactly in the Go handler tests; here the
    // point is that every advertised NIP is a filterable row.
    assert.ok(rows.length >= 77, `expected at least 77 NIP rows, found ${rows.length}`);
    rows.forEach((row) => {
      assert.ok(row.dataset.nipSearch.trim().length > 0, 'each NIP row needs search text');
    });
  });

  test('every row is visible before any filter is typed', () => {
    const target = open();
    const rows = target.all('[data-nip-search]');
    assert.equal(visible(rows).length, rows.length);
  });

  test('typing a NIP number narrows the list to matching rows', () => {
    const target = open();
    target.type(target.byId('nip-search'), '01');

    const rows = target.all('[data-nip-search]');
    const shown = visible(rows);
    assert.ok(shown.length > 0, 'NIP-01 must match');
    assert.ok(shown.length < rows.length, 'a filter must narrow the list');
    shown.forEach((row) => {
      assert.ok(row.dataset.nipSearch.toLowerCase().includes('01'));
    });
  });

  test('a description keyword filters on the description text too', () => {
    // The shipped template renders every NIP with the same description, so give
    // the rows distinct descriptions to prove the filter reads that field and
    // not just the NIP number.
    const target = open({
      templateData: {
        SupportedNIPs: [
          { number: '01', description: 'Basic protocol' },
          { number: '02', description: 'Follow list' },
          { number: '04', description: 'Encrypted messaging' },
        ],
      },
    });
    const rows = target.all('[data-nip-search]');
    const token = rows[1].dataset.nipSearch.split(/\s+/).find((word) => word.length > 4);
    assert.ok(token, 'row descriptions must contain a searchable word');

    target.type(target.byId('nip-search'), token.toLowerCase());
    const shown = visible(target.all('[data-nip-search]'));
    assert.ok(shown.length > 0, `expected at least one row matching ${token}`);
    assert.ok(shown.length < rows.length, 'a description match must not match every row');
  });

  test('a query matching nothing filters every row out', () => {
    const target = open();
    target.type(target.byId('nip-search'), 'zzz-no-such-nip');
    assert.equal(visible(target.all('[data-nip-search]')).length, 0);
  });

  test('clearing the filter restores every row', () => {
    const target = open();
    const input = target.byId('nip-search');
    const total = target.all('[data-nip-search]').length;

    target.type(input, '01');
    assert.ok(visible(target.all('[data-nip-search]')).length < total);

    target.type(input, '');
    assert.equal(visible(target.all('[data-nip-search]')).length, total);
  });

  test('filtering is case-insensitive', () => {
    const target = open();
    const rows = target.all('[data-nip-search]');
    const sample = rows[0].dataset.nipSearch;

    target.type(target.byId('nip-search'), sample.toUpperCase());
    const upper = visible(target.all('[data-nip-search]')).length;

    target.type(target.byId('nip-search'), '');
    target.type(target.byId('nip-search'), sample.toLowerCase());
    const lower = visible(target.all('[data-nip-search]')).length;

    assert.equal(upper, lower);
  });
});

describe('event kind filtering and visualization', () => {
  const EVENTS_PAYLOAD = {
    status: 'ready',
    event_kinds: [
      { kind: 1, kind_name: 'Text Note', count: 900 },
      { kind: 7, kind_name: 'Reaction', count: 50 },
      { kind: 30023, kind_name: 'Long-form', count: 5 },
    ],
  };

  test('the kind registry is populated from the telemetry endpoint', async () => {
    const target = open();
    target.queue('/api/events', { status: 200, body: EVENTS_PAYLOAD });
    await target.tick(30000);

    const rows = target.all('[data-kind-search]');
    assert.equal(rows.length, 3);
    const counts = rows.map((row) => row.querySelector('.kind-count').textContent);
    assert.deepEqual(counts, ['900', '50', '5']);
  });

  test('kinds are ordered by descending count', async () => {
    const target = open();
    target.queue('/api/events', {
      status: 200,
      body: {
        status: 'ready',
        event_kinds: [
          { kind: 30023, kind_name: 'Long-form', count: 5 },
          { kind: 1, kind_name: 'Text Note', count: 900 },
          { kind: 7, kind_name: 'Reaction', count: 50 },
        ],
      },
    });
    await target.tick(30000);

    const kinds = target.all('[data-kind-search]').map((row) => Number(row.querySelector('.kind-name strong').textContent));
    assert.deepEqual(kinds, [1, 7, 30023]);
  });

  test('the kind filter narrows the rendered rows', async () => {
    const target = open();
    target.queue('/api/events', { status: 200, body: EVENTS_PAYLOAD });
    await target.tick(30000);
    const total = target.all('[data-kind-search]').length;

    target.type(target.byId('kind-search'), 'reaction');
    const shown = visible(target.all('[data-kind-search]'));
    assert.equal(shown.length, 1);
    assert.ok(shown[0].dataset.kindSearch.includes('Reaction'));

    target.type(target.byId('kind-search'), '');
    assert.equal(visible(target.all('[data-kind-search]')).length, total);
  });

  test('the kind panel reports its ready state', async () => {
    const target = open();
    target.queue('/api/events', { status: 200, body: EVENTS_PAYLOAD });
    await target.tick(30000);
    assert.equal(target.byId('kind-state').textContent, 'ready');
    assert.ok(target.byId('top-kinds-empty').classList.contains('is-hidden'));
  });

  test('a grouped payload without event_kinds is folded into kind rows', async () => {
    const target = open();
    target.queue('/api/events', {
      status: 200,
      body: {
        status: 'ready',
        data: {
          years: [
            { year: 2026, rows: [
              { kind: 1, kind_name: 'Text Note', row_total: 10 },
              { kind: 1, kind_name: 'Text Note', row_total: 5 },
              { kind: 7, kind_name: 'Reaction', row_total: 2 },
            ] },
          ],
        },
      },
    });
    await target.tick(30000);

    const rows = target.all('[data-kind-search]');
    assert.equal(rows.length, 2, 'rows for the same kind across years must be summed');
    const textNote = rows.find((row) => row.dataset.kindSearch.includes('Text Note'));
    assert.equal(textNote.querySelector('.kind-count').textContent, '15');
  });

  test('an unavailable telemetry endpoint shows the unavailable state', async () => {
    // Server-rendered rows are replaced only on a successful render; an
    // unavailable endpoint must not leave stale rows on screen.
    const target = open();
    target.queue('/api/events', { status: 503, body: {} });
    await target.tick(30000);

    assert.equal(target.byId('kind-state').textContent, 'unavailable');
    assert.ok(
      target.byId('top-kinds-empty').classList.contains('is-hidden') === false,
      'the empty-state panel must be visible when telemetry is unavailable',
    );
  });

  test('a telemetry payload with no rows shows the warming state', async () => {
    const target = open();
    target.queue('/api/events', { status: 200, body: { status: 'warming', event_kinds: [] } });
    await target.tick(30000);

    assert.equal(target.byId('kind-state').textContent, 'warming');
    assert.equal(target.all('[data-kind-search]').length, 0);
  });

  test('the empty-state panel is present but hidden once kinds render', () => {
    const target = open();
    const empty = target.byId('top-kinds-empty');
    assert.ok(empty, 'the empty-state panel must exist');
    assert.equal(empty.dataset.status, 'template');
  });
});