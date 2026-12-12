import test from 'node:test';
import assert from 'node:assert/strict';
import { mountComponent } from './testUtils/renderComponent.js';
import { danmakuPicker, requestDanmakuSource, finishDanmakuPicker } from './composables/useDanmakuPicker.js';

Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: () => null, setItem() {} } });

const deferred = () => {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
};
const task = (id, state = 'downloading', revision = 1) => ({
  id: `${id}:1`, revision, subject_id: id, ep_sort: 1, name: `作品${id}`, state, progress: 50,
});

test('download revisions reject delayed events and older snapshots without moving active rows', async () => {
  let snapshot = [task(1, 'downloading', 4), task(2, 'downloading', 3)];
  const view = await mountComponent('../views/Downloads.vue', { GetDownloadTasks: async () => snapshot });
  const rows = () => view.find(el => el.props.class === 'space-y-3').children.filter(el => el.type === 'article');
  try {
    const first = rows()[0], second = rows()[1];
    view.events.get('download-task')({ ...task(2, 'completed', 6), progress: 100 }); await view.flush();
    assert.equal(rows()[0], first); assert.equal(rows()[1], second);
    view.events.get('download-task')({ ...task(2, 'downloading', 5), progress: 1 });
    view.events.get('download-task')({ ...task(2, 'failed', 6), error: 'equal revision must not replace' });
    snapshot = [task(2, 'paused', 4), task(1, 'downloading', 5)];
    await view.button('刷新').props.onClick(); await view.flush();
    assert.match(view.text(second), /视频已就绪/); assert.doesNotMatch(view.text(second), /equal revision/);
    assert.equal(rows()[0], first); assert.equal(rows()[1], second);
    view.events.get('download-task')(task(3)); await view.flush();
    assert.equal(rows().length, 3); assert.equal(rows()[0], first); assert.equal(rows()[1], second);
    assert.deepEqual(view.errors, []);
  } finally { view.dispose(); }
});

test('a newer snapshot wins against events received during its request', async () => {
  const snapshot = deferred();
  const view = await mountComponent('../views/Downloads.vue', { GetDownloadTasks: () => snapshot.promise });
  try {
    view.events.get('download-task')(task(1, 'downloading', 7));
    snapshot.resolve([task(1, 'completed', 9)]); await view.flush();
    view.events.get('download-task')(task(1, 'paused', 8)); await view.flush();
    assert.match(view.text(), /视频已就绪/); assert.doesNotMatch(view.text(), /已暂停/);
  } finally { view.dispose(); }
});

test('download reconnect resets revisions rolled back by a backend restart', async () => {
  const stale = deferred(); let calls = 0;
  const view = await mountComponent('../views/Downloads.vue', {
    GetDownloadTasks: () => {
      calls++;
      if (calls === 1) return Promise.resolve([task(1, 'failed', 12), task(2, 'completed', 4)]);
      if (calls === 2) return stale.promise;
      // Revision 12 was only published in memory after a failed disk write.
      // On restart the recovered persisted task can legitimately have revision 11.
      return Promise.resolve([task(1, 'interrupted', 11)]);
    },
  });
  try {
    const oldRead = view.button('刷新').props.onClick();
    view.events.get('connection-restored')(); await view.flush();
    assert.match(view.text(), /已中断，可继续/);
    assert.doesNotMatch(view.text(), /作品2|失败，可重试/);
    view.events.get('download-task')(task(1, 'completed', 12)); await view.flush();
    stale.resolve([task(1, 'failed', 13)]); await oldRead; await view.flush();
    assert.match(view.text(), /视频已就绪/);
    assert.doesNotMatch(view.text(), /失败，可重试/);
  } finally { view.dispose(); }
});

