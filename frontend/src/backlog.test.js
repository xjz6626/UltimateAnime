import test from 'node:test';
import assert from 'node:assert/strict';
import { mountComponent } from './testUtils/renderComponent.js';

const subject = (id, extra = {}) => ({ id, name: `Old ${id}`, name_cn: `老番${id}`, images: {}, rating: { score: 7 }, date: '2005-04-01', air_date: '2005-04-01', eps: 12, ...extra });
const detailFor = (s, followed) => ({ subject: s, is_followed: followed, current_episode: 5, episodes: [{ sort: 1, name: '第一集' }], downloaded_eps: [], watched_eps: [], episode_magnets: {} });

const runSearch = async (view, word) => {
  view.find(el => el.type === 'input').props.onInput({ target: { value: word } });
  await view.flush();
  view.find(el => el.type === 'form').props.onSubmit({ preventDefault() {} });
  await view.flush();
};
const clickCard = async (view, title) => {
  let card = view.find(el => el.type === 'h3' && view.text(el) === title);
  assert.ok(card, `card ${title} not rendered`);
  while (!card.props.onClick) card = card.parent;
  await card.props.onClick();
  await view.flush();
};
const clickEpisode = async (view) => {
  const button = view.find(el => el.type === 'button' && el.props.title === '第一集');
  assert.ok(button, 'episode button not rendered');
  await button.props.onClick();
  await view.flush();
};

test('backlog renders search results with followed marker and keeps the search history', async () => {
  const queries = [];
  const view = await mountComponent('../views/Backlog.vue', {
    SearchBangumi: async (keyword) => { queries.push(keyword); return [subject(1), subject(2, { rating: { score: 9 } })]; },
    GetLocalFollowsChecked: async () => [{ subject_id: 1 }],
  });
  try {
    await runSearch(view, ' 老番 ');
    assert.deepEqual(queries, ['老番']);
    assert.match(view.text(), /老番1/);
    assert.match(view.text(), /老番2/);
    assert.match(view.text(), /已追/);
    assert.match(view.text(), /最近搜索/);
    assert.deepEqual(view.errors, []);
  } finally { view.dispose(); }
  assert.equal(view.events.has('download-complete'), false);
});

test('backlog shows the empty state when nothing matches', async () => {
  const view = await mountComponent('../views/Backlog.vue', {
    SearchBangumi: async () => [],
    GetLocalFollowsChecked: async () => [],
  });
  try {
    await runSearch(view, '不存在的番');
    assert.match(view.text(), /没有找到相关番剧/);
    assert.deepEqual(view.errors, []);
  } finally { view.dispose(); }
});

test('backlog auto-follows before downloading an unfollowed episode', async () => {
  const s = subject(7);
  const calls = [];
  const view = await mountComponent('../views/Backlog.vue', {
    SearchBangumi: async () => [s],
    GetLocalFollowsChecked: async () => [],
    GetAnimeDetail: async () => detailFor(s, false),
    GetAutoSelectMagnet: async () => true,
    FollowLocal: async (item) => { calls.push(['FollowLocal', item]); return 'Success'; },
    SearchEpisodeMagnet: async () => { calls.push(['SearchEpisodeMagnet']); return 'magnet:?xt=urn:btih:abc'; },
    DownloadEpisode: async () => { calls.push(['DownloadEpisode']); return 'Started'; },
  });
  try {
    await runSearch(view, '老番');
    await clickCard(view, '老番7');
    await clickEpisode(view);
    assert.ok(calls.length >= 1, 'no follow or download call was made');
    assert.equal(calls[0][0], 'FollowLocal', 'FollowLocal must run before any download step');
    assert.equal(calls[0][1].id, 7);
    assert.equal(calls[0][1].air_date, '2005-04-01');
    assert.match(view.text(), /已加入我的追番，方便补完后续/);
  } finally { view.dispose(); }
});

test('existing pages do not auto-follow when downloading an unfollowed episode', async () => {
  const s = { id: 8, name: '日历回归', images: {}, rating: {} };
  const calls = [];
  const view = await mountComponent('../views/Discovery.vue', {
    GetBangumiCalendar: async () => [{ weekday: { id: 1, cn: '星期一' }, items: [s] }],
    GetLocalFollowsChecked: async () => [],
    GetAnimeDetail: async () => detailFor(s, false),
    GetAutoSelectMagnet: async () => true,
    FollowLocal: async () => { calls.push('FollowLocal'); return 'Success'; },
  });
  const alerts = [];
  globalThis.alert = (message) => alerts.push(message);
  try {
    view.button('星期一').props.onClick(); await view.flush();
    await clickCard(view, s.name);
    await clickEpisode(view);
    assert.deepEqual(calls, []);
    assert.ok(alerts.includes('请先追番，再下载这一集'), 'expected the follow-first prompt');
  } finally { view.dispose(); }
});

test('one-click season fill previews quota and starts the missing aired episodes', async () => {
  const s = subject(9);
  const calls = [];
  const view = await mountComponent('../views/Backlog.vue', {
    SearchBangumi: async () => [s],
    GetLocalFollowsChecked: async () => [{ subject_id: 9 }],
    GetAnimeDetail: async () => ({ ...detailFor(s, true), current_episode: 4, episodes: [1, 2, 3, 4, 5].map(sort => ({ sort, name: `第${sort}集` })), downloaded_eps: [3], watched_eps: [1] }),
    PrepareSeasonDownload: async (...args) => { calls.push(['Prepare', ...args]); return { episodes: [2, 4], skipped_episodes: [], reusable_episodes: [], offline_needed: 2, offline_available: 5, offline_limit: 3, accounts: [{ name: 'owner', remaining: 3 }, { name: 'spare', remaining: 2 }], local_free_bytes: -1, warnings: [], can_start: true, reason: '' }; },
    StartSeasonDownload: async (...args) => { calls.push(['Start', ...args]); return 'Started'; },
  });
  try {
    await runSearch(view, '老番');
    await clickCard(view, '老番9');
    await view.button('一键补全已播集').props.onClick();
    await view.flush();
    assert.deepEqual(calls[0], ['Prepare', 9, [2, 4]], 'watched, downloaded and unaired episodes must not be requested');
    assert.match(view.text(), /已选 2 集，需要 2 次离线，今日剩余 5 次/);
    assert.match(view.text(), /已看过、自动跳过：第 1 集/);
    assert.match(view.text(), /owner · 3[/]3/);
    view.find(el => el.type === 'button' && el.props['aria-label'] === '补第 4 集').props.onClick();
    await view.flush();
    assert.match(view.text(), /已选 1 集，需要 1 次离线/);
    await view.button('开始补全').props.onClick();
    await view.flush();
    assert.deepEqual(calls[1], ['Start', 9, [2]]);
    view.events.get('season-download-done')({ subject_id: 9, queued: 1, failed: ['第 2 集: 未找到资源'] });
    await view.flush();
    assert.match(view.text(), /1 集已加入下载队列，1 集未能开始/);
    assert.deepEqual(view.errors, []);
  } finally { view.dispose(); }
});
