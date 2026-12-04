const memory = new Map();
const pendingWrites = new Set();

export function readStorage(key, fallback = null) {
  if (pendingWrites.has(key)) return memory.get(key) ?? fallback;
  try {
    const value = localStorage.getItem(key);
    if (value === null) memory.delete(key); else memory.set(key, value);
    return value ?? fallback;
  } catch { return memory.get(key) ?? fallback; }
}

export function writeStorage(key, value) {
  memory.set(key, value);
  try { localStorage.setItem(key, value); pendingWrites.delete(key); }
  catch { pendingWrites.add(key); }
}

export function readStoredMap(key) {
  try {
    const value = JSON.parse(readStorage(key, '{}'));
    return value && typeof value === 'object' && !Array.isArray(value) ? value : {};
  } catch { return {}; }
}
