import test from 'node:test';
import assert from 'node:assert/strict';
import { createRenderer } from 'vue';
import { useAnimeDetail } from './composables/useAnimeDetail.js';

const deferred = () => { let resolve, reject; const promise = new Promise((yes,no) => { resolve=yes; reject=no; }); return { promise,resolve,reject }; };
const detail = (id, extra = {}) => ({ subject: { id }, current_episode: 2, is_followed: true, watched_eps: [], downloaded_eps: [], ...extra });
function setup(api) {
 const events = new Map(), keys = new Map();
 globalThis.alert = () => {};
 globalThis.confirm = () => true;
 globalThis.window = { addEventListener: (name, callback) => keys.set(name, callback), removeEventListener: name => keys.delete(name), go: { main: { App: api } }, runtime: { EventsOn: (name, callback) => { events.set(name, callback); return () => events.delete(name); } }, matchMedia: () => ({ matches: false }) };
 const renderer = createRenderer({ createComment: () => ({}), insert(){}, remove(){}, parentNode(){}, nextSibling(){} });
 let state;
 const app = renderer.createApp({ setup() { state = useAnimeDetail(); return () => null; } });
 app.mount({});
 return { state, events, keys, dispose: () => app.unmount() };
}

test('out-of-order responses and closing/reopening cannot replace the selected detail', async () => {
 const a = deferred(), b = deferred(), reopened = deferred();
 let calls = 0;
 const { state, dispose } = setup({ GetAnimeDetail: () => [a,b,reopened][calls++].promise });
 try {
  const first = state.showDetail({ id:1 }); const second = state.showDetail({ id:2 });
  b.resolve(detail(2)); await second;
  a.resolve(detail(1)); await first;
  assert.equal(state.detailData.value.subject.id,2);
  assert.equal(state.detailLoading.value,false);
  const pending = state.showDetail({ id:2 }); state.closeDetail();
  reopened.reject(new Error('late failure')); await pending;
  assert.equal(state.detailData.value,null); assert.equal(state.detailError.value,'');
 } finally { dispose(); }
});

test('stale watching mutation stays on its captured subject', async () => {
 const mutation = deferred(); const calls = [];
 const { state, dispose } = setup({ GetAnimeDetail: async id => detail(id), ToggleEpisodeWatched: (...args) => { calls.push(args); return mutation.promise; } });
 try {
  await state.showDetail({ id:1 }); const pending = state.markSelectedEpisode;
  state.episodeAction.value = { sort:1 }; const marking = pending();
  await state.showDetail({ id:2 }); mutation.resolve('Success'); await marking;
  assert.deepEqual(calls,[[1,1]]); assert.deepEqual(state.detailData.value.watched_eps,[]);
 } finally { dispose(); }
});

test('switching shows during automatic preference lookup cannot download the new show', async () => {
 const preference = deferred(); const downloads = [];
 const { state, dispose } = setup({ GetAnimeDetail: async id => detail(id), GetAutoSelectMagnet: () => preference.promise, DownloadEpisode: (...args) => downloads.push(args) });
 try {
  await state.showDetail({ id:1 }); const downloading = state.handleEpisodeTap({ sort:1 });
  await state.showDetail({ id:2 }); preference.resolve(true); await downloading;
  assert.deepEqual(downloads,[]);
 } finally { dispose(); }
});

test('missing local video clears downloaded state and opens manual recovery', async () => {
 const { state, dispose } = setup({ GetAnimeDetail: async id => detail(id,{ downloaded_eps:[1] }), PlayLocalEpisode: async () => 'Error: FileMissing', SearchEpisodeMagnetListStream: async () => [] });
 try {
  await state.showDetail({ id:1 }); await state.handleEpisodeTap({ sort:1 });
  assert.deepEqual(state.detailData.value.downloaded_eps,[]);
  assert.equal(state.showMagnetPicker.value,true);
 } finally { dispose(); }
});

