<template>
  <EmbeddedPlayer v-if="!isWebMode()" @active="playerActive = $event" />
  <div v-show="!playerActive" class="app-shell relative isolate flex h-screen h-[100dvh] min-w-0 text-gray-50 font-sans" :class="isWebMode() ? 'flex-col lg:flex-row' : 'flex-row'">
    <!-- 飘落的樱花（装饰，不可交互） -->
    <div class="sakura-layer" :class="{ 'is-paused': sakuraPaused }" aria-hidden="true">
      <span v-for="(p, i) in petals" :key="i" class="sakura-petal"
            :style="{ left: p.left, width: p.size, height: p.size, animationDuration: p.duration, animationDelay: p.delay, '--drift': p.drift }"></span>
    </div>

    <aside class="w-64 shrink-0 flex-col border-r border-gray-700/40 bg-gray-950/60 backdrop-blur-xl" :class="isWebMode() ? 'hidden lg:flex' : 'flex'">
      <div class="px-5 pt-6 pb-5 border-b border-gray-700/40">
        <div class="flex items-center gap-3">
          <div class="logo-badge relative flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl">
            <img src="./assets/logo-mark.svg" alt="" class="h-8 w-8 drop-shadow" draggable="false" />
            <span class="absolute -right-1 -top-1 text-xs text-yellow-300 animate-pulse" aria-hidden="true">✦</span>
          </div>
          <div class="min-w-0 text-left">
            <h1 class="text-anime-gradient truncate text-lg font-extrabold tracking-wide">Ultimate Anime</h1>
            <p class="truncate text-[11px] text-gray-400">今天也要好好追番哦 ♪</p>
          </div>
        </div>
      </div>

      <nav class="flex-1 space-y-1.5 overflow-y-auto p-4 text-left">
        <router-link to="/" class="nav-item group" active-class="active">
          <UaIcon name="sakura" class="nav-icon" /><span class="font-medium">我的追番</span>
        </router-link>
        <router-link to="/discovery" class="nav-item group" active-class="active">
          <UaIcon name="sparkles" class="nav-icon" /><span class="font-medium">当季新番</span>
        </router-link>
        <router-link to="/backlog" class="nav-item group" active-class="active">
          <UaIcon name="search" class="nav-icon" /><span class="font-medium">补番</span>
        </router-link>
        <router-link to="/downloads" class="nav-item group" active-class="active">
          <UaIcon name="download" class="nav-icon" /><span class="font-medium">下载任务</span>
        </router-link>
        <router-link v-if="!isWebMode()" to="/settings" class="nav-item group" active-class="active">
          <UaIcon name="settings" class="nav-icon" /><span class="font-medium">系统设置</span>
        </router-link>
        <router-link to="/logs" class="nav-item group" active-class="active">
          <UaIcon name="book" class="nav-icon" /><span class="font-medium">运行日志</span>
        </router-link>
      </nav>

      <div class="space-y-2.5 p-4">
        <button type="button" class="theme-toggle" :aria-label="isLight ? '切换到夜空主题' : '切换到樱花白主题'" @click="toggleTheme">
          <UaIcon :name="isLight ? 'moon' : 'sun'" class="h-4 w-4" />
          <span>{{ isLight ? '切换夜空模式' : '切换樱花白模式' }}</span>
        </button>
        <div class="flex items-center gap-3 rounded-2xl border border-gray-700/50 bg-gray-800/50 px-3.5 py-3 text-left">
          <div class="h-2.5 w-2.5 shrink-0 rounded-full" :class="connected ? 'bg-emerald-400 shadow-[0_0_10px_rgba(52,211,153,0.8)] animate-pulse' : 'bg-pink-400/70'"></div>
          <div class="min-w-0 flex-1">
            <p class="text-[11px] font-semibold uppercase tracking-wider text-gray-400">PikPak</p>
            <p class="truncate text-xs text-gray-200" :title="pikpakStatus">{{ connected ? '已连接 (｡•̀ᴗ-)✧' : '下载时连接 (´-ω-`)' }}</p>
          </div>
        </div>
      </div>
    </aside>

    <header v-if="isWebMode()" class="mobile-header flex shrink-0 items-center justify-between gap-3 border-b border-gray-700/40 bg-gray-950/70 px-4 py-3 backdrop-blur-md lg:hidden">
      <div class="flex min-w-0 items-center gap-2.5">
        <div class="logo-badge flex h-8 w-8 shrink-0 items-center justify-center rounded-xl"><img src="./assets/logo-mark.svg" alt="" class="h-6 w-6 drop-shadow" draggable="false" /></div>
        <span class="text-anime-gradient truncate font-extrabold">Ultimate Anime</span>
      </div>
      <div class="flex shrink-0 items-center gap-1">
        <span class="text-xs" :class="connected ? 'text-emerald-300' : 'text-gray-400'">
          <span aria-hidden="true">●</span> {{ connected ? '已连接' : '下载时连接' }}
        </span>
        <button type="button" class="flex h-11 w-11 items-center justify-center rounded-full text-lg" :aria-label="isLight ? '切换到夜空主题' : '切换到樱花白主题'" @click="toggleTheme">
          <UaIcon :name="isLight ? 'moon' : 'sun'" class="h-5 w-5" />
        </button>
      </div>
    </header>

    <DanmakuPicker />
    <main class="min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain">
      <NextPlaybackBanner v-if="!isWebMode()" />
      <router-view v-slot="{ Component }">
        <transition name="page" mode="out-in">
          <component :is="Component" />
        </transition>
      </router-view>
    </main>

    <nav v-if="isWebMode()" class="mobile-nav grid shrink-0 grid-cols-5 border-t border-gray-700/40 bg-gray-950/80 backdrop-blur-md lg:hidden" aria-label="主导航">
      <router-link to="/" class="mobile-nav-item" active-class="active">
        <UaIcon name="sakura" class="h-6 w-6" /><span>追番</span>
      </router-link>
      <router-link to="/discovery" class="mobile-nav-item" active-class="active">
        <UaIcon name="sparkles" class="h-6 w-6" /><span>新番</span>
      </router-link>
      <router-link to="/backlog" class="mobile-nav-item" active-class="active">
        <UaIcon name="search" class="h-6 w-6" /><span>补番</span>
      </router-link>
      <router-link to="/downloads" class="mobile-nav-item" active-class="active">
        <UaIcon name="download" class="h-6 w-6" /><span>任务</span>
      </router-link>
      <router-link to="/logs" class="mobile-nav-item" active-class="active">
        <UaIcon name="book" class="h-6 w-6" /><span>日志</span>
      </router-link>
    </nav>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { EventsOn, GetPikPakStatus, isWebMode } from './api'