const log = message => ({ time: '12:00:00', level: 'INFO', message });
test('logs merge live arrivals with history, preserve duplicates, and cap rendered entries', async () => {
  const history = deferred();
  const view = await mountComponent('../views/Logs.vue', { GetLogs: () => history.promise });
  try {
    const live = view.events.get('log-message');
    live(log('overlap')); live(log('new arrival')); live(log('new arrival'));
    history.resolve([log('old history'), log('overlap')]); await view.flush();
    assert.equal(view.text().split('overlap').length - 1, 2, 'identical history/live entries have no ID proving they are the same log');
    assert.equal(view.text().split('new arrival').length - 1, 2);
    assert.match(view.text(), /old history/);
    for (let i = 0; i < 1100; i++) live(log(`line-${i}!`));
    await view.flush();
    const container = view.find(el => el.props.onScroll);
    assert.equal(container.children.filter(el => el.type === 'div').length, 1000);
    assert.doesNotMatch(view.text(), /line-99!/); assert.match(view.text(), /line-100!/); assert.match(view.text(), /line-1099!/);
    assert.deepEqual(view.errors, []);
  } finally { view.dispose(); }
  assert.equal(view.events.size, 0);
});

test('logs batch bottom scrolling and preserve a reader position away from the bottom', async () => {
  const view = await mountComponent('../views/Logs.vue', { GetLogs: async () => [log('first')] });
  try {
    const container = view.find(el => el.props.onScroll), live = view.events.get('log-message');
    container.scrollHeight = 2000; container.clientHeight = 500;
    let position = 100, writes = 0;
    Object.defineProperty(container, 'scrollTop', { get: () => position, set: value => { position = value; writes++; } });
    container.props.onScroll(); live(log('while reading')); await view.flush();
    assert.equal(position, 100); assert.equal(writes, 0);
    position = 1490; container.props.onScroll();
    live(log('one')); live(log('two')); live(log('three')); await view.flush();
    assert.equal(position, 2000); assert.equal(writes, 1);
    position = 1490; live(log('queued')); position = 200; container.props.onScroll(); await view.flush();
    assert.equal(position, 200); assert.equal(writes, 1);
  } finally { view.dispose(); }
});

test('clearing logs while history is pending cannot resurrect old entries', async () => {
  const history = deferred();
  const view = await mountComponent('../views/Logs.vue', { GetLogs: () => history.promise });
  try {
    view.events.get('log-message')(log('before clear'));
    view.button('清空日志').props.onClick();
    view.events.get('log-message')(log('after clear'));
    history.resolve([log('old history')]); await view.flush();
    assert.match(view.text(), /after clear/); assert.doesNotMatch(view.text(), /before clear|old history/);
  } finally { view.dispose(); }
});

test('failed log history still displays the bounded live buffer', async () => {
  const history = deferred(), oldError = console.error; console.error = () => {};
  const view = await mountComponent('../views/Logs.vue', { GetLogs: () => history.promise });
  try {
    for (let i = 0; i < 1100; i++) view.events.get('log-message')(log(`buffer-${i}!`));
    history.reject(new Error('offline')); await view.flush();
    assert.doesNotMatch(view.text(), /buffer-99!/); assert.match(view.text(), /buffer-100!/); assert.match(view.text(), /buffer-1099!/);
  } finally { view.dispose(); console.error = oldError; }
});

test('settings fieldset and save stay disabled until a successful config load', async () => {
  const config = deferred(); let saves = 0;
  const view = await mountComponent('../views/Settings.vue', {
    GetAppConfig: () => config.promise, GetBlockedAccounts: async () => ({}), GetBilibiliLoginStatus: async () => ({ logged_in: false }),
    SaveAppConfig: async () => { saves++; return 'Success'; },
  });
  try {
    assert.equal(view.find(el => el.type === 'fieldset').props.disabled, true);
    assert.equal(view.button('保存配置').props.disabled, true);
    await view.button('保存配置').props.onClick(); assert.equal(saves, 0);
    config.resolve({ global_settings: { pikpak_users: ['saved'] }, local_storage: {}, danmaku: {}, player: {} }); await view.flush();
    assert.equal(view.find(el => el.type === 'fieldset').props.disabled, false);
    assert.equal(view.button('保存配置').props.disabled, false);
    assert.match(view.text(), /B 站弹幕请求直接连接/);
    assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
  } finally { view.dispose(); }
});

