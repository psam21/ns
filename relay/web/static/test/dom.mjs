// Minimal DOM for dashboard end-to-end tests.
//
// WHY THIS EXISTS
//
// The dashboard in ../script.js is a browser script: it queries elements by id,
// toggles classes, writes localStorage, calls fetch and reads clipboard state.
// Issue #131 asks for end-to-end coverage of exactly those interactions, and the
// repo has no browser automation and CI has no browser installed.
//
// A real browser runner (Playwright/Cypress) would add a browser download to
// every CI run and to the deploy host, for a dashboard whose entire state
// surface is a handful of DOM ids. This harness implements just enough of the
// DOM, and just enough of the browser APIs, to load the real script.js
// unmodified and drive it the way a user would.
//
// It is deliberately NOT a general-purpose DOM. Anything the dashboard does not
// use is absent on purpose: a missing feature should fail loudly in the test
// that needs it rather than silently behaving like a browser.
//
// The parser is a tag-soup scanner, which is all the dashboard templates are.
// Void elements (input, br, img, ...) never nest, and raw-text elements
// (script, style) are consumed to their closing tag so their bodies are not
// parsed as markup.

const VOID_ELEMENTS = new Set([
  'area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input',
  'link', 'meta', 'param', 'source', 'track', 'wbr',
]);

const RAW_TEXT_ELEMENTS = new Set(['script', 'style']);

// Elements whose content model is phrasing content only. The dashboard templates
// never nest a block inside a <p>, but the harness must not silently produce a
// DOM a browser would have restructured, so an unexpected block closes the <p>.
const PHRASING_ONLY_PARENTS = new Set(['p', 'span', 'strong', 'small', 'code', 'b', 'i', 'em', 'a', 'button', 'label']);
const BLOCK_ELEMENTS = new Set([
  'div', 'p', 'section', 'article', 'header', 'footer', 'main', 'aside', 'nav',
  'ul', 'ol', 'li', 'table', 'thead', 'tbody', 'tr', 'td', 'th', 'form',
  'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'pre', 'blockquote', 'figure',
]);

const ENTITIES = {
  amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: '\u00a0',
};

function decodeEntities(text) {
  return text.replace(/&(#x?[0-9a-fA-F]+|[a-zA-Z]+);/g, (match, body) => {
    if (body[0] === '#') {
      const code = body[1] === 'x' || body[1] === 'X'
        ? parseInt(body.slice(2), 16)
        : parseInt(body.slice(1), 10);
      return Number.isFinite(code) ? String.fromCodePoint(code) : match;
    }
    const named = ENTITIES[body.toLowerCase()];
    return named === undefined ? match : named;
  });
}

// An event listener target. The dashboard registers click, input, mouseenter,
// mouseleave, visibilitychange and DOMContentLoaded handlers.
class FakeEventTarget {
  constructor() {
    this.listeners = new Map();
  }

  addEventListener(type, handler, options = {}) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    const capture = typeof options === 'boolean' ? options : Boolean(options.capture);
    this.listeners.get(type).push({ handler, capture });
  }

  removeEventListener(type, handler, options = {}) {
    const handlers = this.listeners.get(type);
    if (!handlers) return;
    const capture = typeof options === 'boolean' ? options : Boolean(options.capture);
    const index = handlers.findIndex((entry) => entry.handler === handler && entry.capture === capture);
    if (index >= 0) handlers.splice(index, 1);
  }

  // Fires capture listeners from the root down, then bubble listeners from the
  // target up. A non-capture listener on the target itself runs once, in the
  // bubble pass: running it in both passes would double every toggle, and the
  // theme switch would look inert because two clicks cancel out.
  dispatchEvent(event) {
    if (!event.target) event.target = this;
    const path = [];
    for (let node = this; node; node = node.parentNode) path.push(node);
    const snapshot = (node) => (node.listeners.get(event.type) || []).slice();

    for (const node of path.slice().reverse()) {
      for (const entry of snapshot(node)) {
        if (!entry.capture) continue;
        entry.handler.call(node, event);
        if (event.stopImmediatePropagation) return !event.defaultPrevented;
      }
      if (event.propagationStopped) return !event.defaultPrevented;
    }

    for (const node of path) {
      for (const entry of snapshot(node)) {
        if (entry.capture) continue;
        entry.handler.call(node, event);
        if (event.stopImmediatePropagation) return !event.defaultPrevented;
      }
      if (event.propagationStopped) break;
    }
    return !event.defaultPrevented;
  }
}