import { useTheme } from './composables/useTheme.js'
import DanmakuPicker from './components/DanmakuPicker.vue'
import NextPlaybackBanner from './components/NextPlaybackBanner.vue'
import EmbeddedPlayer from './components/EmbeddedPlayer.vue'
import UaIcon from './components/UaIcon.vue'

const pikpakStatus = ref("未登录")
const playerActive = ref(false)
const connected = computed(() => pikpakStatus.value === 'Success')
const { isLight, toggleTheme } = useTheme()

// 樱花瓣参数固定生成，避免每次渲染跳动
const petals = Array.from({ length: 12 }, (_, i) => {
  const seed = (n) => ((i + 1) * n) % 100
  return {
    left: `${seed(37)}%`,
    size: `${8 + (seed(13) % 9)}px`,
    duration: `${12 + (seed(17) % 10)}s`,
    delay: `-${seed(23) % 18}s`,
    drift: `${(seed(29) % 2 ? 1 : -1) * (30 + (seed(11) % 60))}px`,
  }
})

// 状态代数：事件推送或新请求会使旧请求的返回失效，避免慢请求覆盖最新状态
let statusGeneration = 0
const checkStatus = async () => {
  const request = ++statusGeneration;
  try {
    const status = await GetPikPakStatus();
    if (request === statusGeneration) pikpakStatus.value = status;
  } catch (e) {
    if (request === statusGeneration) console.error(e);
  }
}

