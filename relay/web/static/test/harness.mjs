// Loads the real dashboard script against the fake DOM.
//
// The suite must exercise ../script.js as shipped, not a copy of it: a test
// that re-implements the dashboard would keep passing after the dashboard
// broke. So this module reads the actual file from disk, evaluates it in a
// sandbox whose globals are the fakes, and hands back handles to the resulting
// page.
//
// script.js is a classic (non-module) browser script: it declares
// `class RelayDashboard`, `function copyToClipboard`, `function showToast`,
// `function applyTheme` and `function initThemeToggle` at top level, then wires
// everything up on DOMContentLoaded. Evaluating it as a classic script in the
// sandbox reproduces that, and the function declarations become properties of
// the sandbox global -- which is exactly how a browser exposes them to inline
// handlers such as onclick="copyToClipboard('websocket-url')".

import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

import {
  ClipboardStub,
  FakeDocument,
  FakeEvent,
  FakeStorage,
  FetchStub,
  WebSocketStub,
  parseHTML,
} from './dom.mjs';

const HERE = dirname(fileURLToPath(import.meta.url));
export const SCRIPT_PATH = join(HERE, '..', 'script.js');
export const TEMPLATE_PATH = join(HERE, '..', '..', 'templates', 'index.html');

const SCRIPT_SOURCE = readFileSync(SCRIPT_PATH, 'utf8');

// The dashboard template, with its {{range}} blocks expanded against sample
// data so the tests see the same element structure a browser receives.
//
// The NIP registry and the initial kind list are server-rendered; expanding them
// here is what makes the client-side filters and the telemetry rerender
// meaningful. Counts and ids are the template's own field names, so a rename in
// index.html breaks these tests rather than silently matching nothing.
export const TEMPLATE_HTML = readFileSync(TEMPLATE_PATH, 'utf8');

// The NIP registry and the initial kind list are server-rendered; expanding them
// here is what makes the client-side filters and the telemetry rerender
// meaningful. The item shapes mirror the template's field names ({{formatNIP .}}
// for NIPs, {{.Kind}}/{{.KindName}}/{{.Count}} for kinds), so a rename in
// index.html breaks these tests rather than silently matching nothing.
export const SAMPLE_NIPS = Array.from({ length: 77 }, (_, index) => `NIP-${index + 1}`);

export const SAMPLE_KINDS = [
  { Kind: 1, KindName: 'Text Note', Count: 900 },
  { Kind: 7, KindName: 'Reaction', Count: 50 },
];

export function sampleTemplateHTML(overrides = {}) {
  return renderTemplate(TEMPLATE_HTML, {
    SupportedNIPs: SAMPLE_NIPS,
    EventKinds: SAMPLE_KINDS,
    ...overrides,
  });
}

// Timer bookkeeping. The dashboard sets intervals for stats (5s), telemetry
// (30s), the clock (1s) and card pulses (30s); a test that left them running
// would keep the process alive and leak state between cases.
class FakeTimers {
  constructor() {
    this.nextId = 1;
    this.pending = new Map();
  }

  setTimeout(fn, delay = 0, guard = null) {
    const id = this.nextId++;
    this.pending.set(id, { fn, delay, interval: delay, repeat: false, guard });
    return id;
  }

  setInterval(fn, delay = 0, guard = null) {
    const id = this.nextId++;
    this.pending.set(id, { fn, delay, interval: delay, repeat: true, guard });
    return id;
  }

  clearTimeout(id) {
    this.pending.delete(id);
  }

  clearInterval(id) {
    this.pending.delete(id);
  }

  // Runs every callback whose deadline has arrived, once. `now` is the fake
  // clock, so tests advance time deterministically instead of sleeping. A
  // repeating callback is rescheduled rather than run in a loop, which keeps
  // advance() bounded even for a 1s clock interval.
  //
  // A timer's own guard, or the page-level guard, is checked before each
  // callback so a disposed page cannot run a timer left behind by an earlier
  // test.
  advance(now, guard = () => false) {
    for (const [id, timer] of [...this.pending]) {
      if (guard() || (timer.guard && timer.guard())) {
        this.pending.clear();
        return;
      }
      if (timer.delay > now) continue;
      if (timer.repeat) {
        timer.delay = now + timer.interval;
      } else {
        this.pending.delete(id);
      }
      timer.fn();
    }
  }

