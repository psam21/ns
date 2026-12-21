import { on, once } from 'node:events';
import { expect, test } from '@playwright/test';
import { finalizeEvent, generateSecretKey, getPublicKey } from 'nostr-tools';
import { wrapEvent } from 'nostr-tools/nip59';

const rootKind = process.env.NS_TEST_TLDR === '1' ? 2104 : 1;
const sockets = new Set();
test.afterEach(() => {
  for (const socket of sockets) socket.close();
  sockets.clear();
});

async function connect() {
  const url = new URL(process.env.NS_TEST_RELAY_URL ?? 'about:blank');
  if (url.protocol !== 'wss:' || url.hostname !== '127.0.0.1' || !url.port ||
      url.username || url.password || url.search || url.hash) {
    throw new Error('NS_TEST_RELAY_URL must point to a disposable wss://127.0.0.1:<port>/ relay');
  }
  const socket = new WebSocket(url);
  sockets.add(socket);
  // Buffer frames from connection time so a fast EVENT cannot beat its listener.
  const frames = on(socket, 'message', { close: ['close', 'error'] });
  await once(socket, 'open', { signal: AbortSignal.timeout(3000) });
  return {
    send: (...frame) => socket.send(JSON.stringify(frame)),
    async close() {
      const closed = once(socket, 'close', { signal: AbortSignal.timeout(3000) });
      socket.close();
      await closed;
      sockets.delete(socket);
    },
    async receive(type, id) {
      let timer;
      const deadline = new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error(`No ${type} for ${id} in 3s`)), 3000);
      });
      try {
        for (;;) {
          const { value, done } = await Promise.race([frames.next(), deadline]);
          if (done) throw new Error(`Connection lost waiting for ${type}`);
          const frame = JSON.parse(value[0].data);
          if (frame[0] === 'AUTH' && type !== 'AUTH') continue;
          if (type === 'AUTH') {
            expect(frame).toEqual(['AUTH', expect.any(String)]);
            return frame;
          }
          expect(frame.slice(0, 2), JSON.stringify(frame)).toEqual([type, id]);
          return frame;
        }
      } finally {
        clearTimeout(timer);
      }
    },
  };
}

function sign(kind, content, tags = [], key = generateSecretKey()) {
  const event = finalizeEvent({
    kind, content, tags, created_at: Math.floor(Date.now() / 1000),
  }, key);
  return JSON.parse(JSON.stringify(event));
}

async function publish(socket, event) {
  socket.send('EVENT', event);
  const ack = await socket.receive('OK', event.id);
  expect(ack, ack[3]).toEqual(['OK', event.id, true, expect.any(String)]);
}

test(`a second socket publishes a direct reply to kind ${rootKind} after EOSE`, async () => {
  const writer = await connect();
  const parent = sign(rootKind, 'A new thread');
  await publish(writer, parent);
  const reply = sign(1111, 'A direct reply', [
    ['E', parent.id, '', parent.pubkey], ['K', String(parent.kind)], ['P', parent.pubkey],
    ['e', parent.id, '', parent.pubkey], ['k', String(parent.kind)], ['p', parent.pubkey],
  ]);

  const reader = await connect();
  reader.send('REQ', 'reply', { ids: [reply.id], kinds: [1111] });
  await reader.receive('EOSE', 'reply');
  // No second REQ or readback. Both frames must arrive within the same 3s.
  const [frame] = await Promise.all([reader.receive('EVENT', 'reply'), publish(writer, reply)]);
  expect(frame).toEqual(['EVENT', 'reply', reply]);
});

test('a fresh connection can recover an event published while disconnected', async () => {
  const event = sign(rootKind, 'While offline');
  const filter = { ids: [event.id], kinds: [rootKind] };
  const before = await connect();
  before.send('REQ', 'offline', filter);
  await before.receive('EOSE', 'offline');
  await before.close();

  const writer = await connect();
  // On the general relay, OK acknowledges enqueue. Observe the broadcast
  // on the writer before reconnecting so the stored query cannot race it.
  writer.send('REQ', 'witness', filter);
  await writer.receive('EOSE', 'witness');
  await publish(writer, event);
  await writer.receive('EVENT', 'witness');
  const after = await connect();
  after.send('REQ', 'catch-up', filter);
  expect(await after.receive('EVENT', 'catch-up')).toEqual(['EVENT', 'catch-up', event]);
  await after.receive('EOSE', 'catch-up');
});

