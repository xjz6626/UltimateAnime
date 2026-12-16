<template>
    <div v-if="d.selectedItem" role="dialog" aria-modal="true" aria-label="番剧详情" class="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-0 backdrop-blur-sm sm:p-4" @click="d.closeDetail()">
      <div class="ua-panel text-gray-50 h-[100dvh] w-full overflow-y-auto overscroll-contain sm:h-auto sm:max-h-[90vh] sm:max-w-4xl sm:rounded-3xl sm:border" @click.stop>
        <header class="sticky top-0 z-20 flex min-h-[60px] items-center justify-between border-b border-pink-400/20 bg-gray-900 px-4">
          <h2 class="font-bold text-gray-50">番剧详情</h2>
          <button @click="d.closeDetail()" aria-label="关闭详情" class="btn-icon"><UaIcon name="close" /></button>
        </header>
        <div v-if="d.detailLoading" class="p-10 text-center text-gray-400">
          <div class="sakura-spinner mb-4" aria-hidden="true"></div>
          <p>正在获取详细信息...</p>
        </div>
        <div v-else-if="d.detailError" class="p-10 text-center text-red-400">
          <p>获取失败: {{ d.detailError }}</p>
          <button @click="d.closeDetail()" class="btn-soft mt-4 min-h-[44px] px-4 py-2">关闭</button>
        </div>
        <div v-else-if="d.detailData" class="relative">
          <!-- 顶部大图背景 -->
          <div class="h-32 overflow-hidden relative sm:h-48">
             <img :src="proxyImg(d.detailData.subject.images.large)" @error="onImgError($event, d.detailData.subject.images.large)" referrerpolicy="no-referrer" class="w-full object-cover opacity-30 blur-sm transform scale-110">
             <div class="absolute inset-0 bg-gradient-to-b from-transparent to-gray-900"></div>
          </div>
          
          <div class="relative -mt-10 flex flex-col items-start gap-4 px-4 pb-6 sm:-mt-20 sm:gap-6 sm:px-8 sm:pb-8 md:flex-row">
            <!-- 封面图 -->
            <div class="w-28 shrink-0 overflow-hidden rounded-2xl border-4 border-gray-800 bg-gray-800 shadow-glow sm:w-40 md:w-48">
              <img :src="proxyImg(d.detailData.subject.images.large || d.detailData.subject.images.common)" @error="onImgError($event, d.detailData.subject.images.large || d.detailData.subject.images.common)" referrerpolicy="no-referrer" class="w-full h-auto block">
            </div>
            
            <!-- 信息区域 -->
            <div class="min-w-0 flex-1 pt-1 text-left md:pt-20">
              <h2 class="mb-1 break-words text-2xl font-bold text-gray-50 sm:text-3xl">{{ d.detailData.subject.name_cn || d.detailData.subject.name }}</h2>
              <p class="text-gray-400 text-sm mb-4">{{ d.detailData.subject.name }}</p>
              
              <div class="mb-6 flex flex-wrap gap-2">
                <div class="chip chip-pink">
                  评分: {{ d.detailData.subject.rating.score }}
                </div>
                <div class="chip chip-blue">
                  {{ d.detailData.subject.date }} 开播
                </div>
                <div class="chip chip-green">
                  总集数: {{ d.detailData.subject.total_episodes || d.detailData.subject.eps || '?' }}
                </div>
                <div :title="`进度来源：${d.detailData.progress_source || 'Bangumi'}`" class="chip chip-violet">
                  更新至: 第 {{ d.detailData.current_episode }} 话
                </div>
              </div>

              <div class="mb-6">
                <h3 class="mb-2 text-lg font-bold text-gray-50">简介</h3>
                <p class="text-gray-400 text-sm leading-relaxed max-h-32 overflow-y-auto pr-2">{{ d.detailData.subject.summary || '暂无简介' }}</p>
              </div>

              <button @click="d.toggleFollow" :disabled="d.followBusy.has(d.detailData.subject.id)" class="mb-4 mr-3 min-h-[44px] px-4 text-sm" :class="d.detailData.is_followed ? 'btn-soft' : 'btn-primary'">{{ d.detailData.is_followed ? '取消追番（保留记录）' : '追番' }}</button>
              <button @click="d.chooseDanmakuSource" class="btn-outline mb-4 min-h-[44px] px-4 text-sm"><UaIcon name="message" /> 选择／更换 B 站弹幕</button>
              <button @click="d.openSeasonPlan" :disabled="d.seasonBusy" class="btn-outline mb-4 ml-3 min-h-[44px] px-4 text-sm">一键补全已播集</button>

              <p v-if="d.operationMessage" role="status" class="mb-3 text-sm text-amber-300">{{ d.operationMessage }}</p>
              <!-- 剧集列表预览 -->
              <div>
                <h3 class="mb-3 text-lg font-bold text-gray-50">剧集列表 <span class="text-xs font-normal text-gray-500 ml-2" v-if="isWebMode()"><span class="lg:hidden">点按集数选择下载或标记观看</span><span class="hidden lg:inline">左键下载，右键标记观看</span></span><span v-else class="text-xs font-normal text-gray-500 ml-2">左键播放/下载，右键标记观看，中键删除</span></h3>
                <div class="grid grid-cols-4 gap-2 overflow-y-auto pr-2 sm:grid-cols-4 md:max-h-40 md:grid-cols-6">
                  <div v-for="ep in d.detailData.episodes" :key="ep.id || ep.sort" class="flex min-w-0 gap-0.5">
                  <button type="button"
                       @click="d.handleEpisodeTap(ep, $event)"
                       @contextmenu.prevent="d.handleEpisodeContext(ep)"
                       @mousedown.middle.prevent="d.handleEpisodeDelete(ep)"
                       @keydown.enter.prevent="d.episodeAction = ep"
                       class="relative flex aspect-square min-h-[44px] min-w-0 max-w-[44px] flex-1 cursor-pointer items-center justify-center truncate rounded-xl border border-transparent px-2 text-center text-sm font-bold transition-colors hover:border-sakura-400 md:min-h-0 md:text-xs"
                       :class="d.getEpisodeClass(ep)"
                       :title="ep.name_cn || ep.name"
                  >
                    {{ ep.sort }}
                    <!-- 磁力链接指示器 -->
                    <div v-if="d.detailData.episode_magnets && d.detailData.episode_magnets[ep.sort]" 
                         class="absolute top-0.5 right-0.5 w-1.5 h-1.5 bg-blue-400 rounded-full shadow-sm"></div>
                    <span v-if="d.watched(ep)" aria-label="已观看" class="absolute left-1 top-0 text-xs"><UaIcon name="check" class="h-3 w-3" /></span>
                    <span v-if="d.downloaded(ep)" aria-label="已下载" class="absolute bottom-0 right-1 text-xs">↓</span>
                  </button>
                  <button @click="d.episodeAction = ep" :aria-label="`第 ${ep.sort} 集操作`" class="btn-soft px-1">⋯</button>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 一键补全确认：每集各占 1 次离线次数 -->
    <div v-if="d.showSeasonPlan && d.seasonPlan" role="dialog" aria-modal="true" aria-label="一键补全" class="fixed inset-0 z-[60] flex items-center justify-center bg-black/80 p-4 backdrop-blur-sm" @click.self="d.closeSeasonPlan">
      <div class="ua-panel max-h-[90vh] w-full max-w-lg overflow-y-auto rounded-3xl border p-5 text-left">
        <div class="mb-3 flex items-center justify-between gap-3">
          <h2 class="text-lg font-bold text-gray-50">一键补全已播集</h2>
          <button @click="d.closeSeasonPlan" aria-label="关闭一键补全" class="btn-icon"><UaIcon name="close" /></button>
        </div>
        <div class="space-y-3 text-sm">
          <template v-if="d.seasonPlan.episodes.length">
            <p class="text-gray-200">选择要补的集，逐集自动找单集资源并下载，每集占 1 次 PikPak 离线次数。</p>
            <div class="flex flex-wrap gap-2">
              <button v-for="sort in d.seasonPlan.episodes" :key="sort" type="button" @click="d.toggleSeasonEpisode(sort)" :aria-pressed="d.seasonSelected.includes(sort)" :aria-label="`补第 ${sort} 集`" :class="d.seasonSelected.includes(sort) ? 'btn-primary' : 'btn-soft'" class="min-h-[36px] min-w-[44px] px-3">{{ sort }}</button>
            </div>
            <div class="flex gap-2">
              <button type="button" @click="d.selectAllSeason(true)" class="btn-soft px-3 text-xs">全选</button>
              <button type="button" @click="d.selectAllSeason(false)" class="btn-soft px-3 text-xs">全不选</button>
            </div>
          </template>
          <p class="text-gray-50">已选 <b>{{ d.seasonSelected.length }}</b> 集，需要 <b>{{ d.seasonNeeded() }}</b> 次离线，今日剩余 <b>{{ d.seasonPlan.offline_available }}</b> 次</p>
          <div v-if="d.seasonPlan.accounts.length" class="flex flex-wrap gap-2">
            <span v-for="account in d.seasonPlan.accounts" :key="account.name" class="chip break-all" :class="account.remaining > 0 ? 'chip-green' : 'chip-muted'">{{ account.name }} · {{ account.remaining }}/{{ d.seasonPlan.offline_limit }}</span>
          </div>
          <p v-if="d.seasonWatched.length" class="text-gray-400">已看过、自动跳过：第 {{ d.seasonWatched.join('、') }} 集</p>
          <p v-if="d.seasonPlan.skipped_episodes.length" class="text-gray-400">已下载或正在下载、将跳过：第 {{ d.seasonPlan.skipped_episodes.join('、') }} 集</p>
          <p v-if="d.seasonPlan.reason" role="alert" class="text-red-400">{{ d.seasonPlan.reason }}</p>
          <ul class="space-y-1 text-amber-300">
            <li v-if="d.seasonPlan.offline_available > 0 && d.seasonNeeded() > d.seasonPlan.offline_available">今日剩余 {{ d.seasonPlan.offline_available }} 次离线，少于需要的 {{ d.seasonNeeded() }} 次；超出的集会失败，明天可在下载任务页重试</li>
            <li v-if="d.seasonPlan.local_free_bytes >= 0 && d.seasonPlan.local_free_bytes < d.seasonSelected.length * 1073741824">本地磁盘剩余 {{ (d.seasonPlan.local_free_bytes / 1073741824).toFixed(1) }} GB，按每集约 1 GB 估算可能不够</li>
            <li v-for="warning in d.seasonPlan.warnings" :key="warning">{{ warning }}</li>
          </ul>
        </div>
        <div class="mt-5 flex flex-col gap-2 sm:flex-row sm:justify-end">
          <button type="button" @click="d.closeSeasonPlan" class="btn-soft min-h-[44px] px-4">取消</button>
          <button type="button" @click="d.confirmSeason" :disabled="!d.seasonPlan.can_start || !d.seasonSelected.length || d.seasonBusy" class="btn-primary min-h-[44px] px-6">开始补全</button>
        </div>
      </div>
    </div>

    <!-- 磁力选择弹窗 -->
    <div v-if="d.showMagnetPicker" role="dialog" aria-modal="true" aria-label="磁力选择" class="fixed inset-0 z-[60] flex items-center justify-center bg-black/80 p-0 backdrop-blur-sm sm:p-4" @click.self="d.closeMagnetPicker">
      <div class="ua-panel flex h-[100dvh] w-full flex-col overflow-hidden sm:h-auto sm:max-h-[80vh] sm:max-w-4xl sm:rounded-3xl sm:border">
        <div class="shrink-0 border-b border-gray-700/60 p-4 sm:p-6">
          <div class="flex items-center justify-between mb-4">
            <h2 class="text-lg font-bold text-gray-50 sm:text-xl">选择磁力链接 - 第 {{ d.magnetPickerEp?.sort }} 集</h2>
            <button @click="d.closeMagnetPicker" aria-label="关闭磁力选择" class="btn-soft h-11 w-11 shrink-0 rounded-full text-2xl">&times;</button>
          </div>
          
          <!-- 搜索关键词输入 -->
          <div class="flex flex-col gap-2 sm:flex-row">
            <input 
              v-model="d.magnetSearchKeyword" 
              @keyup.enter="d.searchMagnetList"
              class="ua-input min-w-0 flex-1 px-4 py-2 text-base"
              placeholder="输入关键词搜索（留空使用默认）"
            />
            <button 
              @click="d.searchMagnetList" 
              class="btn-primary min-h-[44px] px-6 py-2"
            >
              <UaIcon name="search" /> {{ d.magnetSearching ? '重新搜索' : '搜索' }}
            </button>
          </div>
        </div>

        <!-- 候选列表 -->
        <div class="min-h-0 flex-1 overflow-y-auto overscroll-contain p-4 sm:p-6">
          <div v-if="d.magnetSearching && d.magnetCandidates.length === 0" class="text-center py-8 text-gray-400">
            <div class="sakura-spinner mb-2" aria-hidden="true"></div>
            <p>正在搜索...</p>
          </div>

          <div v-else-if="d.magnetCandidates.length === 0 && !d.magnetSearchError" class="text-center py-8 text-gray-400">
            暂无结果，请尝试修改关键词
          </div>

          <p v-if="d.magnetSearching && d.magnetCandidates.length" role="status" class="mb-3 text-sm text-gray-400">已找到 {{ d.magnetCandidates.length }} 项，仍在搜索其他资源…</p>
          <p v-if="d.operationMessage" role="status" class="mb-3 text-sm text-amber-300">{{ d.operationMessage }}</p>
          <p v-if="d.magnetSearchError" role="alert" class="mb-3 text-sm text-red-400">{{ d.magnetSearchError }}</p>
          <div v-if="d.magnetCandidates.length" class="space-y-2">
            <div 
              v-for="item in d.magnetCandidates"
              :key="item.magnet"
              @click="d.selectMagnet(item)"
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

    <div v-if="d.selectedItem && d.episodeAction" role="dialog" aria-modal="true" aria-label="剧集操作" class="fixed inset-0 z-[70] flex items-end bg-black/70" @click.self="d.episodeAction = null">
      <div class="ua-panel mobile-action-sheet w-full rounded-t-2xl border-t p-4 text-left">
        <div class="mb-4 flex items-center justify-between gap-3">
          <h3 class="min-w-0 truncate text-lg font-bold text-gray-50">第 {{ d.episodeAction.sort }} 集 {{ d.episodeAction.name_cn || d.episodeAction.name }}</h3>
          <button @click="d.episodeAction = null" aria-label="关闭剧集操作" class="btn-icon"><UaIcon name="close" /></button>
        </div>
        <p v-if="!d.available(d.episodeAction)" class="mb-3 rounded-xl bg-gray-800 p-3 text-center text-gray-100">暂无已播信息，可手动搜索资源</p>
        <div class="space-y-3">
          <button v-if="d.available(d.episodeAction)" @click="d.downloadSelectedEpisode" class="btn-primary min-h-[48px] w-full px-4">{{ d.detailData?.downloaded_eps?.includes(d.episodeAction.sort) ? (isWebMode() ? '已下载到家中电脑' : '播放本地视频') : '下载／选择资源' }}</button>
          <button v-if="!isWebMode() && d.downloaded(d.episodeAction)" @click="d.restartSelectedEpisode" class="btn-soft min-h-[48px] w-full px-4 text-gray-100">从头播放</button>
          <button v-if="!isWebMode()" @click="d.handleEpisodeDelete(d.episodeAction); d.episodeAction = null" class="btn-soft min-h-[48px] w-full px-4 text-red-300 enabled:hover:border-red-400/60 enabled:hover:bg-red-500/10 enabled:hover:text-red-500">删除本地视频与磁力</button>
          <button @click="d.searchSelectedEpisode" class="btn-outline min-h-[48px] w-full px-4">手动搜索资源</button>
          <button @click="d.markSelectedEpisode" class="btn-soft min-h-[48px] w-full px-4 text-gray-100">{{ d.detailData?.watched_eps?.includes(d.episodeAction.sort) ? '取消已观看' : '标记已观看' }}</button>
        </div>
      </div>
    </div>
</template>

<script setup>
import { reactive } from 'vue';
import UaIcon from './UaIcon.vue';
import { isWebMode } from '../api.js';
import { proxyImg } from '../utils/image.js';

// Detail dialog, magnet picker and episode action sheet shared by pages built on useAnimeDetail.
// Pass the object returned by useAnimeDetail(); reactive() unwraps its refs for the template.
const props = defineProps({ detail: { type: Object, required: true } });
const d = reactive(props.detail);
const onImgError = (event, originalUrl) => {
  const img = event.target;
  if (!img || !originalUrl || img.dataset.fallback === '1') return;
  img.dataset.fallback = '1'; img.src = originalUrl.replace(/^http:\/\//i, 'https://');
};
</script>