  clearAll() {
    this.pending.clear();
  }

  get size() {
    return this.pending.size;
  }
}

export class DashboardPage {
  constructor(options = {}) {
    this.document = new FakeDocument();
    this.storage = new FakeStorage(options.storage);
    this.fetchStub = new FetchStub();
    this.clipboard = new ClipboardStub();
    this.timers = new FakeTimers();

    WebSocketStub.reset();
    this.WebSocket = WebSocketStub;

    const document = this.document;
    const timers = this.timers;
    this.disposed = false;

    // The sandbox global. `window` must be the global itself: script.js reads
    // window.localStorage, window.location and window.scrollX, and a separate
    // object would let those diverge from the bare globals.
    const sandbox = {
      console: sandboxConsole(options.console),
      document,
      localStorage: this.storage,
      sessionStorage: new FakeStorage(),
      navigator: { clipboard: this.clipboard, userAgent: 'dashboard-e2e' },
      location: {
        protocol: options.protocol || 'https:',
        host: options.host || 'relay.epochshield.com',
        href: `${options.protocol || 'https:'}//${options.host || 'relay.epochshield.com'}/`,
      },
      WebSocket: WebSocketStub,
      fetch: (url, opts) => this.fetchStub.fetch(url, opts),
      setTimeout: (fn, delay) => timers.setTimeout(fn, delay, () => this.disposed),
      setInterval: (fn, delay) => timers.setInterval(fn, delay, () => this.disposed),
      clearTimeout: (id) => timers.clearTimeout(id),
      clearInterval: (id) => timers.clearInterval(id),
      Date,
      Math,
      JSON,
      Number,
      String,
      Boolean,
      Array,
      Object,
      Map,
      Set,
      Promise,
      Error,
      // scrollX/scrollY are read by the tooltip positioning code.
      scrollX: 0,
      scrollY: 0,
      innerWidth: 1280,
      innerHeight: 720,
    };
    // `window` must be the global itself: script.js reads window.localStorage,
    // window.location and window.scrollX, and a separate object would let those
    // diverge from the bare globals.
    sandbox.window = sandbox;
    sandbox.globalThis = sandbox;
    this.sandbox = sandbox;

    vm.createContext(sandbox);

    // Seed the markup. The template's {{range}} blocks are expanded against sample
    // data rather than stripped: the suite asserts behaviour over the same
    // element structure a browser receives, and the Go handler tests already
    // cover the real server-side rendering.
    const body = options.body === undefined ? sampleTemplateHTML(options.templateData) : options.body;
    parseHTML(document, body);

    this.load();
  }

  // Queue a response for one endpoint, replacing anything already queued for it.
//
// The dashboard fetches /api/stats and /api/events during load(). A test queues
// its payload after construction, so the queue must be replaced rather than
// appended: otherwise the load-time call has already drained the slot and the
// test's tick gets a 503. Replacing makes "queue, then tick" the reliable order.
  queue(url, response) {
    this.fetchStub.enqueue(url, response);
    return this;
  }

  // Drive the dashboard's periodic work by advancing the fake clock, then let the
  // resulting fetches settle.
  //
  // updateStatElement writes the new value inside a 100ms setTimeout (the
  // highlight animation), so the clock is advanced again to let that land. A
  // single advance would leave the DOM showing the pre-update value and the test
  // would appear to fail on a working dashboard.
  async tick(milliseconds) {
    this.timers.advance(milliseconds, () => this.disposed);
    await this.flush();
    this.timers.advance(milliseconds + 500, () => this.disposed);
    await this.flush();
    return this;
  }

