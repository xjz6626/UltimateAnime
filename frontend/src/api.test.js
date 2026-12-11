import test from 'node:test';
import assert from 'node:assert/strict';
import { StreamEpisodeMagnets, EventsOn, GetDownloadTasks, isEventStreamConnected } from './api.js';

class FakeEventSource extends EventTarget {
  static OPEN = 1;
  static latest;
  readyState = 0;
  constructor() { super(); FakeEventSource.latest = this; }
  open() { this.readyState = 1; this.dispatchEvent(new Event('open')); }
  drop() { this.readyState = 0; this.dispatchEvent(new Event('error')); }
  receive(data) { this.onmessage({ data: JSON.stringify({ name: 'magnet-search-results', data }) }); }
  receiveRaw(data) { this.onmessage({ data }); }
  send(type, data) { this.dispatchEvent(Object.assign(new Event(type), { data })); }
  close() { this.readyState = 2; }
}

const useWeb = () => {
  globalThis.window = { __ULTIMATEANIME_WEB__: true };
  globalThis.EventSource = FakeEventSource;
};

const silenceConsoleError = () => {
  const original = console.error;
  const logged = [];
  console.error = (...args) => logged.push(args);
  return { logged, restore: () => { console.error = original; } };
};

test('web search displays partial results before RPC completes and ignores other requests', async () => {
  useWeb();
  let finish;
  let requestID;
  globalThis.fetch = async (_url, options) => {
    const request = JSON.parse(options.body);
    requestID = request.args[3];
    return new Promise((resolve) => {
      finish = (items) => resolve({ ok: true, json: async () => ({ result: items }) });
    });
  };
  const updates = [];
  const pending = StreamEpisodeMagnets(42, 1, '', (items) => updates.push(items));
  const events = FakeEventSource.latest;
  assert.equal(requestID, undefined, 'RPC must wait until SSE subscribes');
  events.open();
  await new Promise(setImmediate);
  const first = [{ magnet: 'magnet:first' }];
  events.receive({ request_id: 'another-browser', items: [{ magnet: 'wrong' }] });
  events.receive({ request_id: requestID, items: first });
  assert.deepEqual(updates, [first]);
  const final = [...first, { magnet: 'magnet:second' }];
  finish(final);
  assert.deepEqual(await pending, final);
  assert.deepEqual(updates, [first, final]);
  assert.equal(events.readyState, 2, 'search listener was not released');
});

test('canceling desktop search ignores late events and results', async () => {
  let handler;
  let finish;
  let requestID;
  let cancellations = 0;
  let unsubscribed = false;
  globalThis.window = {
    __ULTIMATEANIME_WEB__: false,
    runtime: { EventsOn: (_name, callback) => { handler = callback; return () => { unsubscribed = true; }; } },
    go: { main: { App: {
      SearchEpisodeMagnetListStream: (_id, _episode, _keywords, id) => {
        requestID = id;
        return new Promise((resolve) => { finish = resolve; });
      },
      CancelEpisodeMagnetSearch: (id) => { assert.equal(id, requestID); cancellations++; },
    } } },
  };
  const updates = [];
  const controller = new AbortController();
  const pending = StreamEpisodeMagnets(42, 1, '', (items) => updates.push(items), controller.signal);
  await new Promise(setImmediate);
  controller.abort();
  handler({ request_id: requestID, items: [{ magnet: 'late' }] });
  finish([{ magnet: 'late' }]);
  await pending;
  assert.deepEqual(updates, []);
  assert.ok(cancellations > 0);
  assert.ok(unsubscribed);
  assert.equal(isEventStreamConnected(), true, 'desktop events are always connected');
});

test('canceling web search aborts HTTP and releases its event subscription', async () => {
  useWeb();
  let requestSignal;
  globalThis.fetch = async (_url, options) => {
    if (JSON.parse(options.body).method === 'CancelEpisodeMagnetSearch') {
      return { ok: true, json: async () => ({ result: null }) };
    }
    requestSignal = options.signal;
    return new Promise((_resolve, reject) => {
      requestSignal.addEventListener('abort', () => reject(new DOMException('Canceled', 'AbortError')), { once: true });
    });
  };
  const controller = new AbortController();
  const pending = StreamEpisodeMagnets(42, 1, '', () => assert.fail('canceled results were displayed'), controller.signal);
  const events = FakeEventSource.latest;
  events.open();
  await new Promise(setImmediate);
  controller.abort();
  await assert.rejects(pending, { name: 'AbortError' });
  assert.equal(requestSignal.aborted, true);
  assert.equal(events.readyState, 2);
});

test('first SSE open does not emit connection-restored; only a reconnect does', async () => {
  useWeb();
  let snapshots = 0;
  globalThis.fetch = async (_url, options) => {
    assert.equal(JSON.parse(options.body).method, 'GetDownloadTasks'); snapshots++;
    return { ok: true, json: async () => ({ result: [{ id: '42:1', state: 'downloading' }] }) };
  };
  const stop = EventsOn('connection-restored', () => GetDownloadTasks());
  const events = FakeEventSource.latest;
  events.open(); await new Promise(setImmediate);
  assert.equal(snapshots, 0, 'initial open must not trigger a duplicate refresh');
  events.drop();
  events.open(); await new Promise(setImmediate);
  assert.equal(snapshots, 1);
  events.drop();
  events.open(); await new Promise(setImmediate);
  assert.equal(snapshots, 2);
  stop();
  assert.equal(events.readyState, 2);
});

test('malformed SSE messages and throwing listeners do not affect other listeners', () => {
  useWeb();
  const quiet = silenceConsoleError();
  try {
    const received = [];
    const restored = [];
    const stops = [
      EventsOn('log-message', () => { throw new Error('boom'); }),
      EventsOn('log-message', (data) => received.push(data)),
      EventsOn('connection-restored', () => { throw new Error('boom'); }),
      EventsOn('connection-restored', () => restored.push(true)),
    ];
    const events = FakeEventSource.latest;
    events.open();
    assert.doesNotThrow(() => events.receiveRaw('{not json'));
    assert.doesNotThrow(() => events.receiveRaw(JSON.stringify({ name: 'log-message', data: 'hello' })));
    events.receiveRaw(JSON.stringify({ name: 'log-message', data: 'world' }));
    assert.deepEqual(received, ['hello', 'world']);
    events.drop();
    events.open();
    assert.deepEqual(restored, [true]);
    assert.ok(quiet.logged.length >= 4, 'parse and listener failures should be logged');
    stops.forEach((stop) => stop());
    assert.equal(events.readyState, 2);
  } finally {
    quiet.restore();
  }
});

test('resync events are forwarded and SSE connection state is exposed', () => {
  useWeb();
  assert.equal(isEventStreamConnected(), false, 'no stream before anyone subscribes');
  const resyncs = [];
  const stop = EventsOn('resync', (data) => resyncs.push(data));
  const events = FakeEventSource.latest;
  assert.equal(isEventStreamConnected(), false, 'stream is still connecting');
  events.open();
  assert.equal(isEventStreamConnected(), true);
  events.send('resync', JSON.stringify({ reason: 'overflow' }));
  events.send('resync', '');
  events.receiveRaw(JSON.stringify({ name: 'resync', data: { reason: 'message' } }));
  assert.deepEqual(resyncs, [{ reason: 'overflow' }, undefined, { reason: 'message' }]);
  events.drop();
  assert.equal(isEventStreamConnected(), false);
  events.open();
  assert.equal(isEventStreamConnected(), true);
  stop();
  assert.equal(events.readyState, 2);
  assert.equal(isEventStreamConnected(), false);
});
