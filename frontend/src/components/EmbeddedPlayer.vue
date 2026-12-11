<template>
  <section v-if="title" class="fixed inset-0 z-50 bg-black text-white" aria-label="内嵌播放器">
    <!-- Match playerToolbarHeight on the native video surface. -->
    <header class="flex h-14 items-center gap-3 border-b border-pink-400/30 bg-[#1b1631] px-4">
      <button type="button" :disabled="stopping" class="shrink-0 rounded-full bg-gradient-to-r from-pink-500 to-purple-500 px-4 py-1.5 text-white shadow hover:brightness-110 disabled:opacity-50" @click="stop">返回</button>
      <h1 :title="title" class="min-w-0 flex-1 truncate font-medium text-white">{{ title }}</h1>
      <p v-if="error" role="alert" class="truncate text-sm text-red-300">{{ error }}</p>
      <button type="button" class="shrink-0 rounded-full bg-gradient-to-r from-pink-500 to-purple-500 px-4 py-1.5 text-white shadow hover:brightness-110" title="按 Esc 退出全屏" @click="fullscreen">全屏</button>
    </header>
  </section>
</template>

<script setup>
import { onMounted, onUnmounted, ref } from 'vue';
import { EventsOn, GetEmbeddedPlayback, StopEmbeddedPlayback, ToggleEmbeddedFullscreen } from '../api.js';

const emit = defineEmits(['active']);
const title = ref(''), stopping = ref(false), error = ref('');
let unsubscribe, eventReceived = false, mounted = false;

function update(value) {
  title.value = value;
  stopping.value = false;
  error.value = '';
  emit('active', Boolean(value));
}

async function stop() {
  stopping.value = true;
  try { await StopEmbeddedPlayback(); }
  catch (err) { error.value = String(err); stopping.value = false; }
}

async function fullscreen() {
  try { await ToggleEmbeddedFullscreen(); }
  catch (err) { error.value = String(err); }
}

onMounted(async () => {
  mounted = true;
  unsubscribe = EventsOn('embedded-playback', value => {
    eventReceived = true;
    update(value);
  });
  try {
    const value = await GetEmbeddedPlayback();
    if (mounted && !eventReceived) update(value);
  } catch (err) { console.error(err); }
});
onUnmounted(() => { mounted = false; unsubscribe?.(); });
</script>