test('downloaded and watched states coexist even with unknown airing metadata', async () => {
 let plays = 0;
 const { state, dispose } = setup({ GetAnimeDetail: async id => detail(id,{ current_episode:0, downloaded_eps:[1],watched_eps:[1] }),PlayLocalEpisode: async () => { plays++;return 'Success'; } });
 try {
  await state.showDetail({ id:1 });const ep={sort:1};
  assert.equal(state.downloaded(ep),true);assert.equal(state.watched(ep),true);assert.equal(state.available(ep),true);
  assert.match(state.getEpisodeClass(ep),/green/);await state.handleEpisodeTap(ep);assert.equal(plays,1);
  await state.handleEpisodeTap({sort:2});assert.equal(state.episodeAction.value.sort,2);
 } finally { dispose(); }
});

test('follow double clicks share a subject guard and apply the captured target', async () => {
 const mutation = deferred(); let calls = 0;
 const { state, dispose } = setup({ GetAnimeDetail: async id => detail(id), UnfollowLocal: () => { calls++; return mutation.promise; } });
 try {
  await state.showDetail({ id:1 });
  const first = state.toggleFollow(); await state.toggleFollow();
  assert.equal(calls,1); assert.equal(state.followBusy.has(1),true);
  state.detailData.value.is_followed = false;
  mutation.resolve('Success'); await first;
  assert.equal(state.detailData.value.is_followed,false); assert.equal(state.followBusy.has(1),false);
 } finally { dispose(); }
});

test('watched toggles are guarded per episode and reconcile conflicting playback events', async () => {
 const mutation = deferred(); let calls = 0, reads = 0;
 const { state, events, dispose } = setup({
  GetAnimeDetail: async id => detail(id,{ watched_eps: reads++ ? [1] : [] }),
  ToggleEpisodeWatched: () => { calls++; return mutation.promise; },
 });
 try {
  await state.showDetail({ id:1 });
  const first = state.handleEpisodeContext({sort:1}); await state.handleEpisodeContext({sort:1});
  events.get('playback-progress')({ subject_id:1, ep_sort:1, marked_watched:true });
  mutation.resolve('Success'); await first;
  assert.equal(calls,1); assert.equal(reads,2); assert.deepEqual(state.detailData.value.watched_eps,[1]);
 } finally { dispose(); }
});

test('unwatching reconciles backend ordering when playback marks the same episode', async () => {
 const mutation = deferred(); let reads = 0;
 const { state, events, dispose } = setup({
  GetAnimeDetail: async id => detail(id,{ watched_eps: reads++ ? [] : [1] }),
  ToggleEpisodeWatched: () => mutation.promise,
 });
 try {
  await state.showDetail({id:1}); const toggle = state.handleEpisodeContext({sort:1});
  events.get('playback-progress')({subject_id:1,ep_sort:1,marked_watched:true});
  mutation.resolve('Success'); await toggle;
  assert.deepEqual(state.detailData.value.watched_eps,[]);
 } finally { dispose(); }
});

test('a pending watched toggle reconciles a reopened detail for the same subject', async () => {
 for (const playbackEvent of [false, true]) {
 const mutation = deferred(); let watched = false;
 const { state, events, dispose } = setup({
  GetAnimeDetail: async id => detail(id, { watched_eps: watched ? [1] : [] }),
  ToggleEpisodeWatched: () => mutation.promise,
 });
 try {
  await state.showDetail({ id: 1 });
  const toggle = state.handleEpisodeContext({ sort: 1 });
  await state.showDetail({ id: 1 });
  watched = true;
  if (playbackEvent) events.get('playback-progress')({ subject_id: 1, ep_sort: 1, marked_watched: true });
  mutation.resolve('Success'); await toggle;
  assert.deepEqual(state.detailData.value.watched_eps, [1]);
 } finally { dispose(); }
 }
});

test('a watched mutation completed during a reopened detail read invalidates that read', async () => {
 const mutation = deferred(), reopened = deferred(); let reads = 0;
 const { state, dispose } = setup({
  GetAnimeDetail: id => ++reads === 2 ? reopened.promise : Promise.resolve(detail(id, { watched_eps: reads > 2 ? [1] : [] })),
  ToggleEpisodeWatched: () => mutation.promise,
 });
 try {
  await state.showDetail({ id: 1 });
  const toggle = state.handleEpisodeContext({ sort: 1 });
  const opening = state.showDetail({ id: 1 });
  mutation.resolve('Success'); await toggle;
  reopened.resolve(detail(1)); await opening;
  assert.deepEqual(state.detailData.value.watched_eps, [1]);
 } finally { dispose(); }
});

