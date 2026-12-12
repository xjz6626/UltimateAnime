<template>
  <div class="p-4 sm:p-6">
    <div class="mb-5 flex items-center justify-between gap-3">
      <div class="flex items-center gap-2"><h1 class="page-title"><UaIcon name="download" /> <span class="text-anime-gradient">下载任务</span></h1></div>
      <button @click="refresh" class="btn-outline">刷新</button>
    </div>
    <p v-if="error" role="alert" class="mb-4 text-red-500">{{ error }}</p>
    <p v-if="loadError" role="alert" class="mb-4 text-red-500">{{ loadError }}</p>
    <div v-if="loading && !tasks.length" class="mb-4 flex items-center gap-3 text-gray-400"><span class="sakura-spinner" aria-hidden="true"></span><p>正在读取下载任务…</p></div>
    <div v-if="!loading && !tasks.length && !error && !loadError" class="empty-state"><span class="mascot" aria-hidden="true"></span><p>暂无下载任务</p></div>
    <p v-if="tasks.length" class="mb-4 text-sm text-gray-400">暂停保留已完成的分块；取消清理未完成的本地缓存。PikPak 云端离线任务可能继续运行。</p>
    <div class="space-y-3">
      <article v-for="task in tasks" :key="task.id" class="ua-card p-4" :class="canPlay(task) ? 'ua-card-hover cursor-pointer' : ''" @click="canPlay(task) && playTask(task)">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h2 class="font-bold text-gray-50">
            <button v-if="canPlay(task)" type="button" :disabled="busy[task.id]" class="text-left hover:text-pink-500 focus-visible:text-pink-500 disabled:opacity-50" @click.stop="playTask(task)">
              <span aria-hidden="true">▶</span> {{ task.name }} · 第 {{ task.ep_sort }} 集<span class="sr-only"> 播放</span>
            </button>
            <span v-else>{{ task.name }} · 第 {{ task.ep_sort }} 集</span>
          </h2>
          <span :class="['chip', { downloading: 'chip-pink', completed: 'chip-green', paused: 'chip-amber', failed: 'chip-red' }[task.state] || 'chip-muted']">{{ states[task.state] || task.state }}</span>
        </div>
        <progress v-if="task.state === 'downloading'" :value="task.progress" max="100" class="my-3 h-2 w-full appearance-none overflow-hidden rounded-full [&::-webkit-progress-bar]:rounded-full [&::-webkit-progress-bar]:bg-gray-700 [&::-webkit-progress-value]:rounded-full [&::-webkit-progress-value]:bg-gradient-to-r [&::-webkit-progress-value]:from-pink-400 [&::-webkit-progress-value]:to-purple-500 [&::-moz-progress-bar]:rounded-full [&::-moz-progress-bar]:bg-pink-400" :aria-label="`第 ${task.ep_sort} 集下载进度`"></progress>
        <p v-if="task.state === 'downloading'" class="text-sm text-gray-300">{{ task.progress.toFixed(1) }}% · {{ formatSpeed(task.bytes_per_second) }}</p>
        <p v-if="['paused', 'interrupted'].includes(task.state)" class="mt-2 text-sm text-gray-300">上次进度 {{ task.progress.toFixed(1) }}%，继续时将校验已完成的分块。</p>
        <p v-if="task.state === 'cloud_pending'" class="mt-2 text-sm text-gray-400">正在跟踪已有云端任务，无需重复提交。</p>
        <p v-if="task.state !== 'removed'" class="mt-2 text-sm text-gray-400">弹幕：{{ danmakuStates[task.danmaku_state] || '等待视频任务' }}<span v-if="task.danmaku_state === 'ready' && task.danmaku_count > 0"> · 已下载 {{ task.danmaku_count }} 条</span></p>
        <p v-if="task.error" class="mt-2 break-words text-sm text-red-500">{{ task.error }}</p>
        <div class="mt-3 flex flex-wrap gap-3" @click.stop>
          <button v-if="['failed', 'interrupted', 'paused', 'cancelled', 'removed'].includes(task.state)" @click="control(task, RetryDownload)" :disabled="busy[task.id]" class="btn-primary disabled:opacity-50">{{ ['cancelled', 'removed'].includes(task.state) ? '重新下载' : '重试 / 继续' }}</button>
          <button v-if="['queued', 'cloud_pending', 'downloading'].includes(task.state)" @click="control(task, PauseDownload)" :disabled="busy[task.id]" class="btn-outline disabled:opacity-50">暂停</button>
          <button v-if="!['completed', 'removed', 'cancelled', 'cancelling'].includes(task.state)" @click="control(task, CancelDownload)" :disabled="busy[task.id]" class="btn-soft disabled:opacity-50">取消并清理缓存</button>
          <button v-if="task.state === 'completed'" @click="refreshDanmaku(task)" :disabled="busy[task.id]" class="btn-soft disabled:opacity-50">重新获取弹幕</button>
        </div>
      </article>
    </div>
  </div>
