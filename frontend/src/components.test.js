import test from 'node:test';
import assert from 'node:assert/strict';
import { requestDanmakuSource } from './composables/useDanmakuPicker.js';
import { mountComponent } from './testUtils/renderComponent.js';

const deferred = () => { let resolve; const promise = new Promise(yes => { resolve = yes; }); return { promise, resolve }; };
const task = (id, state = 'downloading', revision = 1) => ({ id: `${id}:1`, revision, subject_id: id, ep_sort: 1, name: `作品${id}`, state, progress: 50, updated_at: '2026-10-22T10:00:00Z' });

test('download events during initial snapshot preserve both history and the freshest progress', async () => {
  const snapshot = deferred();
  const view = await mountComponent('../views/Downloads.vue', { GetDownloadTasks: () => snapshot.promise });
  try {
    view.events.get('download-task')({ ...task(1, 'downloading', 2), progress: 75, bytes_per_second: 1572864 });
    snapshot.resolve([task(1), { ...task(2, 'completed'), danmaku_state: 'ready', danmaku_count: 321 }]); await view.flush();
    assert.match(view.text(), /作品2/, 'initial task history disappeared behind a progress event');
    assert.match(view.text(), /1.5 MiB\/s/);
    assert.match(view.text(), /已下载 321 条/);
    assert.match(view.text(), /75.0%/, 'snapshot overwrote newer progress');
    assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
  } finally { view.dispose(); }
});

test('download buttons await stopping state and keep action errors through refresh', async () => {
  let current = task(1); const pause = deferred(); const calls = [];
  const view = await mountComponent('../views/Downloads.vue', {
    GetDownloadTasks: async () => [current],
    PauseDownload: id => { calls.push(id); return pause.promise; },
    CancelDownload: async () => 'Error: 缓存无法删除',
  });
  try {
    const pausing = view.button('暂停').props.onClick(); await view.flush();
    assert.equal(view.button('暂停').props.disabled, true);
    current = task(1, 'pausing', 2); view.events.get('download-task')(current);
    pause.resolve('Success'); await pausing; await view.flush();
    assert.equal(view.button('重试 / 继续'), undefined);
    current = task(1, 'paused', 3); view.events.get('download-task')(current); await view.flush();
    assert.ok(view.button('重试 / 继续'));
    await view.button('取消并清理缓存').props.onClick(); await view.flush();
    await view.button('刷新').props.onClick(); await view.flush();
    assert.match(view.text(), /缓存无法删除/); assert.deepEqual(calls, ['1:1']);
    assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
  } finally { view.dispose(); }
  assert.equal(view.events.size, 0);
});

test('snapshot failure is not presented as an empty download history', async () => {
  const view = await mountComponent('../views/Downloads.vue', { GetDownloadTasks: async () => { throw new Error('记录损坏'); } });
  try {
    assert.match(view.text(), /记录损坏/);
    assert.doesNotMatch(view.text(), /暂无下载任务/);
  } finally { view.dispose(); }
});

test('clicking a completed download starts playback for its recorded episode', async () => {
  const calls = [];
  const view = await mountComponent('../views/Downloads.vue', {
    GetDownloadTasks: async () => [{ ...task(1, 'completed'), ep_sort: 2.5 }, task(2)],
    PlayLocalEpisode: async (...args) => { calls.push(args); return 'Success'; },
    RefreshEpisodeDanmaku: async (...args) => { calls.push(['danmaku', ...args]); return 'Success'; },
  });
  try {
    const completed = view.find(el => el.type === 'article' && view.text(el).includes('作品1'));
    const downloading = view.find(el => el.type === 'article' && view.text(el).includes('作品2'));
    await downloading.props.onClick();
    await completed.props.onClick();
    await view.button('重新获取弹幕').props.onClick();
    assert.deepEqual(calls, [[1, 2.5], ['danmaku', 1, 2.5]]);
    assert.deepEqual(view.errors, []);
  } finally { view.dispose(); }
});

test('next episode banner ignores old snapshot and late cancellation of a different countdown', async () => {
  const snapshot = deferred(), cancel = deferred();
  const pending = ep => ({ subject_id: 42, ep_sort: ep, starts_at: new Date(Date.now() + 8000).toISOString() });
  const view = await mountComponent('../components/NextPlaybackBanner.vue', { GetNextPlayback: () => snapshot.promise, CancelNextPlayback: () => cancel.promise });
  try {
    view.events.get('playback-next')(pending(2)); snapshot.resolve(null); await view.flush();
    assert.match(view.text(), /第 2 集/);
    const cancelling = view.button('取消自动播放').props.onClick();
    view.events.get('playback-next')(pending(3)); cancel.resolve(); await cancelling; await view.flush();
    assert.match(view.text(), /第 3 集/);
    view.events.get('playback-next')(null); await view.flush();
    assert.equal(view.button('取消自动播放'), undefined);
    assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
  } finally { view.dispose(); }
  assert.equal(view.events.size, 0);
});

test('discovery renders the populated day and opens actions for the selected episode', async () => {
  const subject = { id: 42, name: '日历回归', images: {}, rating: {} };
  const view = await mountComponent('../views/Discovery.vue', {
    GetBangumiCalendar: async () => [{ weekday: { id: 1, cn: '星期一' }, items: [subject] }, { weekday: { id: 2, cn: '星期二' }, items: null }],
    GetLocalFollowsChecked: async () => [],
    GetAnimeDetail: async () => ({ subject, episodes: [{ sort: 3, name: '第三集' }] }),
  });
  try {
    view.button('星期一').props.onClick(); await view.flush();
    const heading = view.find(el => el.type === 'h3' && view.text(el) === subject.name);
    assert.ok(heading, 'the calendar card disappeared');
    let card = heading;
    while (!card.props.onClick) card = card.parent;
    await card.props.onClick(); await view.flush();
    const menu = view.find(el => el.props['aria-label'] === '第 3 集操作');
    menu.props.onClick(); await view.flush();
    assert.match(view.text(), /第 3 集 第三集/);
    view.button('星期二').props.onClick(); await view.flush();
    assert.match(view.text(), /当天暂无放送安排/);
    assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
  } finally { view.dispose(); }
});

test('danmaku picker searches ordinary videos even for a saved legacy season', async () => {
  const calls = [];
  const view = await mountComponent('../components/DanmakuPicker.vue', {
    GetEpisodeDanmakuSource: async () => ({ names: ['作品'], choice: { kind: 'season', id: '123' } }),
    SearchBilibiliDanmaku: async (...args) => {
      calls.push(args);
      return [{ kind: 'video', id: 'BV13x41117TL', title: '弹幕合集', danmaku_count: 52 }];
    },
  });
  try {
    const request = requestDanmakuSource(42, 1);
    await view.flush();
    assert.deepEqual(calls, [['作品', 'video', 1]]);
    assert.match(view.text(), /全视频 52 条弹幕/);
    assert.equal(view.button('番剧'), undefined);
    view.find(el => el.props['aria-label'] === '关闭弹幕选择').props.onClick();
    assert.equal(await request, null);
    assert.deepEqual(view.errors, []); assert.deepEqual(view.warnings, []);
  } finally { view.dispose(); }
});