test('a follow mutation completed during a reopened detail read invalidates that read', async () => {
 const mutation = deferred(), reopened = deferred(); let reads = 0;
 const { state, dispose } = setup({
  GetAnimeDetail: id => ++reads === 2 ? reopened.promise : Promise.resolve(detail(id, { is_followed: reads < 3 })),
  UnfollowLocal: () => mutation.promise,
 });
 try {
  await state.showDetail({ id: 1 });
  const toggle = state.toggleFollow();
  const opening = state.showDetail({ id: 1 });
  mutation.resolve('Success'); await toggle;
  reopened.resolve(detail(1)); await opening;
  assert.equal(state.detailData.value.is_followed, false);
 } finally { dispose(); }
});

test('closing or unmounting detail during danmaku preferences never submits a download', async () => {
 for (const close of ['closeDetail','unmount']) {
  const preference = deferred(), downloads = [];
  const { state, dispose } = setup({ GetAnimeDetail: async id => detail(id,{episode_magnets:{1:'magnet:test'}}),GetAutoSelectMagnet:async()=>true,GetDanmakuPreferences:()=>preference.promise,DownloadEpisode:(...args)=>downloads.push(args) });
  try {
   await state.showDetail({id:1}); const downloading = state.handleEpisodeTap({sort:1});
   await new Promise(setImmediate);
   if(close==='unmount') dispose(); else state.closeDetail();
   preference.resolve({enabled:false}); await downloading; assert.deepEqual(downloads,[]);
  } finally { dispose(); }
 }
});

test('detail Escape dismisses magnet preparation before the detail and removes the handler', async () => {
 const saved = deferred(), downloads = [];
 const { state, keys, dispose } = setup({GetAnimeDetail:async id=>detail(id),SaveEpisodeMagnet:()=>saved.promise, DownloadEpisode:(...args)=>downloads.push(args)});
 try {
  await state.showDetail({id:1}); state.showMagnetPicker.value=true; state.magnetPickerEp.value={sort:1};
  const selecting=state.selectMagnet({magnet:'magnet:test'});
  const escape=()=>keys.get('keydown')({key:'Escape',preventDefault(){}});
  escape(); assert.equal(state.showMagnetPicker.value,false); assert.ok(state.selectedItem.value);
  saved.resolve('Success'); await selecting; assert.deepEqual(downloads,[]);
  escape(); assert.equal(state.selectedItem.value,null);
 } finally {dispose();}
 assert.equal(keys.size,0);
});

test('closing detail cancels its open danmaku picker and releases the pending download', async () => {
 const {danmakuPicker}=await import('./composables/useDanmakuPicker.js');
 const downloads=[];
 const {state,dispose}=setup({GetAnimeDetail:async id=>detail(id,{episode_magnets:{1:'magnet:test'}}),GetAutoSelectMagnet:async()=>true,GetDanmakuPreferences:async()=>({enabled:true,auto_select:false}),DownloadEpisode:(...args)=>downloads.push(args)});
 try {
  await state.showDetail({id:1});const downloading=state.handleEpisodeTap({sort:1});await new Promise(setImmediate);
  assert.equal(danmakuPicker.value.subjectID,1);state.closeDetail();await downloading;
  assert.equal(danmakuPicker.value,null);assert.deepEqual(downloads,[]);
 } finally {dispose();}
});

test('reopening the same detail starts a new preparation while a cancelled lookup is still pending', async () => {
 const preference=deferred();const downloads=[];let calls=0;
 const {state,dispose}=setup({GetAnimeDetail:async id=>detail(id,{episode_magnets:{1:'magnet:test'}}),GetAutoSelectMagnet:async()=>true,
  GetDanmakuPreferences:()=>calls++?Promise.resolve({enabled:false}):preference.promise,
  DownloadEpisode:async(...args)=>{downloads.push(args);return 'Started';}});
 try {
  await state.showDetail({id:1});const stale=state.handleEpisodeTap({sort:1});await new Promise(setImmediate);
  await state.showDetail({id:1});await state.handleEpisodeTap({sort:1});
  preference.resolve({enabled:false});await stale;
  assert.deepEqual(downloads,[[1,1,'magnet:test']]);
 } finally {dispose();}
});
