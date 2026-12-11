import { ref, onMounted, onUnmounted } from 'vue';
import { GetContinueWatching, HideContinueWatching, PlayLocalEpisode, RestartLocalEpisode, EventsOn } from '../api.js';

export function useContinueWatching() {
  const items = ref([]), error = ref(''), loadError = ref(''), busy = ref({});
  let generation = 0, alive = true, timer, stops = [], inFlight, refreshAgain = false;
  const refresh = () => {
    if (!alive) return Promise.resolve();
    generation++;
    refreshAgain = true;
    if (inFlight) return inFlight;
    inFlight = (async () => {
      try {
        do {
          refreshAgain = false;
          const request = generation;
          try {
            const result = await GetContinueWatching();
            if (alive && request === generation) { items.value = result || []; loadError.value = ''; }
          } catch (err) { if (alive && request === generation) loadError.value = String(err); }
        } while (alive && refreshAgain);
      } finally { inFlight = undefined; }
    })();
    return inFlight;
  };
  const perform = async (item, operation) => {
    const key = `${item.subject_id}:${item.ep_sort}`;
    if (busy.value[key]) return;
    busy.value[key] = true; error.value = '';
    try {
      const result = await operation(item.subject_id, item.ep_sort);
      if (!alive) return;
      if (result !== 'Success') error.value = result === 'Error: FileMissing' ? '文件已移动或删除，请在番剧详情中重新下载。' : result;
      await refresh();
    } catch (err) { if (alive) error.value = String(err); }
    finally { delete busy.value[key]; }
  };
  const pageHidden = () => typeof document !== 'undefined' && document.visibilityState === 'hidden';
  const poll = () => { if (!pageHidden()) refresh(); };
  onMounted(() => {
    stops = ['playback-progress', 'download-complete', 'connection-restored', 'resync'].map(event => EventsOn(event, refresh));
    refresh(); timer = setInterval(poll, 15000);
  });
  onUnmounted(() => {
    alive = false; generation++;
    clearInterval(timer); timer = undefined;
    stops.forEach(stop => stop?.()); stops = [];
  });
  return { items, error, loadError, busy, refresh,
    play: (item) => perform(item, PlayLocalEpisode),
    restart: (item) => perform(item, RestartLocalEpisode),
    hide: (item) => perform(item, HideContinueWatching) };
}
