<template>
  <div class="p-4 sm:p-6">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <h1 class="page-title"><UaIcon name="sakura" /> <span class="text-anime-gradient">我的追番</span> {{ isWebMode() ? '(家中电脑)' : '(本地)' }}</h1>
      <button v-if="collection.length" type="button" @click="toggleFinishedFilter" :aria-pressed="hideFinished"
              class="btn-outline min-h-[44px] px-3 py-1.5 text-sm">
        {{ hideFinished ? '显示完结' : '隐藏完结' }}<span v-if="finishedCount"> ({{ finishedCount }})</span>
      </button>
    </div>
    
    <ContinueWatching />
    <div v-if="loading" class="flex items-center gap-2 text-gray-400"><span class="sakura-spinner sakura-spinner-sm" aria-hidden="true"></span>加载中...</div>
    <div v-else-if="loadError" role="alert" class="text-red-300">{{ loadError }} <button @click="fetchCollection" class="btn-soft ml-2 min-h-[44px] px-3 py-1 text-sm">重试</button></div>
    <div v-else-if="collection.length === 0" class="empty-state">
      <div class="mascot" aria-hidden="true"></div>
      <p>你还没有正在追的番剧哦~</p>
      <p class="text-gray-400">(｡･ω･｡)</p>
      <p class="text-sm mt-2">去 <router-link to="/discovery" class="text-pink-500 hover:underline">当季新番</router-link> 看看吧！</p>
    </div>

    <div v-else-if="visibleCollection.length === 0" class="empty-state">
      <div class="mascot-sm mascot" aria-hidden="true"></div>
      完结的番剧已隐藏。点击“显示完结”可以查看。
    </div>

    <div v-else class="grid grid-cols-2 gap-3 sm:grid-cols-3 sm:gap-4 md:grid-cols-4 lg:grid-cols-5">
      <div v-for="item in visibleCollection" :key="item.subject_id" @click="showDetail(item)" class="ua-card ua-card-hover group relative cursor-pointer overflow-hidden">
        <div class="relative aspect-[2/3] overflow-hidden">
          <img loading="lazy" decoding="async" :src="proxyImg(item.image)" @error="onImgError($event, item.image)" referrerpolicy="no-referrer" class="w-full h-full object-cover transition duration-300 group-hover:scale-110"/>
          <span v-if="hasNewUpdate(item.subject_id)" aria-label="未读的番剧更新提醒" title="有未读更新，点击番剧后清除提醒"
                class="ribbon-new">NEW</span>
          <div class="absolute inset-0 flex items-center justify-center bg-gradient-to-t from-pink-600/0 to-violet-600/0 transition group-hover:from-pink-600/50 group-hover:to-violet-600/20">
            <span class="text-white opacity-0 group-hover:opacity-100 text-4xl">▶</span>
          </div>
        </div>
        <div class="p-3">
          <div class="font-bold text-gray-200 truncate text-sm" :title="item.name_cn || item.name">
            {{ item.name_cn || item.name }}
          </div>
          <div class="text-xs text-gray-500 mt-1 truncate">{{ item.name }}</div>
          <div v-if="airings[item.subject_id]?.release_status === 'FINISHED'" class="chip chip-muted mt-1">已完结</div>
          <div v-if="airings[item.subject_id]?.today_airing_at" class="chip chip-pink mt-1 whitespace-normal">
            今日预计播出 · 第 {{ airings[item.subject_id].today_episode }} 集 · {{ formatAirTime(airings[item.subject_id].today_airing_at) }}
          </div>
          <div v-else-if="airings[item.subject_id]?.next_airing_at * 1000 > Date.now()" class="chip chip-blue mt-1">
            下集预计 {{ formatAirTime(airings[item.subject_id].next_airing_at) }}
          </div>
          <div class="chip chip-violet mt-1 whitespace-normal">已看 {{ item.watched_eps?.length || 0 }} 集 · 已下载 {{ item.downloaded_eps?.length || 0 }} 集</div>
          <div class="text-xs text-gray-600 mt-1">添加于: {{ item.added_at.split(' ')[0] }}</div>
        </div>
      </div>
    </div>

    <!-- 详情弹窗 (复用 Discovery 的逻辑) -->
    <div v-if="selectedItem" role="dialog" aria-modal="true" aria-label="番剧详情" class="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-0 backdrop-blur-sm sm:p-4" @click="closeDetail()">
      <div class="ua-panel text-gray-50 h-[100dvh] w-full overflow-y-auto overscroll-contain sm:h-auto sm:max-h-[90vh] sm:max-w-4xl sm:rounded-3xl sm:border" @click.stop>
        <header class="sticky top-0 z-20 flex min-h-[60px] items-center justify-between border-b border-pink-400/20 bg-gray-900 px-4">
          <h2 class="font-bold text-gray-50">番剧详情</h2>
          <button @click="closeDetail()" aria-label="关闭详情" class="btn-icon"><UaIcon name="close" /></button>
        </header>
        <div v-if="detailLoading" class="p-10 text-center text-gray-400">
          <div class="sakura-spinner mb-4" aria-hidden="true"></div>
          <p>正在获取详细信息...</p>
        </div>
        <div v-else-if="detailError" class="p-10 text-center text-red-400">
          <p>获取失败: {{ detailError }}</p>
          <button @click="closeDetail()" class="btn-soft mt-4 min-h-[44px] px-4 py-2">关闭</button>
        </div>
        <div v-else-if="detailData" class="relative">
          <!-- 顶部大图背景 -->
          <div class="h-32 overflow-hidden relative sm:h-48">
             <img loading="lazy" decoding="async" :src="proxyImg(detailData.subject.images.large)" @error="onImgError($event, detailData.subject.images.large)" referrerpolicy="no-referrer" class="w-full object-cover opacity-30 blur-sm transform scale-110">
             <div class="absolute inset-0 bg-gradient-to-b from-transparent to-gray-900"></div>
          </div>
          
          <div class="relative -mt-10 flex flex-col items-start gap-4 px-4 pb-6 sm:-mt-20 sm:gap-6 sm:px-8 sm:pb-8 md:flex-row">
            <!-- 封面图 -->
            <div class="w-28 shrink-0 overflow-hidden rounded-2xl border-4 border-gray-800 bg-gray-800 shadow-glow sm:w-40 md:w-48">
              <img loading="lazy" decoding="async" :src="proxyImg(detailData.subject.images.large || detailData.subject.images.common)" @error="onImgError($event, detailData.subject.images.large || detailData.subject.images.common)" referrerpolicy="no-referrer" class="w-full h-auto block">
            </div>
            
            <!-- 信息区域 -->
            <div class="min-w-0 flex-1 pt-1 text-left md:pt-20">
              <h2 class="mb-1 break-words text-2xl font-bold text-gray-50 sm:text-3xl">{{ detailData.subject.name_cn || detailData.subject.name }}</h2>
              <p class="text-gray-400 text-sm mb-4">{{ detailData.subject.name }}</p>
              
              <div class="mb-6 flex flex-wrap gap-2">
                <div class="chip chip-pink">
                  评分: {{ detailData.subject.rating.score }}
                </div>
                <div class="chip chip-blue">
                  {{ detailData.subject.date }} 开播
                </div>
                <div class="chip chip-green">
                  总集数: {{ detailData.subject.total_episodes || detailData.subject.eps || '?' }}
                </div>
                <div :title="`进度来源：${detailData.progress_source || 'Bangumi'}`" class="chip chip-violet">
                  更新至: 第 {{ detailData.current_episode }} 话
                </div>
              </div>

              <div class="mb-6">
                <h3 class="text-lg font-bold text-gray-50 mb-2">简介</h3>
                <p class="text-gray-400 text-sm leading-relaxed max-h-32 overflow-y-auto pr-2">{{ detailData.subject.summary || '暂无简介' }}</p>
              </div>

              <button @click="toggleFollow" :disabled="followBusy.has(detailData.subject.id)" class="btn-outline mb-4 mr-3 min-h-[44px] px-4 text-sm">{{ detailData.is_followed ? '取消追番（保留记录）' : '追番' }}</button>
              <button @click="chooseDanmakuSource" class="btn-outline mb-4 min-h-[44px] px-4 text-sm"><UaIcon name="message" /> 选择／更换 B 站弹幕</button>

              <!-- 剧集列表预览 -->
              <div>
                <h3 class="text-lg font-bold text-gray-50 mb-3">剧集列表 <span class="text-xs font-normal text-gray-500 ml-2" v-if="isWebMode()"><span class="lg:hidden">点按集数选择下载或标记观看</span><span class="hidden lg:inline">左键下载，右键标记观看</span></span><span v-else class="text-xs font-normal text-gray-500 ml-2">左键播放/下载，右键标记观看，中键删除</span></h3>
                <div class="grid grid-cols-4 gap-2 overflow-y-auto pr-2 sm:grid-cols-4 md:max-h-40 md:grid-cols-6">
                  <div v-for="ep in detailData.episodes" :key="ep.id || ep.sort" class="flex min-w-0 gap-0.5">
                  <button type="button"
                       @click="handleEpisodeTap(ep, $event)"
                       @contextmenu.prevent="handleEpisodeContext(ep)"
                       @mousedown.middle.prevent="handleEpisodeDelete(ep)"
                       @keydown.enter.prevent="episodeAction = ep"
                       class="relative min-w-0 flex-1 flex min-h-[44px] cursor-pointer items-center justify-center truncate rounded-xl border border-transparent hover:border-pink-400 px-2 py-1.5 text-center text-sm transition-colors md:min-h-0 md:text-xs"
                       :class="getEpisodeClass(ep)"
                       :title="ep.name_cn || ep.name"
                  >
                    {{ ep.sort }}
                    <!-- 磁力链接指示器 -->
                    <div v-if="detailData.episode_magnets && detailData.episode_magnets[ep.sort]" 
                         class="absolute top-0.5 right-0.5 w-1.5 h-1.5 bg-blue-400 rounded-full shadow-sm"></div>
                    <span v-if="watched(ep)" aria-label="已观看" class="absolute left-1 top-0 text-xs"><UaIcon name="check" class="h-3 w-3" /></span>
                    <span v-if="downloaded(ep)" aria-label="已下载" class="absolute bottom-0 right-1 text-xs">↓</span>
                  </button>
                  <button @click="episodeAction = ep" :aria-label="`第 ${ep.sort} 集操作`" class="rounded-xl bg-gray-800 px-1 text-gray-300 hover:text-pink-400">⋯</button>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 磁力选择弹窗 -->
    <div v-if="showMagnetPicker" role="dialog" aria-modal="true" aria-label="磁力选择" class="fixed inset-0 z-[60] flex items-center justify-center bg-black/80 p-0 backdrop-blur-sm sm:p-4" @click.self="closeMagnetPicker">
      <div class="ua-panel flex h-[100dvh] w-full flex-col overflow-hidden sm:h-auto sm:max-h-[80vh] sm:max-w-4xl sm:rounded-3xl sm:border">
        <div class="shrink-0 border-b border-pink-400/20 p-4 sm:p-6">
          <div class="flex items-center justify-between mb-4">
            <h2 class="text-lg font-bold text-gray-50 sm:text-xl">选择磁力链接 - 第 {{ magnetPickerEp?.sort }} 集</h2>
            <button @click="closeMagnetPicker" aria-label="关闭磁力选择" class="h-11 w-11 shrink-0 text-2xl text-gray-400 hover:text-pink-400">&times;</button>
          </div>
          
          <!-- 搜索关键词输入 -->
          <div class="flex flex-col gap-2 sm:flex-row">
            <input 
              v-model="magnetSearchKeyword" 
              @keyup.enter="searchMagnetList"
              class="ua-input min-w-0 flex-1 px-4 py-2 text-base"
              placeholder="输入关键词搜索（留空使用默认）"
            />
            <button 
              @click="searchMagnetList" 
              class="btn-primary min-h-[44px] px-6 py-2"
            >
              <UaIcon name="search" /> {{ magnetSearching ? '重新搜索' : '搜索' }}
            </button>
          </div>
        </div>

        <!-- 候选列表 -->
        <div class="min-h-0 flex-1 overflow-y-auto overscroll-contain p-4 sm:p-6">
          <div v-if="magnetSearching && magnetCandidates.length === 0" class="text-center py-8 text-gray-400">
            <div class="sakura-spinner mb-2" aria-hidden="true"></div>
            <p>正在搜索...</p>
          </div>

          <div v-else-if="magnetCandidates.length === 0 && !magnetSearchError" class="empty-state">
            <div class="mascot-sm mascot" aria-hidden="true"></div>
            暂无结果，请尝试修改关键词
          </div>

          <p v-if="magnetSearching && magnetCandidates.length" role="status" class="mb-3 text-sm text-gray-400">已找到 {{ magnetCandidates.length }} 项，仍在搜索其他资源…</p>
          <p v-if="operationMessage" role="status" class="mb-3 text-sm text-amber-300">{{ operationMessage }}</p>
          <p v-if="magnetSearchError" role="alert" class="mb-3 text-sm text-red-400">{{ magnetSearchError }}</p>
          <div v-if="magnetCandidates.length" class="space-y-2">
            <div 
              v-for="item in magnetCandidates"
              :key="item.magnet"
              @click="selectMagnet(item)"
              class="ua-card ua-card-hover cursor-pointer p-4"
            >
              <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                <div class="flex-1 min-w-0">
                  <h3 class="text-gray-50 font-medium mb-2 break-words">{{ item.title }}</h3>
                  <p v-if="item.match_warning" class="mb-2 text-sm text-amber-300">{{ item.match_warning }}</p>
                  <div class="flex flex-wrap gap-3 text-xs text-gray-400">
                    <span class="chip chip-blue"><UaIcon name="package" /> {{ item.size }}</span>
                    <span class="chip chip-violet whitespace-normal break-all"><UaIcon name="user" /> {{ item.source }}</span>
                    <span class="chip chip-muted"><UaIcon name="calendar" /> {{ item.publish_date }}</span>
                  </div>
                </div>
                <button class="btn-primary min-h-[44px] shrink-0 self-end px-4 py-2 text-sm sm:ml-4 sm:self-auto">
                  选择
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div v-if="selectedItem && episodeAction" role="dialog" aria-modal="true" aria-label="剧集操作" class="fixed inset-0 z-[70] flex items-end bg-black/70" @click.self="episodeAction = null">
      <div class="ua-panel mobile-action-sheet w-full rounded-t-3xl p-4 text-left">
        <div class="mb-4 flex items-center justify-between gap-3">
          <h3 class="min-w-0 truncate text-lg font-bold text-gray-50">第 {{ episodeAction.sort }} 集 {{ episodeAction.name_cn || episodeAction.name }}</h3>
          <button @click="episodeAction = null" aria-label="关闭剧集操作" class="btn-icon"><UaIcon name="close" /></button>
        </div>
        <p v-if="!available(episodeAction)" class="rounded-xl bg-gray-800 p-3 text-center text-gray-100">暂无已播信息，可手动搜索资源</p>
        <div class="space-y-3">
          <button v-if="available(episodeAction)" @click="downloadSelectedEpisode" class="btn-primary min-h-[48px] w-full px-4">{{ detailData?.downloaded_eps?.includes(episodeAction.sort) ? (isWebMode() ? '已下载到家中电脑' : '播放本地视频') : '下载／选择资源' }}</button>
          <button v-if="!isWebMode() && downloaded(episodeAction)" @click="restartSelectedEpisode" class="btn-soft min-h-[48px] w-full px-4">从头播放</button>
          <button v-if="!isWebMode()" @click="handleEpisodeDelete(episodeAction); episodeAction = null" class="btn-soft min-h-[48px] w-full px-4 text-red-500">删除本地视频与磁力</button>
          <button @click="searchSelectedEpisode" class="btn-soft min-h-[48px] w-full px-4">手动搜索资源</button>
          <button @click="markSelectedEpisode" class="btn-soft min-h-[48px] w-full px-4 font-bold">{{ detailData?.watched_eps?.includes(episodeAction.sort) ? '取消已观看' : '标记已观看' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import UaIcon from '../components/UaIcon.vue'
import { ref, computed, onMounted, onUnmounted } from 'vue';
import { GetLocalFollows, GetFollowAirings, isWebMode, EventsOn } from '../api';
import { proxyImg } from '../utils/image';
import { useAnimeDetail } from '../composables/useAnimeDetail';
import ContinueWatching from '../components/ContinueWatching.vue';
import { rememberUpdates, hasUnreadUpdate, readUpdate } from '../utils/updateReminders';
import { readStorage, writeStorage, readStoredMap } from '../utils/storage.js';

const collection = ref([]);
const airings = ref({});
const remindersKey = 'ultimateanime-update-reminders';
const savedReminders = readStoredMap(remindersKey);
for (const [id, seenKey] of Object.entries(readStoredMap('ultimateanime-seen-updates'))) {
  if (!savedReminders[id]) savedReminders[id] = { seenKey };
}
const updateReminders = ref(savedReminders);
const saveReminders = () => writeStorage(remindersKey, JSON.stringify(updateReminders.value));
const refreshReminders = () => {
  const next = rememberUpdates(updateReminders.value, airings.value);
  if (next === updateReminders.value) return;
  updateReminders.value = next;
  saveReminders();
};
const hasNewUpdate = (id) => hasUnreadUpdate(updateReminders.value[id]);
const markUpdateRead = (id) => {
  refreshReminders();
  updateReminders.value = {
    ...updateReminders.value,
    [id]: readUpdate(updateReminders.value[id], Boolean(airings.value[id])),
  };
  saveReminders();
};
const loading = ref(true);
const loadError = ref('');
const finishedFilterKey = 'ultimateanime-hide-finished';
const hideFinished = ref(readStorage(finishedFilterKey) === 'true');
const finishedCount = computed(() => collection.value.filter(item => airings.value[item.subject_id]?.release_status === 'FINISHED').length);
const visibleCollection = computed(() => {
  const items = hideFinished.value
    ? collection.value.filter(item => airings.value[item.subject_id]?.release_status !== 'FINISHED')
    : collection.value;
  return sortCollection(items);
});
const toggleFinishedFilter = () => {
  hideFinished.value = !hideFinished.value;
  writeStorage(finishedFilterKey, String(hideFinished.value));
};

const formatAirTime = (timestamp) => new Date(timestamp * 1000).toLocaleString('zh-CN', {
  month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit'
});

const sortCollection = (items) => [...items].reverse().sort((a, b) => {
  const aUnread = hasNewUpdate(a.subject_id);
  const bUnread = hasNewUpdate(b.subject_id);
  if (aUnread !== bUnread) return aUnread ? -1 : 1;
  if (aUnread && bUnread) {
    return updateReminders.value[b.subject_id].latest.airingAt - updateReminders.value[a.subject_id].latest.airingAt;
  }
  const aToday = airings.value[a.subject_id]?.today_airing_at || 0;
  const bToday = airings.value[b.subject_id]?.today_airing_at || 0;
  if (aToday && !bToday) return -1;
  if (!aToday && bToday) return 1;
  return bToday - aToday;
});

const {
 operationMessage, toggleFollow, followBusy, chooseDanmakuSource, closeMagnetPicker, selectedItem, detailData, detailLoading, detailError, showDetail, closeDetail,
 showMagnetPicker, episodeAction, magnetPickerEp, magnetSearchKeyword, magnetSearching, magnetCandidates, magnetSearchError,
 getEpisodeClass, available, downloaded, watched, searchMagnetList, selectMagnet, handleEpisodeTap, handleEpisodeContext,
 handleEpisodeDelete, downloadSelectedEpisode, restartSelectedEpisode, markSelectedEpisode, searchSelectedEpisode,
} = useAnimeDetail(markUpdateRead, () => fetchCollection());
const onImgError = (event, originalUrl) => {
 const img = event.target;
 if (!img || !originalUrl || img.dataset.fallback === '1') return;
 img.dataset.fallback = '1'; img.src = originalUrl.replace(/^http:\/\//i, 'https://');
};

const REFRESH_INTERVAL = 60 * 60 * 1000;
let lastFetchAt = 0;
let listGeneration = 0, alive = true;
const fetchCollection = async () => {
  if (!alive) return;
  lastFetchAt = Date.now();
  const request = ++listGeneration;
  const active = () => alive && request === listGeneration;
  try {
    if (collection.value.length === 0) loading.value = true;
    loadError.value = '';
    const res = await GetLocalFollows();
    if (!active()) return;
    collection.value = res || [];
    refreshReminders();
    loading.value = false;
    try {
      const schedules = await GetFollowAirings();
      if (!active()) return;
      airings.value = schedules || {};
      refreshReminders();
    } catch (err) { if (active()) console.error('读取追番排期失败', err); }
  } catch (err) { if (active()) loadError.value = String(err); }
  finally { if (active()) loading.value = false; }
};

let stopDownloadEvents, stopPlaybackEvents, stopConnectionEvents;
let refreshTimer;
let reminderTimer;
const hasDocument = () => typeof document !== 'undefined' && typeof document.addEventListener === 'function';
const pageHidden = () => typeof document !== 'undefined' && document.visibilityState === 'hidden';
const pollCollection = () => { if (!pageHidden()) fetchCollection(); };
const pollReminders = () => { if (!pageHidden()) refreshReminders(); };
const onVisibilityChange = () => {
  if (pageHidden()) return;
  refreshReminders();
  if (Date.now() - lastFetchAt >= REFRESH_INTERVAL) fetchCollection();
};
onMounted(() => {
  fetchCollection();
  if (hasDocument()) document.addEventListener('visibilitychange', onVisibilityChange);
  stopConnectionEvents = EventsOn('connection-restored', fetchCollection);
  stopPlaybackEvents = EventsOn('playback-progress', data => {
    if (!data.marked_watched) return;
    const item = collection.value.find(item => item.subject_id === data.subject_id);
    if (item && !item.watched_eps?.includes(data.ep_sort)) item.watched_eps = [...(item.watched_eps || []), data.ep_sort];
  });
  refreshTimer = setInterval(pollCollection, REFRESH_INTERVAL);
  reminderTimer = setInterval(pollReminders, 30 * 1000);
  stopDownloadEvents = EventsOn('download-complete', (data) => {
    if (detailData.value?.subject.id === data.subject_id) {
      if (!detailData.value.downloaded_eps) detailData.value.downloaded_eps = [];
      if (!detailData.value.downloaded_eps.includes(data.ep_sort)) detailData.value.downloaded_eps.push(data.ep_sort);
    }
  });

});
onUnmounted(() => {
  alive = false; listGeneration++;
  stopConnectionEvents?.();
  clearInterval(refreshTimer);
  clearInterval(reminderTimer);
  if (hasDocument()) document.removeEventListener('visibilitychange', onVisibilityChange);
  stopDownloadEvents?.();
  stopPlaybackEvents?.();
});
</script>