test('a gift wrap reaches its authenticated recipient and stays out of a broad subscription', async () => {
  const key = generateSecretKey();
  const recipient = getPublicKey(key);
  const wrapped = wrapEvent({
    kind: 14, content: 'Only the recipient should see this', tags: [['p', recipient]],
  }, generateSecretKey(), recipient);
  const marker = sign(1, 'Public marker');
  const listener = await connect();
  const [, challenge] = await listener.receive('AUTH');
  const auth = finalizeEvent({
    kind: 22242, created_at: Math.floor(Date.now() / 1000), content: '',
    tags: [['relay', process.env.NS_TEST_RELAY_URL], ['challenge', challenge]],
  }, key);
  listener.send('AUTH', auth);
  expect((await listener.receive('OK', auth.id))[2]).toBe(true);
  listener.send('REQ', 'inbox', { kinds: [1059], ids: [wrapped.id] });
  await listener.receive('EOSE', 'inbox');

  const publicReader = await connect();
  const filter = { ids: [wrapped.id, marker.id] };
  publicReader.send('REQ', 'broad', filter);
  await publicReader.receive('EOSE', 'broad');
  const writer = await connect();
  await publish(writer, wrapped);
  expect((await listener.receive('EVENT', 'inbox'))[2].id).toBe(wrapped.id);
  // Wait for a later public event to prove the unauthorized stream is live.
  await publish(writer, marker);
  expect((await publicReader.receive('EVENT', 'broad'))[2].id).toBe(marker.id);
  publicReader.send('REQ', 'broad', filter);
  expect((await publicReader.receive('EVENT', 'broad'))[2].id).toBe(marker.id);
  await publicReader.receive('EOSE', 'broad');
});

test('replacing and closing the last REQ allow a new live-only subscription', async () => {
  const writer = await connect();
  const reader = await connect();
  const first = sign(1, 'Initial filter');
  const second = sign(1, 'Replacement filter');
  const last = sign(1, 'New registration');
  for (const event of [first, second]) {
    reader.send('REQ', 'same', { ids: [event.id], limit: 0 });
    await reader.receive('EOSE', 'same');
  }
  // The writer observes storage of the old match before sending the new one.
  writer.send('REQ', 'witness', { ids: [first.id] });
  await writer.receive('EOSE', 'witness');
  await publish(writer, first);
  await writer.receive('EVENT', 'witness');
  await publish(writer, second);
  expect(await reader.receive('EVENT', 'same')).toEqual(['EVENT', 'same', second]);
  reader.send('CLOSE', 'same');
  await reader.receive('CLOSED', 'same');
  reader.send('REQ', 'again', { ids: [second.id, last.id], limit: 0 });
  await reader.receive('EOSE', 'again');
  await publish(writer, last);
  expect(await reader.receive('EVENT', 'again')).toEqual(['EVENT', 'again', last]);
});

if (rootKind === 2104) {
  test('retries acknowledge the same thought and deletion without duplicating notifications', async () => {
    const author = generateSecretKey();
    const thought = sign(2104, 'A thought to delete', [], author);
    const tags = [['e', thought.id], ['k', '2104']];
    const deletion = sign(5, '', tags, author);
    const marker = sign(2104, 'End of sequence');
    const writer = await connect();
    const reader = await connect();
    reader.send('REQ', 'changes', { ids: [thought.id, deletion.id, marker.id], limit: 0 });
    await reader.receive('EOSE', 'changes');

    await publish(writer, thought);
    expect(await reader.receive('EVENT', 'changes')).toEqual(['EVENT', 'changes', thought]);
    await publish(writer, thought);
    const stranger = sign(5, '', tags);
    writer.send('EVENT', stranger);
    expect((await writer.receive('OK', stranger.id))[2]).toBe(false);

    await publish(writer, deletion);
    expect(await reader.receive('EVENT', 'changes')).toEqual(['EVENT', 'changes', deletion]);
    await publish(writer, deletion);
    await publish(writer, marker);
    expect(await reader.receive('EVENT', 'changes')).toEqual(['EVENT', 'changes', marker]);

    const reconnect = await connect();
    reconnect.send('EVENT', thought);
    expect(await reconnect.receive('OK', thought.id)).toEqual([
      'OK', thought.id, false, expect.stringMatching(/^blocked:/),
    ]);
    reconnect.send('REQ', 'removed', { ids: [thought.id] });
    await reconnect.receive('EOSE', 'removed');
  });
}
