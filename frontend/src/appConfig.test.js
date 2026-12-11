import test from 'node:test';
import assert from 'node:assert/strict';
import { createRenderer } from 'vue';
import { useAppConfig } from './composables/useAppConfig.js';

const deferred = () => { let resolve, reject; const promise = new Promise((yes, no) => { resolve = yes; reject = no; }); return { promise, resolve, reject }; };
const config = (cookie = 'old', revision = 1) => ({
  global_settings: { pikpak_users: ['user'], proxy: 'saved' },
  danmaku: { enabled: true, bilibili_cookie: cookie, bilibili_cookie_base: 'digest-' + cookie, bilibili_cookie_revision: revision },
});
function setup(api) {
  globalThis.window = { go: { main: { App: api } } };
  const renderer = createRenderer({ createComment: () => ({}), insert() {}, remove() {}, parentNode() {}, nextSibling() {} });
  let state;
  const app = renderer.createApp({ setup() { state = useAppConfig(); return () => null; } });
  app.mount({});
  return { state, dispose: () => app.unmount() };
}

test('settings cannot save defaults during loading or after a failed load; retry unlocks saving', async () => {
  const load = deferred(), submitted = []; let fail = true;
  const { state, dispose } = setup({
    GetAppConfig: () => fail ? load.promise : Promise.resolve(config()),
    SaveAppConfig: async json => { submitted.push(JSON.parse(json)); return 'Success'; },
  });
  try {
    await state.saveConfig();
    const loading = state.loadConfig(); await state.saveConfig();
    assert.equal(state.loading.value, true); assert.equal(state.loaded.value, false);
    load.reject(new Error('broken')); await loading; await state.saveConfig();
    assert.match(state.loadError.value, /broken/); assert.deepEqual(submitted, []);
    fail = false; await state.loadConfig(); await state.saveConfig();
    assert.equal(state.loaded.value, true); assert.equal(submitted[0].global_settings.proxy, 'saved');
  } finally { dispose(); }
});

test('settings load generation rejects old successes and old errors', async () => {
  const first = deferred(), second = deferred(), third = deferred(); let calls = 0;
  const { state, dispose } = setup({ GetAppConfig: () => [first, second, third][calls++].promise });
  try {
    const a = state.loadConfig(), b = state.loadConfig();
    second.resolve(config('latest', 2)); await b;
    first.reject(new Error('late')); await a;
    assert.equal(state.config.value.danmaku.bilibili_cookie, 'latest'); assert.equal(state.loadError.value, '');
    const c = state.loadConfig(); dispose(); third.resolve(config('unmounted', 3)); await c;
    assert.equal(state.config.value.danmaku.bilibili_cookie, 'latest');
  } finally { dispose(); }
});

test('saving snapshots the submitted form and refreshes only unchanged cookie protection fields', async () => {
  const save = deferred(), submitted = []; let latest = config();
  const { state, dispose } = setup({
    GetAppConfig: async () => structuredClone(latest),
    SaveAppConfig: json => { submitted.push(JSON.parse(json)); return save.promise; },
  });
  try {
    await state.loadConfig();
    state.config.value.global_settings.proxy = 'submitted';
    const saving = state.saveConfig(); await state.saveConfig();
    state.config.value.global_settings.proxy = 'next edit';
    latest = config('login-during-save', 2);
    save.resolve('Success'); await saving;
    assert.equal(submitted.length, 1);
    assert.equal(submitted[0].global_settings.proxy, 'submitted');
    assert.equal(submitted[0].danmaku.bilibili_cookie_base, 'digest-old');
    assert.equal(state.config.value.global_settings.proxy, 'next edit');
    assert.deepEqual(state.config.value.danmaku, latest.danmaku);
    assert.equal(state.saving.value, false);
  } finally { dispose(); }
});