export class FakeEvent {
  constructor(type, options = {}) {
    this.type = type;
    this.bubbles = options.bubbles !== false;
    this.cancelable = options.cancelable !== false;
    this.defaultPrevented = false;
    this.propagationStopped = false;
    this.stopImmediatePropagation = false;
    this.target = null;
    Object.assign(this, options);
  }

  preventDefault() {
    if (this.cancelable) this.defaultPrevented = true;
  }

  stopPropagation() {
    this.propagationStopped = true;
  }

  stopImmediatePropagation() {
    this.propagationStopped = true;
    this.stopImmediatePropagation = true;
  }
}

// The selector grammar the dashboard actually uses: tag, #id, .class,
// [attr] / [attr^="value"] / [attr="value"], and descendant combinators
// (".a .b"). Anything else throws, so a test that needs a new selector shape is
// forced to add it here deliberately rather than getting a silently empty match
// list.
const SELECTOR_TOKEN = /([#.][\w-]+|\[[^\]]+\])/g;

function parseSelector(selector) {
  const source = selector.trim();
  const tag = /^[a-zA-Z0-9-]+/.exec(source);
  const tokens = source.match(SELECTOR_TOKEN) || [];
  return {
    tag: tag ? tag[0].toUpperCase() : null,
    tokens,
    rest: source.slice(tag ? tag[0].length : 0).replace(SELECTOR_TOKEN, ''),
  };
}

// A compound selector: one element with an optional tag, id, classes and
// attribute tests.
function parseCompound(source) {
  const { tag, tokens, rest } = parseSelector(source);
  if (rest) throw new Error(`harness: unsupported selector ${source}`);
  return { tag, tokens };
}

function matchesCompound(node, compound) {
  if (compound.tag && node.tagName !== compound.tag) return false;
  return compound.tokens.every((token) => {
    if (token[0] === '.') return node.classList.contains(token.slice(1));
    if (token[0] === '#') return node.getAttribute('id') === token.slice(1);
    return matchesAttribute(node, token);
  });
}

function matchesAttribute(node, token) {
  const body = token.slice(1, -1);
  const match = /^([\w-]+)(?:\s*(\^?=)\s*(?:"([^"]*)"|'([^']*)'|([^\s]+)))?$/.exec(body);
  if (!match) throw new Error(`harness: unsupported attribute selector ${token}`);
  const [, name, operator, doubleQuoted, singleQuoted, bare] = match;
  const expected = doubleQuoted ?? singleQuoted ?? bare ?? null;
  const actual = node.getAttribute(name);
  if (operator === undefined) return actual !== null;
  if (actual === null) return false;
  if (operator === '=') return actual === expected;
  if (operator === '^=') return actual.startsWith(expected);
  throw new Error(`harness: unsupported attribute operator ${operator}`);
}

function matchesSelector(node, selector) {
  const parts = selector.trim().split(/\s+/).map(parseCompound);
  if (!matchesCompound(node, parts[parts.length - 1])) return false;
  // Walk up for the remaining ancestor compounds, in order.
  let ancestor = node.parentNode;
  for (let index = parts.length - 2; index >= 0; index -= 1) {
    let found = false;
    for (; ancestor; ancestor = ancestor.parentNode) {
      if (ancestor.nodeType === 1 && matchesCompound(ancestor, parts[index])) {
        ancestor = ancestor.parentNode;
        found = true;
        break;
      }
    }
    if (!found) return false;
  }
  return true;
}

// Collect descendants matching a possibly-combinator selector, document order,
// descending into open shadow roots the way querySelector does.
function* descendants(node, selector) {
  for (const child of node.childNodes) {
    if (child.nodeType !== 1) continue;
    if (matchesSelector(child, selector)) yield child;
    yield* descendants(child, selector);
  }
  for (const root of node.shadowRoots || []) yield* descendants(root, selector);
}

export class ClassList {
  constructor(owner) {
    this.owner = owner;
  }

  get set() {
    const value = this.owner.getAttribute('class');
    return new Set(value ? value.split(/\s+/).filter(Boolean) : []);
  }

  write(next) {
    this.owner.setAttribute('class', [...next].join(' '));
  }

  contains(name) {
    return this.set.has(name);
  }

  add(...names) {
    const next = this.set;
    names.forEach((name) => next.add(name));
    this.write(next);
  }

  remove(...names) {
    const next = this.set;
    names.forEach((name) => next.delete(name));
    this.write(next);
  }

  toggle(name, force) {
    const next = this.set;
    const shouldAdd = force === undefined ? !next.has(name) : Boolean(force);
    if (shouldAdd) next.add(name);
    else next.delete(name);
    this.write(next);
    return shouldAdd;
  }
}

export class FakeElement extends FakeEventTarget {
  constructor(tagName, ownerDocument) {
    super();
    this.nodeType = 1;
    this.tagName = tagName.toUpperCase();
    this.ownerDocument = ownerDocument;
    this.parentNode = null;
    this.childNodes = [];
    this.attributes = new Map();
    this.style = {};
    // dataset is a live view over the data-* attributes, as in the DOM: the
    // dashboard writes row.dataset.kindSearch and the filter reads it back.
    // The `in` operator and Object.keys must agree with the attribute set, so
    // getOwnPropertyDescriptor reports undefined for absent data-* keys.
    const attrName = (key) => `data-${String(key).replace(/[A-Z]/g, (c) => `-${c.toLowerCase()}`)}`;
    const camel = (name) => name.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
    this.dataset = new Proxy({}, {
      get: (target, key) => (typeof key === 'string' ? this.getAttribute(attrName(key)) ?? undefined : undefined),
      set: (target, key, value) => {
        this.setAttribute(attrName(key), value);
        return true;
      },
      has: (target, key) => typeof key === 'string' && this.hasAttribute(attrName(key)),
      deleteProperty: (target, key) => {
        this.removeAttribute(attrName(key));
        return true;
      },
      ownKeys: () => [...this.attributes.keys()].filter((name) => name.startsWith('data-')).map(camel),
      getOwnPropertyDescriptor: (target, key) => (typeof key === 'string' && this.hasAttribute(attrName(key))
        ? { enumerable: true, configurable: true, value: this.getAttribute(attrName(key)), writable: true }
        : undefined),
    });
    this.shadowRoots = [];
    this.scrollTop = 0;
    this.classList = new ClassList(this);
    this.selectionSelected = false;
    this._innerHTML = null;
  }

  get className() {
    return this.getAttribute('class') || '';
  }

  set className(value) {
    this.setAttribute('class', value);
  }

  get children() {
    return this.childNodes.filter((node) => node.nodeType === 1);
  }

  getAttribute(name) {
    return this.attributes.has(name) ? this.attributes.get(name) : null;
  }

  setAttribute(name, value) {
    const text = String(value);
    this.attributes.set(name, text);
    if (name === 'id') this.ownerDocument.registerId(this, text);
  }

  removeAttribute(name) {
    this.attributes.delete(name);
  }

  hasAttribute(name) {
    return this.attributes.has(name);
  }

  appendChild(node) {
    if (node.parentNode) node.parentNode.removeChild(node);
    node.parentNode = this;
    this.childNodes.push(node);
    return node;
  }

  removeChild(node) {
    const index = this.childNodes.indexOf(node);
    if (index >= 0) this.childNodes.splice(index, 1);
    node.parentNode = null;
    return node;
  }

  replaceChildren(...nodes) {
    this.childNodes.forEach((node) => { node.parentNode = null; });
    this.childNodes = [];
    nodes.forEach((node) => this.appendChild(node));
  }

  remove() {
    if (this.parentNode) this.parentNode.removeChild(this);
  }

  get textContent() {
    return this.childNodes.map((node) => node.textContent).join('');
  }

  set textContent(value) {
    this.replaceChildren();
    if (value !== '' && value !== null && value !== undefined) {
      this.appendChild(this.ownerDocument.createTextNode(String(value)));
    }
  }

  // Setting innerHTML parses the fragment, as in a browser: the dashboard writes
  // row.innerHTML = '<div class="kind-name">...' and then queries into it, so
  // storing the string without parsing would leave those queries empty.
  get innerHTML() {
    if (this._innerHTML !== null) return this._innerHTML;
    return this.childNodes.map((node) => node.outerHTML ?? node.textContent).join('');
  }

  set innerHTML(value) {
    this._innerHTML = null;
    this.replaceChildren();
    parseHTML(this.ownerDocument, String(value), this);
  }

  get outerHTML() {
    const tag = this.tagName.toLowerCase();
    const attrs = [...this.attributes]
      .map(([name, value]) => ` ${name}="${value}"`)
      .join('');
    return `<${tag}${attrs}>${this.innerHTML}</${tag}>`;
  }

  querySelector(selector) {
    return this.querySelectorAll(selector)[0] || null;
  }

  querySelectorAll(selector) {
    return [...descendants(this, selector)];
  }

  closest(selector) {
    for (let node = this; node; node = node.parentNode) {
      if (node.nodeType === 1 && matchesSelector(node, selector)) return node;
    }
    return null;
  }

  matches(selector) {
    return matchesSelector(this, selector);
  }

  getBoundingClientRect() {
    return { left: 10, top: 20, right: 110, bottom: 40, width: 100, height: 20, x: 10, y: 20 };
  }

  focus() {
    this.ownerDocument.activeElement = this;
  }

  select() {
    this.selectionSelected = true;
  }

  setSelectionRange() {}

  attachShadow() {
    return new FakeShadowRoot(this);
  }
}

class FakeTextNode {
  constructor(text) {
    this.nodeType = 3;
    this.textContent = text;
    this.parentNode = null;
  }

  get outerHTML() {
    return this.textContent;
  }
}

class FakeShadowRoot extends FakeEventTarget {
  constructor(host) {
    super();
    this.nodeType = 11;
    this.host = host;
    this.childNodes = [];
    host.shadowRoots.push(this);
  }

  get children() {
    return this.childNodes.filter((node) => node.nodeType === 1);
  }

  appendChild(node) {
    if (node.parentNode) node.parentNode.removeChild(node);
    node.parentNode = this;
    this.childNodes.push(node);
    return node;
  }

  removeChild(node) {
    const index = this.childNodes.indexOf(node);
    if (index >= 0) this.childNodes.splice(index, 1);
    node.parentNode = null;
    return node;
  }

  replaceChildren(...nodes) {
    this.childNodes.forEach((node) => { node.parentNode = null; });
    this.childNodes = [];
    nodes.forEach((node) => this.appendChild(node));
  }

  querySelector(selector) {
    return this.querySelectorAll(selector)[0] || null;
  }

  querySelectorAll(selector) {
    return [...descendants(this, selector)];
  }

  get textContent() {
    return this.childNodes.map((node) => node.textContent).join('');
  }
}

export class FakeDocument extends FakeEventTarget {
  constructor() {
    super();
    this.nodeType = 9;
    this.ids = new Map();
    this.documentElement = new FakeElement('html', this);
    this.head = new FakeElement('head', this);
    this.body = new FakeElement('body', this);
    this.documentElement.appendChild(this.head);
    this.documentElement.appendChild(this.body);
    this.hidden = false;
    this.activeElement = this.body;
    this.execCommandCalls = [];
    this.readyState = 'loading';
  }

  registerId(element, id) {
    this.ids.set(id, element);
  }

  createElement(tagName) {
    return new FakeElement(tagName, this);
  }

  createTextNode(text) {
    return new FakeTextNode(text);
  }

  getElementById(id) {
    return this.ids.get(id) || null;
  }

  querySelector(selector) {
    return this.querySelectorAll(selector)[0] || null;
  }

  querySelectorAll(selector) {
    const selectors = selector.split(',').map((part) => part.trim()).filter(Boolean);
    const seen = new Set();
    const out = [];
    for (const part of selectors) {
      for (const node of descendants(this.documentElement, part)) {
        if (!seen.has(node)) {
          seen.add(node);
          out.push(node);
        }
      }
    }
    return out;
  }

  execCommand(command) {
    this.execCommandCalls.push(command);
    return true;
  }

  // Fires DOMContentLoaded once parsing is done, as a browser does.
  ready() {
    this.readyState = 'complete';
    this.dispatchEvent(new FakeEvent('DOMContentLoaded'));
  }
}

// localStorage stand-in. The theme is persisted under a versioned key, so the
// suite must be able to seed and inspect it across page loads.
export class FakeStorage {
  constructor(seed = {}) {
    this.map = new Map(Object.entries(seed));
  }

  get length() {
    return this.map.size;
  }

  key(index) {
    return [...this.map.keys()][index] ?? null;
  }

  getItem(key) {
    return this.map.has(String(key)) ? this.map.get(String(key)) : null;
  }

  setItem(key, value) {
    this.map.set(String(key), String(value));
  }

  removeItem(key) {
    this.map.delete(String(key));
  }

  clear() {
    this.map.clear();
  }
}

// fetch double, keyed by URL.
//
// The dashboard fetches /api/stats and /api/events during load(), before a test
// can queue anything. If those load-time calls consumed the queue, a payload a
// test queued afterwards would be gone. So a call made while the page is still
// loading is answered with an inert 503 and does NOT touch the queue; from then
// on, each call takes the next queued response for its URL.
//
// An endpoint with nothing queued also gets a 503, so the dashboard's own error
// path runs rather than a misleading empty success.
//
// respondWith() overrides all routing with a single handler, which is how the
// failure and malformed-payload tests work. An Error instance is thrown, so
// rejection paths are reachable.
//
// Calls are recorded as pending promises so a test can await the dashboard's own
// async work instead of guessing at a sleep. Without that, a fetch that resolves
// after the test ends surfaces as an unhandled rejection rather than a failure
// in the test that caused it.
export class FetchStub {
  constructor() {
    this.queues = new Map();
    this.handler = null;
    this.calls = [];
    this.pending = [];
    this.loading = true;
  }

  // Called by the page once load-time fetches have been made.
  endLoading() {
    this.loading = false;
  }

  respondWith(handler) {
    this.handler = handler;
    return this;
  }

  enqueue(url, response) {
    if (!this.queues.has(url)) this.queues.set(url, []);
    this.queues.get(url).push(response);
    return this;
  }

  async fetch(url, options = {}) {
    this.calls.push({ url, options, loading: this.loading });
    let resolve;
    this.pending.push(new Promise((done) => { resolve = done; }));

    const queue = this.queues.get(url);
    let next;
    if (this.handler) {
      next = this.handler(url, options);
    } else if (this.loading) {
      next = { status: 503, body: { error: 'page still loading' } };
    } else if (queue && queue.length > 0) {
      next = queue.shift();
    } else {
      next = { status: 503, body: { error: 'no queued response' } };
    }

    if (next instanceof Error) {
      resolve();
      throw next;
    }
    const response = {
      ok: next.status >= 200 && next.status < 300,
      status: next.status,
      json: async () => next.body,
      text: async () => JSON.stringify(next.body),
    };
    resolve();
    return response;
  }

  // Resolves once every fetch started so far has settled.
  async settle() {
    await Promise.all(this.pending);
    this.pending = [];
  }
}

// WebSocket double. The dashboard only renders the endpoint URL today, but the
// suite asserts the connection surface behaves, so a client that starts
// connecting later is already covered.
export class WebSocketStub {
  constructor(url, protocols) {
    this.url = url;
    this.protocols = protocols;
    this.readyState = 0;
    this.sent = [];
    this.listeners = new Map();
    WebSocketStub.instances.push(this);
  }

  addEventListener(type, handler) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(handler);
  }

  send(payload) {
    this.sent.push(payload);
  }

  close() {
    this.readyState = 3;
    this.emit('close', {});
  }

  emit(type, event) {
    (this.listeners.get(type) || []).forEach((handler) => handler(event));
  }

  // Test helper: move the socket to open and notify handlers.
  open() {
    this.readyState = 1;
    this.emit('open', {});
  }

  static reset() {
    WebSocketStub.instances = [];
  }
}
WebSocketStub.instances = [];

// Clipboard double with a switchable failure, so both the resolved and the
// rejected branch of copyToClipboard are exercised.
export class ClipboardStub {
  constructor() {
    this.written = [];
    this.rejectNext = false;
  }

  async writeText(text) {
    if (this.rejectNext) {
      this.rejectNext = false;
      throw new Error('clipboard denied');
    }
    this.written.push(text);
  }
}

export function jsonResponse(body, status = 200) {
  return { status, body };
}

// Parse an HTML fragment into `target` (a body by default). Sufficient for the
// dashboard templates: no implicit tag closing beyond <p>, no foster parenting,
// no table fixups.
export function parseHTML(document, html, target = document.body) {
  const stack = [target];
  const top = () => stack[stack.length - 1];
  let index = 0;

  const appendText = (text) => {
    if (text) top().appendChild(document.createTextNode(decodeEntities(text)));
  };

  while (index < html.length) {
    const nextTag = html.indexOf('<', index);
    if (nextTag === -1) {
      appendText(html.slice(index));
      break;
    }
    appendText(html.slice(index, nextTag));

    if (html.startsWith('<!--', nextTag)) {
      const end = html.indexOf('-->', nextTag);
      index = end === -1 ? html.length : end + 3;
      continue;
    }

    const closeMatch = /^<\/([a-zA-Z0-9-]+)\s*>/.exec(html.slice(nextTag));
    if (closeMatch) {
      const name = closeMatch[1].toLowerCase();
      for (let depth = stack.length - 1; depth > 0; depth -= 1) {
        if (stack[depth].tagName.toLowerCase() === name) {
          stack.length = depth;
          break;
        }
      }
      index = nextTag + closeMatch[0].length;
      continue;
    }

    const openMatch = /^<([a-zA-Z0-9-]+)((?:\s+[^\s=>/]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+))?)*)\s*\/?>/.exec(html.slice(nextTag));
    if (!openMatch) {
      appendText('<');
      index = nextTag + 1;
      continue;
    }

    const [, rawName, rawAttrs] = openMatch;
    const name = rawName.toLowerCase();

    // Implicit closes. A browser never nests a block inside a <p>, so an
    // unexpected block start closes the open <p> first. Without this the harness
    // would happily build a tree no browser could produce.
    if (BLOCK_ELEMENTS.has(name)) {
      for (let depth = stack.length - 1; depth > 0; depth -= 1) {
        const open = stack[depth].tagName.toLowerCase();
        if (PHRASING_ONLY_PARENTS.has(open) && open !== 'a') {
          stack.length = depth;
          break;
        }
        if (BLOCK_ELEMENTS.has(open)) break;
      }
    }

    const element = document.createElement(name);
    const attrPattern = /([^\s=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+)))?/g;
    let attr;
    while ((attr = attrPattern.exec(rawAttrs || '')) !== null) {
      const value = attr[2] ?? attr[3] ?? attr[4] ?? '';
      element.setAttribute(attr[1], decodeEntities(value));
    }
    top().appendChild(element);
    index = nextTag + openMatch[0].length;

    if (RAW_TEXT_ELEMENTS.has(name)) {
      const closeTag = `</${name}`;
      const end = html.toLowerCase().indexOf(closeTag, index);
      const raw = end === -1 ? html.slice(index) : html.slice(index, end);
      if (raw) element.appendChild(document.createTextNode(raw));
      index = end === -1 ? html.length : html.indexOf('>', end) + 1;
      continue;
    }

    if (!VOID_ELEMENTS.has(name) && !openMatch[0].endsWith('/>')) stack.push(element);
  }

  return target;
}