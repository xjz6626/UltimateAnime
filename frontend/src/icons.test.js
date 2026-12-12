import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { ICONS } from './components/icons.js';

// 所有 <UaIcon name="..."> 引用的图标都必须存在于 icons.js，避免出现空白图标。
test('every static UaIcon name exists in the icon set', () => {
  const dirs = ['.', 'views', 'components'];
  const missing = [];
  for (const dir of dirs) {
    const base = new URL(`./${dir}/`, import.meta.url);
    for (const file of readdirSync(base).filter((f) => f.endsWith('.vue'))) {
      const src = readFileSync(new URL(file, base), 'utf8');
      for (const m of src.matchAll(/<UaIcon\b[^>]*?\sname="([^"]+)"/g)) {
        if (!ICONS[m[1]]) missing.push(`${dir}/${file}: ${m[1]}`);
      }
    }
  }
  assert.deepEqual(missing, []);
});

test('icon bodies are non-empty static SVG markup', () => {
  for (const [name, body] of Object.entries(ICONS)) {
    assert.match(body, /^<(path|circle|rect)\b/, name);
    assert.doesNotMatch(body, /<script|on\w+=/i, name);
  }
});
