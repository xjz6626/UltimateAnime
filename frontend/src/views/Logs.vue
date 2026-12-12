<template>
  <div class="flex h-full min-h-0 flex-col p-4 text-gray-50 sm:p-6">
    <h1 class="page-title mb-4"><UaIcon name="book" /> <span class="text-anime-gradient">运行日志</span></h1>

    <div class="min-h-0 flex-1 overflow-y-auto rounded-[1.25rem] border border-gray-700/60 bg-gray-950/80 p-3 text-left font-mono text-xs shadow-inner sm:p-5 sm:text-sm" ref="logContainer" @scroll="onScroll">
      <div v-if="logs.length === 0" class="empty-state mt-6"><span class="mascot-sm" aria-hidden="true"></span><p>暂无日志...</p></div>
      <div v-for="(log, index) in logs" :key="index" class="mb-1 flex flex-wrap items-center gap-x-2 rounded-lg px-2 py-0.5 hover:bg-pink-500/10">
        <span class="text-gray-500">[{{ log.time }}]</span>
        <span :class="['chip', { INFO: 'chip-blue', WARN: 'chip-amber', ERROR: 'chip-red', SUCCESS: 'chip-green' }[log.level] || 'chip-muted']" class="font-bold">[{{ log.level }}]</span>
        <span class="min-w-0 break-all text-gray-300">{{ log.message }}</span>
      </div>
    </div>

    <div class="mt-4 flex justify-end">
      <button @click="clearLogs" class="btn-soft min-h-[44px]">清空日志</button>
    </div>
  </div>
</template>

<script setup>
import UaIcon from '../components/UaIcon.vue'
import { ref, onMounted, onUnmounted, nextTick } from 'vue';
import { EventsOn, GetLogs } from '../api';
import { MAX_LOGS, mergeLogHistory } from '../utils/logs.js';

const logs = ref([]);
const logContainer = ref(null);
let alive = true, generation = 0, loadingHistory = true, buffered = [], scrollPending = false, followBottom = true;
const nearBottom = () => {
  const container = logContainer.value;
  return !container || container.scrollHeight - container.scrollTop - container.clientHeight <= 64;
};
const onScroll = () => { followBottom = nearBottom(); };
const replaceLogs = (entries) => {
  followBottom = nearBottom();
  logs.value = entries.slice(-MAX_LOGS);
  if (!followBottom || scrollPending) return;
  scrollPending = true;
  nextTick(() => {
    scrollPending = false;
    if (alive && followBottom && logContainer.value) logContainer.value.scrollTop = logContainer.value.scrollHeight;
  });
};

const getLevelClass = (level) => {
  switch (level) {
    case 'INFO': return 'text-blue-400';
    case 'WARN': return 'text-yellow-400';
    case 'ERROR': return 'text-red-500';
    case 'SUCCESS': return 'text-green-400';
    default: return 'text-gray-400';
  }
};

const clearLogs = () => {
  generation++; loadingHistory = false; buffered = [];
  replaceLogs([]);
};

const fetchHistory = async () => {
  const request = ++generation;
  let history = [];
  try {
    history = await GetLogs() || [];
  } catch (e) {
    console.error("获取日志历史失败", e);
  }
  if (!alive || request !== generation) return;
  loadingHistory = false;
  replaceLogs(mergeLogHistory(history, buffered));
  buffered = [];
};

let stopLogEvents;
onMounted(() => {
  stopLogEvents = EventsOn("log-message", (data) => {
    if (loadingHistory) { buffered.push(data); if (buffered.length > MAX_LOGS) buffered.shift(); }
    else replaceLogs([...logs.value, data]);
  });
  fetchHistory();
});
onUnmounted(() => { alive = false; generation++; buffered = []; stopLogEvents?.(); });
</script>
