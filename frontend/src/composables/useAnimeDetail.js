import { ref, watch, onMounted, onUnmounted } from 'vue';
import * as api from '../api.js';
import { useMagnetSearch } from './useMagnetSearch.js';
import { danmakuPicker, downloadWithDanmaku, requestDanmakuSource, finishDanmakuPicker } from './useDanmakuPicker.js';
import { followBusy, followRevision, toggleSubjectFollow } from './useFollowToggle.js';

// Shared by both pages: each async operation owns a particular detail object.
// Closing/reopening invalidates requests even when the same subject is selected.
// options.autoFollow (backlog page): follow the subject automatically before downloading or choosing a resource.
export function useAnimeDetail(onOpen = () => {}, onCollectionChange = () => {}, { autoFollow = false } = {}) {
  const operationMessage = ref('');
  const selectedItem = ref(null), detailData = ref(null), detailLoading = ref(false), detailError = ref('');
  const showMagnetPicker = ref(false), episodeAction = ref(null), magnetPickerEp = ref(null), magnetSearchKeyword = ref('');
  const { searching: magnetSearching, candidates: magnetCandidates, error: magnetSearchError, search, cancel } = useMagnetSearch();
  let generation = 0;
  let preparation = new AbortController();
  const cancelPreparation = () => { preparation.abort(); preparation = new AbortController(); };
  const pending = new Map();
  const watchedPending = new Map();
  const watchedRevisions = new Map();
  const watchedRevision = id => watchedRevisions.get(id) || 0;
  const advanceWatched = id => watchedRevisions.set(id, watchedRevision(id) + 1);
  const current = (detail) => detail && detailData.value === detail && !!selectedItem.value;
  const closeMagnetPicker = () => { showMagnetPicker.value = false; };
  const closeDetail = () => { generation++; cancelPreparation(); selectedItem.value = null; detailData.value = null; detailLoading.value = false; showMagnetPicker.value = false; episodeAction.value = null; cancel(); closeSeasonPlan(); };
  const showDetail = async (item) => {
    closeDetail();
    if (autoFollow) operationMessage.value = '';
    const request = ++generation;
    const id = item.subject_id || item.id;
    selectedItem.value = item; detailLoading.value = true; detailError.value = ''; operationMessage.value = '';
    onOpen(id);
    try {
      let revision = watchedRevision(id);
      let collectionRevision = followRevision(id);
      let detail = await api.GetAnimeDetail(id);
      // Mutations can commit while a reopened detail is loading.
      while (request === generation && (revision !== watchedRevision(id) || collectionRevision !== followRevision(id))) {
        revision = watchedRevision(id);
        collectionRevision = followRevision(id);
        detail = await api.GetAnimeDetail(id);
      }
      if (request === generation && selectedItem.value) detailData.value = detail;
    }
    catch (error) { if (request === generation) detailError.value = String(error); }
    finally { if (request === generation) detailLoading.value = false; }
  };
  watch(showMagnetPicker, (open) => { if (!open) { cancel(); cancelPreparation(); } }, { flush: 'sync' });
  const chooseDanmakuSource = () => {
    const detail = detailData.value;
    if (current(detail)) return requestDanmakuSource(detail.subject.id, detail.episodes[0]?.sort || 1, true, detail.episodes, { signal: preparation.signal });
  };
  const keydown = (event) => {
    if (event.key !== 'Escape' || !selectedItem.value) return;
    event.preventDefault();
    if (danmakuPicker.value) finishDanmakuPicker(null);
    else if (episodeAction.value) episodeAction.value = null;
    else if (showSeasonPlan.value) closeSeasonPlan();
    else if (showMagnetPicker.value) closeMagnetPicker();
    else closeDetail();
  };
  let stopPlayback;
  onMounted(() => {
    window.addEventListener('keydown', keydown);
    stopPlayback = api.EventsOn('playback-progress', data => {
      if (data.marked_watched) advanceWatched(data.subject_id);
      const detail = detailData.value;
      const mutation = watchedPending.get(`${data.subject_id}:${data.ep_sort}`);
      if (data.marked_watched && mutation) {
        mutation.progress++;
        if (current(mutation.detail)) return;
      }
      if (data.marked_watched && current(detail) && detail.subject.id === data.subject_id && !detail.watched_eps?.includes(data.ep_sort)) {
        detail.watched_eps = [...(detail.watched_eps || []), data.ep_sort];
      }
    });
  });
  onUnmounted(() => { closeDetail(); stopPlayback?.(); window.removeEventListener('keydown', keydown); });

  const downloaded = (ep, detail = detailData.value) => !!detail?.downloaded_eps?.includes(ep.sort);
  const watched = (ep, detail = detailData.value) => !!detail?.watched_eps?.includes(ep.sort);
  const available = (ep, detail = detailData.value) => downloaded(ep, detail) || ep.sort <= (detail?.current_episode || 0);
  const getEpisodeClass = (ep) => {
    if (watched(ep)) return 'bg-green-700 text-white hover:bg-green-600';
    if (downloaded(ep)) return 'bg-blue-700 text-white hover:bg-blue-600';
    if (!available(ep)) return 'bg-gray-800 text-gray-400';
    return 'bg-pink-700 text-white hover:bg-pink-600';
  };
  const toggleWatched = async (ep) => {
    const detail = detailData.value;
    if (!current(detail)) return;
    const key = `${detail.subject.id}:${ep.sort}`;
    if (watchedPending.has(key)) return;
    const target = !watched(ep, detail);
    const mutation = { progress: 0, detail };
    watchedPending.set(key, mutation);
    const visibleDetail = () => detailData.value?.subject.id === detail.subject.id && current(detailData.value) ? detailData.value : null;
    const apply = (value, owner = detail) => {
      if (current(owner)) owner.watched_eps = value
        ? [...new Set([...(owner.watched_eps || []), ep.sort])]
        : (owner.watched_eps || []).filter(v => v !== ep.sort);
    };
    try {
      const result = await api.ToggleEpisodeWatched(detail.subject.id, ep.sort);
      if (result === 'Success') advanceWatched(detail.subject.id);
      if (!visibleDetail()) return;
      if (result !== 'Success') { if (mutation.progress) apply(true, visibleDetail()); alert(result); return; }
      apply(target);
      // Playback can mark an episode while the toggle RPC is pending. Read the
      // authoritative membership then, and when the same subject was reopened.
      while (visibleDetail() && (mutation.progress || !current(detail))) {
        const owner = visibleDetail();
        const progress = mutation.progress;
        const latest = await api.GetAnimeDetail(detail.subject.id);
        if (current(owner) && progress === mutation.progress) { apply(!!latest.watched_eps?.includes(ep.sort), owner); break; }
      }
    } catch (error) { if (visibleDetail()) { if (mutation.progress) apply(true, visibleDetail()); alert(String(error)); } }
    finally { watchedPending.delete(key); }
  };
  const searchMagnetList = async () => {
    const detail = detailData.value, ep = magnetPickerEp.value;
    if (current(detail) && ep) await search(detail.subject.id, ep.sort, magnetSearchKeyword.value);
  };
  // Backlog mode: downloading or picking a resource implies following the subject.
  const ensureFollowed = async (detail) => {
    if (detail.is_followed) return true;
    const subject = detail.subject;
    try {
      await toggleSubjectFollow(
        { id: subject.id, name: subject.name, name_cn: subject.name_cn, images: subject.images, air_date: subject.date },
        false,
        async target => {
          detail.is_followed = target;
          operationMessage.value = '已加入我的追番，方便补完后续';
          await onCollectionChange();
        });
    } catch (error) {
      if (!detail.is_followed) { alert('自动追番失败: ' + error); return false; }
    }
    if (!current(detail)) return false;
    if (!detail.is_followed) { alert('正在处理追番，请稍后再试'); return false; }
    return true;
  };
  const openMagnetPicker = async (ep) => {
    if (!detailData.value?.is_followed) {
      const detail = detailData.value;
      if (!autoFollow || !detail) { alert('请先追番，再选择资源'); return; }
      if (!await ensureFollowed(detail)) return;
    }
    magnetPickerEp.value = ep; magnetSearchKeyword.value = ''; showMagnetPicker.value = true;
    await searchMagnetList();
  };
  const startEpisodeDownload = async (ep) => {
    const detail = detailData.value;
    if (!current(detail)) return;
    if (!detail.is_followed) {
      if (!autoFollow) { alert('请先追番，再下载这一集'); return; }
      if (!await ensureFollowed(detail)) return;
    }
    const key = `${detail.subject.id}:${ep.sort}`;
    const signal = preparation.signal;
    const active = () => !signal.aborted && current(detail);
    if (pending.has(key) && !pending.get(key).aborted) return;
    pending.set(key, signal);
    try {
      const autoSelect = await api.GetAutoSelectMagnet();
      if (!active()) return;
      if (!autoSelect) { await openMagnetPicker(ep); return; }
      const magnet = detail.episode_magnets?.[ep.sort] || await api.SearchEpisodeMagnet(detail.subject.id, ep.sort);
      if (!active()) return;
      if (typeof magnet !== 'string' || !magnet.startsWith('magnet:')) { await openMagnetPicker(ep); return; }
      detail.episode_magnets = { ...detail.episode_magnets, [ep.sort]: magnet };
      const result = await downloadWithDanmaku(detail.subject.id, ep.sort, magnet, { signal, isCurrent: () => current(detail) });
      if (!active()) return;
      if (!['Started', 'Existing', 'Completed', 'Cancelled'].includes(result)) alert(result);
    } catch (error) { if (active()) alert('准备下载失败: ' + error); }
    finally { if (pending.get(key) === signal) pending.delete(key); }
  };
  const handleEpisodeClick = async (ep, restart = false) => {
    const detail = detailData.value;
    if (!current(detail)) return;
    if (downloaded(ep, detail)) {
      if (api.isWebMode()) { alert('这一集已下载到家中电脑'); return; }
      try {
        const result = await (restart ? api.RestartLocalEpisode : api.PlayLocalEpisode)(detail.subject.id, ep.sort);
        if (!current(detail)) return;
        if (result === 'Error: FileMissing') {
          detail.downloaded_eps = detail.downloaded_eps.filter(v => v !== ep.sort);
          operationMessage.value = '文件已移动或删除，请选择资源重新下载。';
          // Manual recovery remains available even when broadcast metadata is stale.
          await openMagnetPicker(ep);
        } else if (result !== 'Success') alert(result);
      } catch (error) { alert('播放请求失败: ' + error); }
      return;
    }
    if (!available(ep, detail)) { episodeAction.value = ep; return; }
    await startEpisodeDownload(ep);
  };
  const handleEpisodeTap = (ep) => {
    if (api.isWebMode() && window.matchMedia('(max-width: 1023px)').matches) episodeAction.value = ep;
    else return handleEpisodeClick(ep);
  };
  const handleEpisodeContext = (ep) => toggleWatched(ep);
  const downloadSelectedEpisode = () => { const ep = episodeAction.value; episodeAction.value = null; if (ep) return handleEpisodeClick(ep); };
  const restartSelectedEpisode = () => { const ep = episodeAction.value; episodeAction.value = null; if (ep) return handleEpisodeClick(ep, true); };
  const markSelectedEpisode = () => { const ep = episodeAction.value; episodeAction.value = null; if (ep) return toggleWatched(ep); };
  const searchSelectedEpisode = () => { const ep = episodeAction.value; episodeAction.value = null; if (ep) return openMagnetPicker(ep); };
  const selectMagnet = async (item) => {
    const detail = detailData.value, ep = magnetPickerEp.value;
    if (!current(detail) || !ep) return;
    const key = `${detail.subject.id}:${ep.sort}`;
    const signal = preparation.signal;
    const active = () => !signal.aborted && current(detail);
    if (pending.has(key) && !pending.get(key).aborted) return;
    pending.set(key, signal); cancel();
    try {
      const saved = await api.SaveEpisodeMagnet(detail.subject.id, ep.sort, item.magnet);
      if (!active()) return;
      if (saved !== 'Success') { alert(saved); return; }
      detail.episode_magnets = { ...detail.episode_magnets, [ep.sort]: item.magnet };
      const result = await downloadWithDanmaku(detail.subject.id, ep.sort, item.magnet, { signal, isCurrent: () => current(detail) });
      if (!active()) return;
      if (['Started', 'Existing', 'Completed'].includes(result)) { if (current(detail)) showMagnetPicker.value = false; }
      else if (result !== 'Cancelled') alert(result);
    } catch (error) { if (active()) alert(String(error)); }
    finally { if (pending.get(key) === signal) pending.delete(key); }
  };
  const handleEpisodeDelete = async (ep) => {
    const detail = detailData.value;
    if (api.isWebMode() || !current(detail)) return;
    if (!confirm(`删除第 ${ep.sort} 集的本地视频和磁力记录？观看历史会保留。`)) return;
    try {
      const result = await api.DeleteEpisodeData(detail.subject.id, ep.sort);
      if (result !== 'Success') { alert(result); return; }
      if (current(detail)) {
        detail.downloaded_eps = (detail.downloaded_eps || []).filter(v => v !== ep.sort);
        if (detail.episode_magnets) delete detail.episode_magnets[ep.sort];
      }
    } catch (error) { alert(String(error)); }
  };
  const toggleFollow = async () => {
    const detail = detailData.value;
    if (!current(detail)) return;
    try {
      await toggleSubjectFollow({ ...detail.subject, air_date: detail.subject.date }, detail.is_followed, async target => {
        if (detailData.value?.subject.id === detail.subject.id) detailData.value.is_followed = target;
        await onCollectionChange();
      });
    } catch (error) { alert(String(error)); }
  };
  // One-click season fill: each aired, missing episode gets its own single-episode resource.
  const showSeasonPlan = ref(false), seasonPlan = ref(null), seasonBusy = ref(false), seasonSelected = ref([]), seasonWatched = ref([]);
  let stopSeason;
  function closeSeasonPlan() { showSeasonPlan.value = false; seasonPlan.value = null; seasonSelected.value = []; seasonWatched.value = []; }
  onUnmounted(() => stopSeason?.());
  const missingEpisodes = detail => (detail.episodes || []).filter(ep => ep.sort > 0 && !downloaded(ep, detail) && available(ep, detail));
  const toggleSeasonEpisode = sort => {
    seasonSelected.value = seasonSelected.value.includes(sort)
      ? seasonSelected.value.filter(v => v !== sort)
      : [...seasonSelected.value, sort].sort((a, b) => a - b);
  };
  const selectAllSeason = all => { seasonSelected.value = all ? [...seasonPlan.value.episodes] : []; };
  // Paused tasks that already own a cloud copy resume without a new offline submission.
  const seasonNeeded = () => seasonSelected.value.filter(sort => !seasonPlan.value.reusable_episodes.includes(sort)).length;
  const openSeasonPlan = async () => {
    const detail = detailData.value;
    if (!current(detail) || seasonBusy.value) return;
    if (!detail.is_followed) {
      if (!autoFollow) { alert('请先追番，再一键补全'); return; }
      if (!await ensureFollowed(detail)) return;
    }
    const missing = missingEpisodes(detail);
    const episodes = missing.filter(ep => !watched(ep, detail)).map(ep => ep.sort);
    if (!episodes.length) { alert(missing.length ? '未下载的已播集都已标记看过' : '已播出的集都已下载'); return; }
    seasonBusy.value = true;
    try {
      const plan = await api.PrepareSeasonDownload(detail.subject.id, episodes);
      if (!current(detail)) return;
      seasonPlan.value = plan; seasonSelected.value = [...plan.episodes];
      seasonWatched.value = missing.filter(ep => watched(ep, detail)).map(ep => ep.sort);
      showSeasonPlan.value = true;
    } catch (err) { if (current(detail)) alert('检查失败: ' + err); }
    finally { seasonBusy.value = false; }
  };
  const confirmSeason = async () => {
    const detail = detailData.value, plan = seasonPlan.value;
    if (!current(detail) || !plan?.can_start || !seasonSelected.value.length || seasonBusy.value) return;
    seasonBusy.value = true;
    const id = detail.subject.id;
    let finished = false;
    stopSeason?.();
    const stops = [
      api.EventsOn('season-download-progress', data => {
        if (data.subject_id === id && !finished && current(detail)) operationMessage.value = `一键补全：正在找资源 ${data.done}/${data.total}`;
      }),
      api.EventsOn('season-download-done', data => {
        if (data.subject_id !== id) return;
        finished = true; stopSeason?.();
        if (!current(detail)) return;
        const failed = data.failed || [];
        operationMessage.value = failed.length
          ? `一键补全：${data.queued} 集已加入下载队列，${failed.length} 集未能开始（${failed.join('；')}）`
          : `一键补全：${data.queued} 集已加入下载队列`;
      }),
    ];
    stopSeason = () => { stops.forEach(stop => stop()); stopSeason = undefined; };
    try {
      const result = await api.StartSeasonDownload(id, [...seasonSelected.value]);
      if (result === 'Started') { closeSeasonPlan(); if (!finished && current(detail)) operationMessage.value = '一键补全已开始，正在逐集找资源…'; }
      else {
        stopSeason?.();
        if (result === 'Existing') { closeSeasonPlan(); if (current(detail)) operationMessage.value = '这部番的一键补全正在进行'; }
        else alert(result);
      }
    } catch (err) { stopSeason?.(); if (current(detail)) alert('开始一键补全失败: ' + err); }
    finally { seasonBusy.value = false; }
  };
  return { showSeasonPlan, seasonPlan, seasonBusy, seasonSelected, seasonWatched, seasonNeeded, toggleSeasonEpisode, selectAllSeason,
    openSeasonPlan, closeSeasonPlan, confirmSeason,
    operationMessage, toggleFollow, followBusy, chooseDanmakuSource, closeMagnetPicker, selectedItem, detailData, detailLoading, detailError, showDetail, closeDetail,
    showMagnetPicker, episodeAction, magnetPickerEp, magnetSearchKeyword, magnetSearching, magnetCandidates, magnetSearchError,
    getEpisodeClass, available, downloaded, watched, searchMagnetList, selectMagnet, handleEpisodeTap, handleEpisodeContext,
    handleEpisodeDelete, downloadSelectedEpisode, restartSelectedEpisode, markSelectedEpisode, searchSelectedEpisode };
}