  // Evaluate script.js, fire DOMContentLoaded, and settle the fetches the
// dashboard makes on load.
//
// The load-time calls are drained before the constructor returns. A response a
// test queues afterwards therefore belongs to the tick it is driving, rather than
// being swallowed by the initial load.
load() {
    vm.runInContext(SCRIPT_SOURCE, this.sandbox, { filename: SCRIPT_PATH });
    this.document.readyState = 'complete';
    this.document.dispatchEvent(new FakeEvent('DOMContentLoaded'));
    this.loadSettled = this.fetchStub.settle();
    // From here on, fetches take queued responses. The load-time calls above
    // were answered inertly and left the queues untouched.
    this.fetchStub.endLoading();
    return this;
  }

  get window() {
    return this.sandbox;
  }

  byId(id) {
    const element = this.document.getElementById(id);
    if (!element) throw new Error(`dashboard page: no element with id ${id}`);
    return element;
  }

  maybeById(id) {
    return this.document.getElementById(id);
  }

  all(selector) {
    return this.document.querySelectorAll(selector);
  }

  // Inline event handlers (onclick="copyToClipboard('websocket-url')") are
  // attributes in the template; a browser compiles them against the global.
  // Tests call the global function directly, which is the same code path.
  call(name, ...args) {
    const fn = this.sandbox[name];
    if (typeof fn !== 'function') throw new Error(`dashboard page: ${name} is not a global function`);
    return fn(...args);
  }

  click(element) {
    element.dispatchEvent(new FakeEvent('click', { bubbles: true }));
    return this;
  }

  type(element, value) {
    element.value = value;
    element.dispatchEvent(new FakeEvent('input', { bubbles: true }));
    return this;
  }

  async flush() {
    // Await the load-time fetches first, then anything the test just triggered.
    if (this.loadSettled) await this.loadSettled;
    await this.fetchStub.settle();
    for (let turn = 0; turn < 5; turn += 1) await Promise.resolve();
    return this;
  }

  // Tears down intervals and blocks any further timer callback, so a test
  // cannot leak timers (or their fetches) into the next one.
  dispose() {
    this.disposed = true;
    this.timers.clearAll();
  }
}

function sandboxConsole(injected) {
  if (injected) return injected;
  return { log() {}, warn() {}, error() {} };
}

// A small renderer for the subset of Go template syntax the dashboard template
// uses. Rendering the real template (rather than shipping pre-rendered markup)
// keeps the tests honest: the suite fails if the template's own control flow
// breaks, not just its wording.
//
// Supported: {{range .X}}...{{end}} (nestable), {{if .X}}...{{else}}...{{end}},
// {{.Field}} / {{.}} / {{len .X}} substitution, and {{formatNIP .}} /
// {{nipDescription .}} calls. Anything else becomes a neutral placeholder, which
// is enough for a behaviour test and avoids re-implementing text/template.
//
// It tokenizes first and builds a node tree, because the template nests an {{if}}
// inside a {{range}}: a non-greedy regex would close the range at the inner
// {{end}} and silently drop the rest of the block.

const ACTION = /\{\{([^{}]*)\}\}/g;

function tokenize(template) {
  const tokens = [];
  let cursor = 0;
  let match;
  ACTION.lastIndex = 0;
  while ((match = ACTION.exec(template)) !== null) {
    if (match.index > cursor) tokens.push({ type: 'text', value: template.slice(cursor, match.index) });
    tokens.push({ type: 'action', value: match[1].trim() });
    cursor = match.index + match[0].length;
  }
  if (cursor < template.length) tokens.push({ type: 'text', value: template.slice(cursor) });
  return tokens;
}

