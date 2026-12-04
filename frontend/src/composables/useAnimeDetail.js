import { ref, watch, onMounted, onUnmounted } from 'vue';
import * as api from '../api.js';
import { useMagnetSearch } from './useMagnetSearch.js';
import { danmakuPicker, downloadWithDanmaku, requestDanmakuSource, finishDanmakuPicker } from './useDanmakuPicker.js';
import { followBusy, followRevision, toggleSubjectFollow } from './useFollowToggle.js';

// Shared by both pages: each async operation owns a particular detail object.
// Closing/reopening invalidates requests even when the same subject is selected.
export function useAnimeDetail(onOpen = () => {}, onCollectionChange = () => {}) {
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
  const closeDetail = () => { generation++; cancelPreparation(); selectedItem.value = null; detailData.value = null; detailLoading.value = false; showMagnetPicker.value = false; episodeAction.value = null; cancel(); };
  const showDetail = async (item) => {
    closeDetail();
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
  const openMagnetPicker = async (ep) => {
    if (!detailData.value?.is_followed) { alert('请先追番，再选择资源'); return; }
    magnetPickerEp.value = ep; magnetSearchKeyword.value = ''; showMagnetPicker.value = true;
    await searchMagnetList();
  };
  const startEpisodeDownload = async (ep) => {
    const detail = detailData.value;
    if (!current(detail)) return;
    if (!detail.is_followed) { alert('请先追番，再下载这一集'); return; }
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
  return { operationMessage, toggleFollow, followBusy, chooseDanmakuSource, closeMagnetPicker, selectedItem, detailData, detailLoading, detailError, showDetail, closeDetail,
    showMagnetPicker, episodeAction, magnetPickerEp, magnetSearchKeyword, magnetSearching, magnetCandidates, magnetSearchError,
    getEpisodeClass, available, downloaded, watched, searchMagnetList, selectMagnet, handleEpisodeTap, handleEpisodeContext,
    handleEpisodeDelete, downloadSelectedEpisode, restartSelectedEpisode, markSelectedEpisode, searchSelectedEpisode };
}