const subject = (id, name = `list-${id}`) => ({ id, subject_id: id, name, images: {}, rating: {}, added_at: '2026-01-01 00:00:00' });
const calendar = items => [{ weekday: { id: 1, cn: '星期一' }, items }];
function openCard(view, name) {
  let card = view.find(el => (el.type === 'h3' || el.type === 'div') && el.props.title === name);
  if (!card) card = view.find(el => el.type === 'h3' && view.text(el) === name);
  assert.ok(card, `missing card ${name}`);
  while (!card.props.onClick) card = card.parent;
  return card.props.onClick();
}
const homeApi = { GetContinueWatching: async () => [], GetFollowAirings: async () => ({}) };

for (const page of ['Home', 'Discovery']) {
  test(`${page} list refresh ignores older responses and resynchronizes after reconnect`, async () => {
    const first = deferred(), latest = deferred(); let calls = 0;
    const api = page === 'Home'
      ? { ...homeApi, GetLocalFollowsChecked: () => [first, latest][calls++].promise }
      : { GetBangumiCalendar: () => [first, latest][calls++].promise, GetLocalFollowsChecked: async () => [] };
    const view = await mountComponent(`../views/${page}.vue`, api);
    try {
      view.events.get('connection-restored')();
      latest.resolve(page === 'Home' ? [subject(2)] : calendar([subject(2)])); await view.flush();
      first.resolve(page === 'Home' ? [subject(1)] : calendar([subject(1)])); await view.flush();
      assert.match(view.text(), /list-2/); assert.doesNotMatch(view.text(), /list-1/);
      assert.equal(calls, 2); assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
    } finally { view.dispose(); }
    assert.equal(view.events.size, 0);
  });

  test(`${page} detail close header is present while loading, on error, and after success`, async () => {
    const load = deferred(); let first = true;
    const api = {
      ...homeApi, GetLocalFollowsChecked: async () => [subject(1)], GetBangumiCalendar: async () => calendar([subject(1)]),
      GetAnimeDetail: () => first ? load.promise : Promise.resolve({ subject: subject(1), episodes: [] }),
    };
    const view = await mountComponent(`../views/${page}.vue`, api);
    try {
      const opening = openCard(view, 'list-1'); await view.flush();
      const close = () => view.find(el => el.props['aria-label'] === '关闭详情');
      assert.equal(close().parent.type, 'header'); assert.match(view.text(), /正在获取详细信息/);
      load.reject(new Error('detail failed')); await opening; await view.flush();
      assert.equal(close().parent.type, 'header'); assert.match(view.text(), /detail failed/);
      view.windowEvents.get('keydown')({ key: 'Escape', preventDefault() {} }); await view.flush(); assert.equal(close(), undefined);
      first = false; await openCard(view, 'list-1'); await view.flush(); assert.equal(close().parent.type, 'header');
      close().props.onClick(); await view.flush(); assert.equal(close(), undefined);
      assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
    } finally { view.dispose(); }
    assert.equal(view.windowEvents.size, 0);
  });
}

test('discovery follow card and detail share the same in-flight subject guard', async () => {
  const mutation = deferred(); let calls = 0, followed = false;
  const view = await mountComponent('../views/Discovery.vue', {
    GetBangumiCalendar: async () => calendar([subject(1)]), GetLocalFollowsChecked: async () => followed ? [subject(1)] : [],
    GetAnimeDetail: async () => ({ subject: subject(1), is_followed: false, episodes: [] }),
    FollowLocal: () => { calls++; return mutation.promise; },
  });
  try {
    await openCard(view, 'list-1'); await view.flush();
    const follow = view.button('追番').props.onClick({ stopPropagation() {} }); await view.flush();
    // 卡片按钮与详情按钮文案都是「追番」（图标是 SVG，不算文本）；详情弹窗在卡片之后，取最后一个即详情按钮
    const labeled = (label) => { const out = []; const walk = (el) => { if (el.type === 'button' && view.text(el).trim() === label) out.push(el); el.children.forEach(walk); }; walk(view.root); return out; };
    const detailFollow = () => labeled('追番').at(-1);
    assert.equal(detailFollow().props.disabled, true);
    await detailFollow().props.onClick(); assert.equal(calls, 1);
    followed = true; mutation.resolve('Success'); await follow; await view.flush();
    assert.ok(view.button('取消追番（保留记录）')); assert.ok(view.button('已追番'));
    assert.deepEqual(view.errors, []);
  } finally { view.dispose(); }
});

