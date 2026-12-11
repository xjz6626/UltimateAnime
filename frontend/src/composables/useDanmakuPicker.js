import { shallowRef } from 'vue';
import { DownloadEpisode, GetDanmakuPreferences } from '../api.js';

export const danmakuPicker = shallowRef(null);
let complete;
let sequence = 0;

export function requestDanmakuSource(subjectID, episode, configure = false, episodes = [], { signal } = {}) {
  if (signal?.aborted || danmakuPicker.value) return Promise.resolve(null);
  return new Promise((resolve) => {
    const token = ++sequence;
    const abort = () => finishDanmakuPicker(null, token);
    complete = { token, resolve: (choice) => { signal?.removeEventListener('abort', abort); resolve(choice); } };
    signal?.addEventListener('abort', abort, { once: true });
    danmakuPicker.value = { subjectID, episode, configure, episodes, token };
  });
}

export function finishDanmakuPicker(choice, token = danmakuPicker.value?.token) {
  if (!complete || complete.token !== token) return;
  const { resolve } = complete;
  complete = undefined;
  danmakuPicker.value = null;
  resolve(choice);
}

export async function downloadWithDanmaku(subjectID, episode, magnet, { signal, isCurrent = () => true } = {}) {
  const active = () => !signal?.aborted && isCurrent();
  if (!active()) return 'Cancelled';
  const preferences = await GetDanmakuPreferences();
  if (!active()) return 'Cancelled';
  if (preferences.enabled && !preferences.auto_select) {
    const choice = await requestDanmakuSource(subjectID, episode, false, [], { signal });
    if (!active() || !choice) return 'Cancelled';
  }
  if (!active()) return 'Cancelled';
  const result = await DownloadEpisode(subjectID, episode, magnet);
  return active() ? result : 'Cancelled';
}
