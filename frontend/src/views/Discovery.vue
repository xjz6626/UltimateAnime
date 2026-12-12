<template>
  <div class="p-4 sm:p-6">
    <h1 class="page-title mb-4 text-gray-50"><UaIcon name="sparkles" /> <span class="text-anime-gradient">当季新番</span></h1>
    
    <div v-if="loading" class="text-gray-300">
      <p class="flex items-center gap-2"><span class="sakura-spinner sakura-spinner-sm" aria-hidden="true"></span>正在加载新番列表...</p>
      <div class="mt-6 grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
        <div v-for="i in 6" :key="i" class="skeleton h-32"></div>
      </div>
    </div>
    
    <div v-else-if="error" class="text-red-400">
      <p>加载失败: {{ error }}</p>
      <button @click="fetchCalendar" class="btn-primary mt-2 min-h-[44px] px-4 py-2 text-sm">重试</button>
    </div>
    
    <div v-else class="space-y-6 pb-10">
      <!-- 星期导航栏 -->
      <div ref="weekdayNav" class="flex gap-3 overflow-x-auto overscroll-x-contain px-2 pb-3 pt-2">
        <button
          v-for="(day, index) in sortedCalendar"
          :key="day.weekday.id"
          @click="selectDay(day.weekday.id)"
          :data-weekday-id="day.weekday.id"
          class="day-sticker min-h-[44px] shrink-0"
          :class="{ 'is-active': activeDayId === day.weekday.id, 'is-today': todayId === day.weekday.id }"
          :style="{ '--tilt': ['-2deg', '1.5deg', '-1deg', '2.5deg', '-2.5deg', '1deg', '-1.5deg'][index % 7] }"
        >
          {{ day.weekday.cn }}
        </button>
      </div>

      <!-- 番剧列表 -->
      <div v-if="activeDayData" class="animate-fade-in">
        <div v-if="!activeDayData.items.length" class="empty-state">
          <div class="mascot-sm mascot" aria-hidden="true"></div>
          <p>当天暂无放送安排</p>
        </div>
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 sm:gap-4 lg:grid-cols-3 xl:grid-cols-4">
          <div v-for="item in activeDayData.items" :key="item.id" @click="showDetail(item)" class="ua-card ua-card-hover group p-3 text-left">
            <div class="flex gap-3">
              <div class="relative h-28 w-20 shrink-0 overflow-hidden rounded-xl bg-gray-700">
                 <img v-if="item.images" :src="proxyImg(item.images.common || item.images.medium)" @error="onImgError($event, item.images.common || item.images.medium)" referrerpolicy="no-referrer" class="w-full h-full object-cover group-hover:scale-110 transition duration-300" loading="lazy" />
                 <div class="absolute right-1 top-1 rounded-full bg-gradient-to-r from-pink-600 to-violet-600 px-1.5 py-0.5 text-[10px] font-bold text-white shadow-glow" v-if="item.rating && item.rating.score >= 8">
                   <UaIcon name="star" class="h-3 w-3" /> {{ item.rating.score }}
                 </div>
              </div>
              <div class="flex min-w-0 flex-1 flex-col justify-between gap-2 py-1">
                <div>
                  <h3 class="mb-1 truncate text-sm font-bold leading-tight text-gray-50" :title="item.name_cn || item.name">{{ item.name_cn || item.name }}</h3>
                  <p class="text-xs text-gray-400 truncate" :title="item.name">{{ item.name }}</p>
                  <span v-if="item.followed_continuation || item.next_quarter_continuation" class="chip chip-amber mt-1 inline-block whitespace-normal px-2 py-0.5 text-[10px]">
                    {{ item.next_quarter_continuation ? '已追·下季度续播' : '已追·跨季续播' }}<span v-if="item.next_airing_at * 1000 > Date.now()"> · 下集预计 {{ formatAirTime(item.next_airing_at) }}</span>
                  </span>
                </div>
                
                <div class="space-y-2">
                  <div class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 text-xs text-gray-400">
                     <span>{{ item.air_date }}</span>
                     <span v-if="item.collection" class="chip chip-pink px-2 py-0.5 text-[10px]">{{ item.collection.doing || 0 }}人在追</span>
                  </div>
                  
                  <!-- 追番按钮 -->
                  <button 
                    @click.stop="toggleCollection(item)"
                    :disabled="followBusy.has(item.id)"
                    class="min-h-[44px] w-full py-1.5 text-sm sm:min-h-0 sm:text-xs"
                    :class="item.is_collected ? 'btn-soft enabled:hover:border-red-400/60 enabled:hover:bg-red-500/10 enabled:hover:text-red-500' : 'btn-primary'"
                  >
                    <span v-if="item.is_collected" class="inline-flex items-center gap-1"><UaIcon name="heart-fill" /> 已追番</span>
                    <span v-else class="inline-flex items-center gap-1"><UaIcon name="heart" /> 追番</span>
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
      <div v-else class="empty-state">
        <div class="mascot" aria-hidden="true"></div>
        <p>暂无新番日历数据</p>
      </div>
    </div>

    <!-- 详情弹窗 -->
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
             <img :src="proxyImg(detailData.subject.images.large)" @error="onImgError($event, detailData.subject.images.large)" referrerpolicy="no-referrer" class="w-full object-cover opacity-30 blur-sm transform scale-110">
             <div class="absolute inset-0 bg-gradient-to-b from-transparent to-gray-900"></div>
          </div>
          
          <div class="relative -mt-10 flex flex-col items-start gap-4 px-4 pb-6 sm:-mt-20 sm:gap-6 sm:px-8 sm:pb-8 md:flex-row">
            <!-- 封面图 -->
            <div class="w-28 shrink-0 overflow-hidden rounded-2xl border-4 border-gray-800 bg-gray-800 shadow-glow sm:w-40 md:w-48">
              <img :src="proxyImg(detailData.subject.images.large || detailData.subject.images.common)" @error="onImgError($event, detailData.subject.images.large || detailData.subject.images.common)" referrerpolicy="no-referrer" class="w-full h-auto block">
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
                <h3 class="mb-2 text-lg font-bold text-gray-50">简介</h3>
                <p class="text-gray-400 text-sm leading-relaxed max-h-32 overflow-y-auto pr-2">{{ detailData.subject.summary || '暂无简介' }}</p>
              </div>

              <button @click="toggleFollow" :disabled="followBusy.has(detailData.subject.id)" class="mb-4 mr-3 min-h-[44px] px-4 text-sm" :class="detailData.is_followed ? 'btn-soft' : 'btn-primary'">{{ detailData.is_followed ? '取消追番（保留记录）' : '追番' }}</button>
              <button @click="chooseDanmakuSource" class="btn-outline mb-4 min-h-[44px] px-4 text-sm"><UaIcon name="message" /> 选择／更换 B 站弹幕</button>

              <!-- 剧集列表预览 -->
              <div>
                <h3 class="mb-3 text-lg font-bold text-gray-50">剧集列表 <span class="text-xs font-normal text-gray-500 ml-2" v-if="isWebMode()"><span class="lg:hidden">点按集数选择下载或标记观看</span><span class="hidden lg:inline">左键下载，右键标记观看</span></span><span v-else class="text-xs font-normal text-gray-500 ml-2">左键播放/下载，右键标记观看，中键删除</span></h3>
                <div class="grid grid-cols-4 gap-2 overflow-y-auto pr-2 sm:grid-cols-4 md:max-h-40 md:grid-cols-6">
                  <div v-for="ep in detailData.episodes" :key="ep.id || ep.sort" class="flex min-w-0 gap-0.5">
                  <button type="button"
                       @click="handleEpisodeTap(ep, $event)"
                       @contextmenu.prevent="handleEpisodeContext(ep)"
                       @mousedown.middle.prevent="handleEpisodeDelete(ep)"
                       @keydown.enter.prevent="episodeAction = ep"
                       class="relative flex aspect-square min-h-[44px] min-w-0 max-w-[44px] flex-1 cursor-pointer items-center justify-center truncate rounded-xl border border-transparent px-2 text-center text-sm font-bold transition-colors hover:border-sakura-400 md:min-h-0 md:text-xs"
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
                  <button @click="episodeAction = ep" :aria-label="`第 ${ep.sort} 集操作`" class="btn-soft px-1">⋯</button>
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
        <div class="shrink-0 border-b border-gray-700/60 p-4 sm:p-6">
          <div class="flex items-center justify-between mb-4">
            <h2 class="text-lg font-bold text-gray-50 sm:text-xl">选择磁力链接 - 第 {{ magnetPickerEp?.sort }} 集</h2>
            <button @click="closeMagnetPicker" aria-label="关闭磁力选择" class="btn-soft h-11 w-11 shrink-0 rounded-full text-2xl">&times;</button>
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

          <div v-else-if="magnetCandidates.length === 0 && !magnetSearchError" class="text-center py-8 text-gray-400">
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
              class="ua-card ua-card-hover p-4 text-left"
            >
              <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                <div class="flex-1 min-w-0">
                  <h3 class="mb-2 break-words font-medium text-gray-50">{{ item.title }}</h3>
                  <p v-if="item.match_warning" class="mb-2 text-sm text-amber-300">{{ item.match_warning }}</p>
                  <div class="flex flex-wrap gap-2">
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
      <div class="ua-panel mobile-action-sheet w-full rounded-t-2xl border-t p-4 text-left">
        <div class="mb-4 flex items-center justify-between gap-3">
          <h3 class="min-w-0 truncate text-lg font-bold text-gray-50">第 {{ episodeAction.sort }} 集 {{ episodeAction.name_cn || episodeAction.name }}</h3>
          <button @click="episodeAction = null" aria-label="关闭剧集操作" class="btn-icon"><UaIcon name="close" /></button>
        </div>
        <p v-if="!available(episodeAction)" class="mb-3 rounded-xl bg-gray-800 p-3 text-center text-gray-100">暂无已播信息，可手动搜索资源</p>
        <div class="space-y-3">
          <button v-if="available(episodeAction)" @click="downloadSelectedEpisode" class="btn-primary min-h-[48px] w-full px-4">{{ detailData?.downloaded_eps?.includes(episodeAction.sort) ? (isWebMode() ? '已下载到家中电脑' : '播放本地视频') : '下载／选择资源' }}</button>
          <button v-if="!isWebMode() && downloaded(episodeAction)" @click="restartSelectedEpisode" class="btn-soft min-h-[48px] w-full px-4 text-gray-100">从头播放</button>
          <button v-if="!isWebMode()" @click="handleEpisodeDelete(episodeAction); episodeAction = null" class="btn-soft min-h-[48px] w-full px-4 text-red-300 enabled:hover:border-red-400/60 enabled:hover:bg-red-500/10 enabled:hover:text-red-500">删除本地视频与磁力</button>
          <button @click="searchSelectedEpisode" class="btn-outline min-h-[48px] w-full px-4">手动搜索资源</button>
          <button @click="markSelectedEpisode" class="btn-soft min-h-[48px] w-full px-4 text-gray-100">{{ detailData?.watched_eps?.includes(episodeAction.sort) ? '取消已观看' : '标记已观看' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import UaIcon from '../components/UaIcon.vue'
import { ref, onMounted, onUnmounted, computed, nextTick } from 'vue';
import { GetBangumiCalendar, GetLocalFollows, EventsOn, isWebMode } from '../api.js';
import { proxyImg } from '../utils/image.js';
import { useAnimeDetail } from '../composables/useAnimeDetail.js';
import { toggleSubjectFollow } from '../composables/useFollowToggle.js';

const calendar = ref([]);
const formatAirTime = (timestamp) => new Date(timestamp * 1000).toLocaleString('zh-CN', {
  month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit'
});
const localFollows = ref([]); // 本地追番列表
const loading = ref(true);
const error = ref('');
const todayId = computed(() => {
  const d = new Date().getDay();
  return d === 0 ? 7 : d;
});
const activeDayId = ref(todayId.value);
const weekdayNav = ref(null);

const scrollToActiveDay = async () => {
  await nextTick();
  const nav = weekdayNav.value;
  const button = nav?.querySelector(`[data-weekday-id="${activeDayId.value}"]`);
  if (!button) return;
  const offset = button.getBoundingClientRect().left - nav.getBoundingClientRect().left + nav.scrollLeft;
  nav.scrollTo({ left: offset - (nav.clientWidth - button.clientWidth) / 2, behavior: 'smooth' });
};
const selectDay = (id) => {
  activeDayId.value = id;
  scrollToActiveDay();
};

const {
 operationMessage, toggleFollow, followBusy, chooseDanmakuSource, closeMagnetPicker, selectedItem, detailData, detailLoading, detailError, showDetail, closeDetail,
 showMagnetPicker, episodeAction, magnetPickerEp, magnetSearchKeyword, magnetSearching, magnetCandidates, magnetSearchError,
 getEpisodeClass, available, downloaded, watched, searchMagnetList, selectMagnet, handleEpisodeTap, handleEpisodeContext,
 handleEpisodeDelete, downloadSelectedEpisode, restartSelectedEpisode, markSelectedEpisode, searchSelectedEpisode,
} = useAnimeDetail(undefined, () => fetchCalendar());
const onImgError = (event, originalUrl) => {
 const img = event.target;
 if (!img || !originalUrl || img.dataset.fallback === '1') return;
 img.dataset.fallback = '1'; img.src = originalUrl.replace(/^http:\/\//i, 'https://');
};

// 排序后的日历数据
const sortedCalendar = computed(() => {
  return [...calendar.value].sort((a, b) => a.weekday.id - b.weekday.id);
});

// 当前选中的星期数据
const activeDayData = computed(() => {
  if (!calendar.value) return null;
  const day = calendar.value.find(d => d.weekday.id === activeDayId.value);
  if (!day) return null;

  // 注入 is_collected 状态
  const itemsWithStatus = (day.items || []).map(item => {
    const isFollowed = localFollows.value.some(f => f.subject_id === item.id);
    return { ...item, is_collected: isFollowed };
  });

  return { ...day, items: itemsWithStatus };
});

let listGeneration = 0, alive = true;
const fetchCalendar = async () => {
  if (!alive) return;
  const request = ++listGeneration;
  const active = () => alive && request === listGeneration;
  try {
    loading.value = true;
    error.value = '';
    
    // 并行获取日历和本地追番列表
    const [calRes, followRes] = await Promise.all([
        GetBangumiCalendar(),
        GetLocalFollows()
    ]);

    if (!active()) return;
    if (followRes) {
        localFollows.value = followRes;
    }

    if (calRes) {
        calendar.value = calRes;
        if (!calRes.find(d => d.weekday.id === activeDayId.value) && calRes.length > 0) {
            activeDayId.value = calRes[0].weekday.id;
        }
    }
  } catch (err) {
    if (active()) error.value = String(err);
  } finally {
    if (active()) { loading.value = false; scrollToActiveDay(); }
  }
};

const toggleCollection = async (item) => {
  try {
    await toggleSubjectFollow(item, item.is_collected, async target => {
      if (!alive) return;
      listGeneration++; // Invalidate reads started before this mutation committed.
      localFollows.value = localFollows.value.filter(f => f.subject_id !== item.id);
      if (target) localFollows.value.push({ ...item, subject_id: item.id });
      if (detailData.value?.subject.id === item.id) detailData.value.is_followed = target;
      await fetchCalendar();
    });
  } catch (err) { if (alive) alert('错误: ' + err); }
};

let stopDownloadEvents, stopConnectionEvents;
let refreshTimer;
onMounted(() => {
  fetchCalendar();
  stopConnectionEvents = EventsOn('connection-restored', fetchCalendar);
  refreshTimer = setInterval(fetchCalendar, 60 * 60 * 1000);

  // 监听下载完成事件，实时更新 UI
  stopDownloadEvents = EventsOn("download-complete", (data) => {
      console.log("收到下载完成事件:", data);
      // data: { subject_id, ep_sort, path }
      
      // 如果当前正在查看该番剧详情，更新详情数据
      if (detailData.value && detailData.value.subject.id === data.subject_id) {
          if (!detailData.value.downloaded_eps) {
              detailData.value.downloaded_eps = [];
          }
          if (!detailData.value.downloaded_eps.includes(data.ep_sort)) {
              detailData.value.downloaded_eps.push(data.ep_sort);
          }
      }
  });

});
onUnmounted(() => {
    alive = false; listGeneration++;
    stopConnectionEvents?.();
    clearInterval(refreshTimer);
    stopDownloadEvents?.();
  });
</script>

<style scoped>
.animate-fade-in {
  animation: fadeIn 0.3s ease-out;
}

@keyframes fadeIn {
  from { opacity: 0; transform: translateY(5px); }
  to { opacity: 1; transform: translateY(0); }
}
</style>