test('Home finished filter stays usable when localStorage access throws and covers load lazily', async () => {
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, get() { throw new Error('denied'); } });
  const view = await mountComponent('../views/Home.vue', {
    ...homeApi, GetLocalFollowsChecked: async () => [subject(1)],
    GetFollowAirings: async () => ({ 1: { release_status: 'FINISHED' } }),
  });
  try {
    const image = view.find(el => el.type === 'img');
    assert.equal(image.props.loading, 'lazy'); assert.equal(image.props.decoding, 'async');
    view.button('隐藏完结 (1)').props.onClick(); await view.flush();
    assert.match(view.text(), /完结的番剧已隐藏/);
    view.button('显示完结 (1)').props.onClick(); await view.flush(); assert.match(view.text(), /list-1/);
    assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
  } finally { view.dispose(); Object.defineProperty(globalThis, 'localStorage', original); }
});

test('Home reminder timer skips storage serialization until the broadcast state changes', async t => {
  const timers = new Map(), writes = [], original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  t.mock.method(globalThis, 'setInterval', (callback, delay) => { timers.set(delay, callback); return 0; });
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { getItem: () => null, setItem: (key, value) => writes.push([key, value]) },
  });
  const now = Date.now(), airing = (now + 60000) / 1000;
  const view = await mountComponent('../views/Home.vue', {
    ...homeApi, GetLocalFollowsChecked: async () => [subject(1)],
    GetFollowAirings: async () => ({ 1: { next_episode: 2, next_airing_at: airing } }),
  });
  try {
    const initial = writes.length;
    assert.ok(initial > 0);
    for (let i = 0; i < 10; i++) timers.get(30000)();
    assert.equal(writes.length, initial);
    t.mock.method(Date, 'now', () => now + 60000);
    timers.get(30000)(); await view.flush();
    assert.equal(writes.length, initial + 1);
    assert.match(view.text(), /NEW/);
    timers.get(30000)(); assert.equal(writes.length, initial + 1);
  } finally { view.dispose(); Object.defineProperty(globalThis, 'localStorage', original); }
});

test('Home rejects a stale airing response after a newer list refresh', async () => {
  const first = deferred(); let calls = 0;
  const view = await mountComponent('../views/Home.vue', {
    ...homeApi, GetLocalFollowsChecked: async () => [subject(1)],
    GetFollowAirings: () => calls++ ? Promise.resolve({ 1: { release_status: 'FINISHED' } }) : first.promise,
  });
  try {
    view.events.get('connection-restored')(); await view.flush();
    first.resolve({ 1: { release_status: 'AIRING' } }); await view.flush();
    assert.ok(view.button('隐藏完结 (1)'));
    assert.deepEqual(view.errors, []);
  } finally { view.dispose(); }
});

test('a cancelled danmaku save cannot refresh its old episode or finish a newer picker', async () => {
  const save = deferred(), controller = new AbortController(); let refreshes = 0;
  const view = await mountComponent('../components/DanmakuPicker.vue', {
    GetEpisodeDanmakuSource: async () => ({ names: ['作品'], choice: { kind: 'skip' } }),
    SearchBilibiliDanmaku: async () => [], SaveEpisodeDanmakuSource: () => save.promise,
    RefreshEpisodeDanmaku: async () => { refreshes++; return 'Started'; },
  });
  try {
    const first = requestDanmakuSource(1, 1, true, [], { signal: controller.signal }); await view.flush();
    const saving = view.button('自动匹配').props.onClick();
    controller.abort(); assert.equal(await first, null);
    const second = requestDanmakuSource(2, 2); await view.flush();
    save.resolve('Success'); await saving; await view.flush();
    assert.equal(refreshes, 0); assert.equal(danmakuPicker.value.subjectID, 2);
    finishDanmakuPicker(null); await second;
    assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
  } finally { view.dispose(); }
});