// Parse the token stream into a tree of text / value / range / if nodes.
function parseNodes(tokens) {
  let index = 0;

  const parseUntil = (stop) => {
    const nodes = [];
    while (index < tokens.length) {
      const token = tokens[index];
      if (token.type === 'text') {
        nodes.push({ type: 'text', value: token.value });
        index += 1;
        continue;
      }
      const action = token.value;
      const control = /^(range|if|else|end)\b\s*(.*)$/.exec(action);
      if (control && stop.has(control[1])) return nodes;
      index += 1;

      if (control && control[1] === 'range') {
        const body = parseUntil(new Set(['end']));
        if (tokens[index] && tokens[index].value === 'end') index += 1;
        nodes.push({ type: 'range', field: control[2].replace(/^\./, ''), body });
        continue;
      }
      if (control && control[1] === 'if') {
        const truthy = parseUntil(new Set(['else', 'end']));
        let falsy = [];
        if (tokens[index] && tokens[index].value === 'else') {
          index += 1;
          falsy = parseUntil(new Set(['end']));
        }
        if (tokens[index] && tokens[index].value === 'end') index += 1;
        nodes.push({ type: 'if', condition: control[2], truthy, falsy });
        continue;
      }
      nodes.push({ type: 'value', expression: action });
    }
    return nodes;
  };

  return parseUntil(new Set());
}

function resolveValue(expression, scope, data) {
  const trimmed = expression.trim();
  if (trimmed === '.') return scope;
  if (trimmed.startsWith('len ')) {
    const value = resolveValue(trimmed.slice(4), scope, data);
    return Array.isArray(value) ? value.length : 0;
  }
  if (trimmed === 'formatNIP .') {
    // The Go template's formatNIP takes the NIP value; sample rows may be a
    // plain string or an object carrying `number`.
    const raw = scope && typeof scope === 'object' ? scope.number : scope;
    const digits = String(raw ?? '').replace(/\D/g, '');
    return digits.padStart(2, '0');
  }
  if (trimmed === 'nipDescription .') {
    // The real description comes from the Go template's nipDescription func.
    // Sample rows may carry their own so tests can prove the filter reads the
    // description field rather than only the NIP number.
    return scope && scope.description !== undefined ? scope.description : 'Protocol description';
  }

  // A leading dot means "field of the current scope" inside a {{range}}
  // ({{.Kind}}); at top level (scope undefined) it is rooted at the template
  // data, so {{.Stats.EventsStored}} and {{.Kind}} both resolve.
  const rootedAtScope = trimmed.startsWith('.') && scope !== undefined;
  const path = trimmed.replace(/^\./, '').split('.').filter(Boolean);
  let current = rootedAtScope ? scope : data;
  for (const segment of path) {
    // A missing key renders as the placeholder, the same as text/template's
    // "<no value>" for an absent field: a test seeding only Stats must not
    // have an unrelated {{.Name}} resolve to a real-looking value.
    if (current === null || current === undefined) return 'template';
    current = current[segment];
  }
  if (current === undefined || current === null) return 'template';
  // Objects render as the placeholder rather than "[object Object]"; the
  // dashboard only ever prints scalars, so a stray object is a template bug.
  return typeof current === 'object' ? 'template' : current;
}

function renderNodes(nodes, scope, data) {
  let out = '';
  for (const node of nodes) {
    if (node.type === 'text') {
      out += node.value;
    } else if (node.type === 'value') {
      const value = resolveValue(node.expression, scope, data);
      out += Array.isArray(value) ? value.join('') : String(value);
    } else if (node.type === 'range') {
      const items = data[node.field];
      if (Array.isArray(items)) {
        for (const item of items) out += renderNodes(node.body, item, data);
      }
    } else if (node.type === 'if') {
      const condition = node.condition.replace(/^not\s+/, '');
      let value = resolveValue(condition, scope, data);
      if (node.condition.startsWith('not ')) value = !value;
      const branch = value ? node.truthy : node.falsy;
      // An {{if}} with no {{else}} renders nothing when false, matching text/template.
      out += renderNodes(branch, scope, data);
    }
  }
  return out;
}

// Render the dashboard template against `data`.
export function renderTemplate(template, data = {}) {
  return renderNodes(parseNodes(tokenize(template)), undefined, data);
}

// Replace {{...}} actions with a neutral placeholder so the markup parses and
// the id/attribute structure the dashboard queries is preserved.
export function stripTemplateActions(html) {
  return html.replace(/\{\{[^}]*\}\}/g, 'template');
}

export { FakeEvent };