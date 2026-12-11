<template>
  <div class="flex h-full min-h-0 flex-col p-4 text-gray-50 sm:p-6">
    <h1 class="page-title mb-4">📖 系统日志</h1>

    <div class="min-h-0 flex-1 overflow-y-auto rounded-3xl border border-pink-400/30 bg-gray-950/80 p-3 text-left font-mono text-xs shadow-inner sm:p-5 sm:text-sm" ref="logContainer">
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
import { ref, onMounted, onUnmounted, nextTick } from 'vue';
import { EventsOn, GetLogs } from '../api';

const logs = ref([]);
const logContainer = ref(null);
const MAX_LOGS = 1000;
const BOTTOM_THRESHOLD = 48;

const trimLogs = () => {
  const overflow = logs.value.length - MAX_LOGS;
  if (overflow > 0) logs.value.splice(0, overflow);
};

const isNearBottom = () => {
  const el = logContainer.value;
  return !el || el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD;
};

const scrollToBottom = () => {
  nextTick(() => {
    if (logContainer.value) {
      logContainer.value.scrollTop = logContainer.value.scrollHeight;
    }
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
  logs.value = [];
};

const fetchHistory = async () => {
  try {
    const history = await GetLogs();
    if (history) {
      logs.value = history.slice(-MAX_LOGS);
      scrollToBottom();
    }
  } catch (e) {
    console.error("获取日志历史失败", e);
  }
};

let stopLogEvents;
onMounted(() => {
  fetchHistory();
  
  // 监听后端日志事件
  stopLogEvents = EventsOn("log-message", (data) => {
    // 先记录滚动位置：用户向上翻阅历史时不强制拉回底部
    const follow = isNearBottom();
    logs.value.push(data);
    trimLogs();
    if (follow) scrollToBottom();
  });
});
onUnmounted(() => stopLogEvents?.());
</script>