// 页面隐藏时暂停樱花动画，节省 GPU
const sakuraPaused = ref(false)
const onVisibilityChange = () => {
  sakuraPaused.value = typeof document !== 'undefined' && document.visibilityState === 'hidden';
}

let stopStatusEvents;
onMounted(() => {
  checkStatus();
  // 监听状态变化
  stopStatusEvents = EventsOn("pikpak-status", (status) => {
    statusGeneration++;
    pikpakStatus.value = status;
  });
  if (typeof document !== 'undefined') {
    onVisibilityChange();
    document.addEventListener('visibilitychange', onVisibilityChange);
  }
})
onUnmounted(() => {
  statusGeneration++;
  stopStatusEvents?.();
  if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onVisibilityChange);
})
</script>

<style>
/* Logo 徽章：樱粉→薰衣草渐变 */
.logo-badge {
  background: linear-gradient(135deg, #ff77b7 0%, #f4509c 45%, #a855f7 100%);
  box-shadow: 0 6px 18px -4px rgba(244, 80, 156, 0.6), inset 0 1px 0 rgba(255, 255, 255, 0.35);
}

/* 侧栏导航（颜色走主题变量） */
.nav-item {
  position: relative;
  display: flex;
  align-items: center;
  padding: 11px 14px;
  border-radius: 14px;
  color: rgb(var(--g-400));
  text-decoration: none;
  transition: background-color .2s, color .2s, transform .2s, box-shadow .2s;
}
.nav-icon {
  margin-right: 12px;
  width: 1.25rem;
  height: 1.25rem;
  transition: transform .25s cubic-bezier(.34, 1.56, .64, 1);
}
.nav-item:hover {
  background-color: rgb(var(--g-700) / .45);
  color: rgb(var(--g-50));
  transform: translateX(2px);
}
.nav-item:hover .nav-icon { transform: scale(1.2) rotate(-8deg); }
.nav-item.active {
  color: #fff;
  font-weight: 700;
  background: linear-gradient(135deg, #db2777, #be185d 50%, #9333ea);
  box-shadow: 0 0 0 1px rgba(255, 200, 227, 0.35), 0 10px 24px -8px rgba(236, 72, 153, 0.7);
}
.nav-item.active::after {
  content: "✦";
  position: absolute;
  right: 14px;
  font-size: 0.75rem;
  color: #fff7c2;
  text-shadow: 0 0 6px rgba(255, 247, 194, 0.9);
}

.theme-toggle {
  display: flex;
  width: 100%;
  align-items: center;
  gap: .5rem;
  border-radius: 14px;
  border: 1px solid rgb(var(--g-700) / .6);
  background: rgb(var(--g-800) / .5);
  padding: .55rem .85rem;
  font-size: .75rem;
  font-weight: 600;
  color: rgb(var(--g-300));
  transition: border-color .2s, color .2s;
}
.theme-toggle:hover { border-color: rgba(255, 119, 183, .6); color: rgb(var(--g-50)); }

.mobile-header { padding-top: max(0.75rem, env(safe-area-inset-top)); }
.mobile-nav { padding-bottom: env(safe-area-inset-bottom); }
.mobile-nav-item {
  display: flex;
  min-height: 3.5rem;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 0.125rem;
  color: rgb(var(--g-400));
  font-size: 0.75rem;
  text-decoration: none;
  transition: color .2s, transform .2s;
}
.mobile-nav-item.active { color: rgb(var(--accent-text)); font-weight: bold; transform: translateY(-2px); }

/* 页面切换：轻微上浮淡入 */
.page-enter-active, .page-leave-active {
  transition: opacity .22s ease, transform .22s ease;
}
.page-enter-from { opacity: 0; transform: translateY(8px); }
.page-leave-to { opacity: 0; transform: translateY(-4px); }

@media (prefers-reduced-motion: reduce) {
  .page-enter-active, .page-leave-active { transition: opacity .15s ease; }
  .page-enter-from, .page-leave-to { transform: none; }
  .nav-item:hover, .mobile-nav-item.active { transform: none; }
}
</style>
