<template>
  <aside v-if="pending || error" class="sticky top-0 z-40 flex flex-wrap items-center gap-3 border-b border-pink-400/40 bg-gradient-to-r from-pink-500/25 via-purple-500/20 to-indigo-500/25 p-4 text-gray-50 backdrop-blur-md" aria-live="polite">
    <UaIcon name="music" class="h-6 w-6 text-pink-400" />
    <span v-if="pending" class="font-medium">{{ remaining }} 秒后播放第 {{ pending.ep_sort }} 集</span>
    <span v-if="error" role="alert" class="text-red-500">{{ error }}</span>
    <div class="ml-auto flex gap-2">
      <button v-if="pending" @click="cancel" :disabled="busy" class="btn-soft disabled:opacity-50">取消自动播放</button>
      <button v-else @click="error = ''" class="btn-soft">关闭</button>
    </div>
  </aside>
</template>
<script setup>
import UaIcon from './UaIcon.vue'
import { ref, computed, watch, onMounted, onUnmounted } from 'vue';
import { EventsOn, GetNextPlayback, CancelNextPlayback } from '../api.js';
const pending = ref(null), error = ref(''), busy = ref(false), now = ref(Date.now());
const remaining = computed(() => Math.max(0, Math.ceil((Date.parse(pending.value?.starts_at) - now.value) / 1000)));
let generation = 0, alive = true, timer, stops = [];
// The countdown ticks only while a next episode is pending; idle banners keep no timer.
const stopTimer = () => { if (timer) { clearInterval(timer); timer = undefined; } };
const startTimer = () => {
  if (timer || !alive) return;
  now.value = Date.now();
  timer = setInterval(() => { now.value = Date.now(); }, 1000);
};
watch(pending, (value) => { value ? startTimer() : stopTimer(); });
const cancel = async () => {
  const requested = pending.value;
  generation++; busy.value = true;
  try { await CancelNextPlayback(); if (alive) { if (pending.value === requested) pending.value = null; error.value = ''; } }
  catch (err) { if (alive) error.value = String(err); }
  finally { busy.value = false; }
};
onMounted(async () => {
  stops = [EventsOn('playback-next', value => { generation++; pending.value = value; now.value = Date.now(); }), EventsOn('playback-error', value => { error.value = value; })];
  const request = ++generation;
  try { const value = await GetNextPlayback(); if (alive && request === generation) pending.value = value; }
  catch (err) { if (alive) error.value = String(err); }
});
onUnmounted(() => { alive = false; generation++; stopTimer(); stops.forEach(stop => stop()); });
</script>