</template>
<script setup>
import UaIcon from '../components/UaIcon.vue'
import { ref, onMounted, onUnmounted } from 'vue';
import { GetDownloadTasks, RetryDownload, PauseDownload, CancelDownload, RefreshEpisodeDanmaku, PlayLocalEpisode, EventsOn, isWebMode, isEventStreamConnected } from '../api.js';
const tasks = ref([]), error = ref(''), busy = ref({}), loadError = ref(''), loading = ref(true);
function formatSpeed(bytes = 0) {
  const units = ['B/s', 'KiB/s', 'MiB/s', 'GiB/s'];
  let unit = 0;
  while (bytes >= 1024 && unit < units.length - 1) { bytes /= 1024; unit++; }
  return bytes.toFixed(unit ? 1 : 0) + ' ' + units[unit];
}
const states = { queued: '排队中', cloud_pending: '云端准备中', downloading: '下载到本机', completed: '视频已就绪', removed: '本地视频已清理', failed: '失败，可重试', interrupted: '已中断，可继续', pausing: '正在暂停', paused: '已暂停，缓存已保留', cancelling: '正在取消', cancelled: '已取消' };
const danmakuStates = { preparing: '准备中', ready: '已就绪', empty: '当前分 P 有 0 条可保存弹幕', unavailable: '未获取或已跳过，可重新选择来源', interrupted: '已中断，可随下载继续或在视频就绪后重新获取' };
let generation = 0, alive = true, timer, stops = [], lastRefreshAt = 0;
// SSE pushes every change, so polling is only a fallback: slow while connected, faster while disconnected.
const POLL_TICK = 10000, CONNECTED_POLL_INTERVAL = 60000;
const hasDocument = () => typeof document !== 'undefined' && typeof document.addEventListener === 'function';
const isHidden = () => hasDocument() && document.visibilityState === 'hidden';
const mergeTask = (incoming) => {
  const existing = tasks.value.find(task => task.id === incoming.id);
  if (!existing) { tasks.value.push({ ...incoming }); return; }
  if ((incoming.revision ?? 0) <= (existing.revision ?? 0)) return;
  // Preserve row identity and position, including fields omitted at zero values.
  for (const key of Object.keys(existing)) if (!(key in incoming)) delete existing[key];
  Object.assign(existing, incoming);
};
const refresh = async () => {
  if (!alive) return;
  lastRefreshAt = Date.now();
  const request = ++generation;
  loading.value = true;
  try {
    const result = await GetDownloadTasks();
    if (alive && request === generation) {
      // Backend snapshots are initially sorted by update time. Subsequent reads
      // and live ticks update rows in place; only new IDs append to the list.
      for (const task of result || []) mergeTask(task);
      loadError.value = '';
    }
  }
  catch (err) { if (alive && request === generation) loadError.value = String(err); }
  finally { if (alive && request === generation) loading.value = false; }
};
const reconnect = () => {
  if (!alive) return;
  // A backend restart can lose revisions published only in memory after a disk
  // failure. Start a new baseline, invalidating reads from the old connection.
  tasks.value = [];
  return refresh();
};
const control = async (task, action) => {
  if (busy.value[task.id]) return;
  busy.value[task.id] = true; error.value = '';
  try { const result = await action(task.id); if (!alive) return; if (!['Success', 'Started', 'Existing', 'Completed'].includes(result)) error.value = result; else await refresh(); }
  catch (err) { if (alive) error.value = String(err); }
  finally { delete busy.value[task.id]; }
};
const refreshDanmaku = (task) => control(task, () => RefreshEpisodeDanmaku(task.subject_id, task.ep_sort));
const canPlay = (task) => !isWebMode() && task.state === 'completed';
const playTask = (task) => control(task, async () => {
  const result = await PlayLocalEpisode(task.subject_id, task.ep_sort);
  if (result === 'Error: FileMissing') {
    await refresh();
    return '本地视频已不存在，请重新下载';
  }
  return result;
});
const poll = () => {
  if (isHidden()) return;
  const interval = isEventStreamConnected() ? CONNECTED_POLL_INTERVAL : POLL_TICK;
  if (Date.now() - lastRefreshAt >= interval - 500) refresh();
};
const onVisibilityChange = () => { if (!isHidden()) refresh(); };
onMounted(() => {
  stops = [EventsOn('download-task', mergeTask), EventsOn('connection-restored', reconnect), EventsOn('resync', refresh)];
  if (hasDocument()) document.addEventListener('visibilitychange', onVisibilityChange);
  refresh(); timer = setInterval(poll, POLL_TICK);
});
onUnmounted(() => {
  alive = false; generation++; clearInterval(timer); stops.forEach(stop => stop());
  if (hasDocument()) document.removeEventListener('visibilitychange', onVisibilityChange);
});
</script>