test('a manual cookie edit made during save or session refresh is preserved', async () => {
  const save = deferred(), refresh = deferred(); let calls = 0;
  const { state, dispose } = setup({
    GetAppConfig: () => calls++ ? refresh.promise : Promise.resolve(config()),
    SaveAppConfig: () => save.promise,
  });
  try {
    await state.loadConfig(); const saving = state.saveConfig();
    state.config.value.danmaku.bilibili_cookie = 'new manual cookie';
    save.resolve('Success'); refresh.resolve(config('server cookie', 2)); await saving;
    assert.equal(state.config.value.danmaku.bilibili_cookie, 'new manual cookie');
    assert.equal(state.config.value.danmaku.bilibili_cookie_base, 'digest-old');
  } finally { dispose(); }
});

test('session refresh copies digest and revision without replacing other settings', async () => {
  let latest = config();
  const { state, dispose } = setup({ GetAppConfig: async () => structuredClone(latest) });
  try {
    await state.loadConfig(); state.config.value.global_settings.proxy = 'unsaved';
    latest = config('new login', 4); await state.updateBilibiliSession();
    assert.deepEqual(state.config.value.danmaku, latest.danmaku);
    assert.equal(state.config.value.global_settings.proxy, 'unsaved');
  } finally { dispose(); }
});

test('a failed post-save cookie refresh cannot replay an old manual edit over a later login', async () => {
  for (const editAgain of [false, true]) {
    let latest = config(), failRefresh = false;
    const submitted = [];
    const { state, dispose } = setup({
      GetAppConfig: async () => {
        if (failRefresh) throw new Error('offline');
        return structuredClone(latest);
      },
      SaveAppConfig: async json => {
        const form = JSON.parse(json);
        submitted.push(form);
        if (form.danmaku.bilibili_cookie_base !== 'digest-' + form.danmaku.bilibili_cookie) {
          latest = config(form.danmaku.bilibili_cookie, latest.danmaku.bilibili_cookie_revision + 1);
        }
        return 'Success';
      },
    });
    try {
      await state.loadConfig();
      state.config.value.danmaku.bilibili_cookie = 'manual';
      failRefresh = true;
      await assert.rejects(state.saveConfig(), /已保存/);
      assert.equal(latest.danmaku.bilibili_cookie, 'manual');
      latest = config('later login', 3);
      failRefresh = false;
      if (editAgain) state.config.value.danmaku.bilibili_cookie = 'another manual edit';
      state.config.value.global_settings.proxy = 'new proxy';
      assert.equal(await state.saveConfig(), 'Success');
      assert.equal(submitted.length, 2);
      assert.equal(latest.danmaku.bilibili_cookie, editAgain ? 'another manual edit' : 'later login');
      assert.equal(submitted[1].global_settings.proxy, 'new proxy');
    } finally { dispose(); }
  }
});

test('a superseded cookie refresh remains pending if the newer session read fails', async () => {
  const savedRead = deferred(), sessionRead = deferred();
  let latest = config(), reads = 0;
  const submitted = [];
  const { state, dispose } = setup({
    GetAppConfig: () => {
      reads++;
      if (reads === 2) return savedRead.promise;
      if (reads === 3) return sessionRead.promise;
      return Promise.resolve(structuredClone(latest));
    },
    SaveAppConfig: async json => { submitted.push(JSON.parse(json)); return 'Success'; },
  });
  try {
    await state.loadConfig();
    state.config.value.danmaku.bilibili_cookie = 'manual';
    const saving = state.saveConfig(); await new Promise(setImmediate);
    const refreshing = state.updateBilibiliSession();
    savedRead.resolve(config('manual', 2)); await saving;
    sessionRead.reject(new Error('offline')); await assert.rejects(refreshing, /offline/);
    latest = config('later login', 3);
    await state.saveConfig();
    assert.equal(submitted[1].danmaku.bilibili_cookie, 'later login');
    assert.equal(submitted[1].danmaku.bilibili_cookie_base, 'digest-later login');
  } finally { dispose(); }
});
