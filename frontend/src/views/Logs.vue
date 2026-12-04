<template>
  <div class="flex h-full min-h-0 flex-col p-4 text-white sm:p-6">
    <h1 class="mb-4 text-xl font-bold sm:text-2xl">📜 系统日志</h1>
    
    <div class="min-h-0 flex-1 overflow-y-auto rounded-lg border border-gray-800 bg-gray-950 p-3 text-left font-mono text-xs shadow-inner sm:p-4 sm:text-sm" ref="logContainer" @scroll="onScroll">
      <div v-if="logs.length === 0" class="text-gray-600 text-center mt-10">暂无日志...</div>
      <div v-for="(log, index) in logs" :key="index" class="mb-1 hover:bg-gray-900 px-2 rounded">
        <span class="text-gray-500 mr-2">[{{ log.time }}]</span>
        <span :class="getLevelClass(log.level)" class="font-bold mr-2">[{{ log.level }}]</span>
        <span class="text-gray-300 break-all">{{ log.message }}</span>
      </div>
    </div>
    
    <div class="mt-4 flex justify-end">
      <button @click="clearLogs" class="min-h-[44px] rounded bg-gray-800 px-4 py-2 text-sm text-gray-300 hover:bg-gray-700">清空日志</button>
    </div>
  </div>
</template>

<script setup>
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
