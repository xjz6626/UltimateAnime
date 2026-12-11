import test from 'node:test';
import assert from 'node:assert/strict';
import { readStorage, writeStorage, readStoredMap } from './utils/storage.js';

test('storage read and write failures retain session values and safe defaults', () => {
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, get() { throw new Error('denied'); } });
  try {
    assert.equal(readStorage('unavailable', 'fallback'), 'fallback');
    writeStorage('finished-test', 'true'); assert.equal(readStorage('finished-test'), 'true');
    writeStorage('finished-test', 'false'); assert.equal(readStorage('finished-test'), 'false');
    writeStorage('map-test', '{"1":{"seenKey":"read"}}'); assert.deepEqual(readStoredMap('map-test'), { 1: { seenKey: 'read' } });
    writeStorage('invalid-test', 'bad json'); assert.deepEqual(readStoredMap('invalid-test'), {});
  } finally {
    if (original) Object.defineProperty(globalThis, 'localStorage', original); else delete globalThis.localStorage;
  }
});

test('a storage write failure preserves a value read successfully earlier', () => {
  globalThis.localStorage = { getItem: () => 'true', setItem() { throw new Error('full'); } };
  try {
    assert.equal(readStorage('saved-toggle'), 'true'); writeStorage('saved-toggle', 'false');
    assert.equal(readStorage('saved-toggle'), 'false', 'a failed write must not revert to the old stored value');
    localStorage.getItem = () => { throw new Error('denied'); }; assert.equal(readStorage('saved-toggle'), 'false');
  } finally { delete globalThis.localStorage; }
});
