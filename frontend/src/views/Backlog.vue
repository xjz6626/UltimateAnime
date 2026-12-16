<template>
  <div class="p-4 sm:p-6">
    <h1 class="page-title mb-4 text-gray-50"><UaIcon name="search" /> <span class="text-anime-gradient">补番</span></h1>

    <form class="flex flex-col gap-2 sm:flex-row" @submit.prevent="search()">
      <input
        :value="keyword"
        @input="keyword = $event.target.value"
        type="search"
        aria-label="搜索老番"
        class="ua-input min-w-0 flex-1 px-4 py-2 text-base"
        placeholder="输入番剧名搜索老番，回车开始"
      />
      <button type="submit" class="btn-primary min-h-[44px] px-6 py-2" :disabled="loading">搜索</button>
    </form>

    <div v-if="history.length" class="mt-3 flex flex-wrap items-center gap-2">
      <span class="text-xs text-gray-400">最近搜索</span>
      <button v-for="word in history" :key="word" type="button" class="chip chip-violet min-h-[32px] cursor-pointer" @click="search(word)">{{ word }}</button>
      <button type="button" class="btn-soft min-h-[32px] px-3 text-xs" @click="clearHistory">清空记录</button>
    </div>

    <div v-if="loading" class="mt-6 text-gray-300">
      <p class="flex items-center gap-2"><span class="sakura-spinner sakura-spinner-sm" aria-hidden="true"></span>正在搜索...</p>
      <div class="mt-4 grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
        <div v-for="i in 6" :key="i" class="skeleton h-32"></div>
      </div>
    </div>

    <div v-else-if="error" class="mt-6 text-red-400">
      <p>搜索失败: {{ error }}</p>
      <button type="button" @click="search(lastQuery || keyword)" class="btn-primary mt-2 min-h-[44px] px-4 py-2 text-sm">重试</button>
    </div>

    <div v-else-if="!searched" class="empty-state">
      <div class="mascot" aria-hidden="true"></div>
      <p>输入番剧名，找回错过的老番</p>
    </div>

    <div v-else-if="!results.length" class="empty-state">
      <div class="mascot" aria-hidden="true"></div>
      <p>没有找到相关番剧，换个关键词试试</p>
    </div>

    <div v-else class="mt-4 space-y-4 pb-10">
      <div class="flex flex-wrap items-center gap-2">
        <span class="text-xs text-gray-400">排序</span>
        <button v-for="option in sortOptions" :key="option.id" type="button" class="min-h-[36px] px-3 text-xs" :class="sortBy === option.id ? 'btn-primary' : 'btn-soft'" @click="sortBy = option.id">{{ option.label }}</button>
        <span class="ml-auto text-xs text-gray-400">共 {{ results.length }} 部</span>
      </div>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 sm:gap-4 lg:grid-cols-3 xl:grid-cols-4">
        <div v-for="item in sortedResults" :key="item.id" @click="detail.showDetail(item)" class="ua-card ua-card-hover group p-3 text-left">
          <div class="flex gap-3">
            <div class="relative h-28 w-20 shrink-0 overflow-hidden rounded-xl bg-gray-700">
              <img v-if="item.images" :src="proxyImg(item.images.common || item.images.medium)" @error="onImgError($event, item.images.common || item.images.medium)" referrerpolicy="no-referrer" class="h-full w-full object-cover transition duration-300 group-hover:scale-110" loading="lazy" />
            </div>
            <div class="flex min-w-0 flex-1 flex-col justify-between gap-2 py-1">
              <div>
                <h3 class="mb-1 truncate text-sm font-bold leading-tight text-gray-50" :title="item.name_cn || item.name">{{ item.name_cn || item.name }}</h3>
                <p class="truncate text-xs text-gray-400" :title="item.name">{{ item.name }}</p>
              </div>
              <div class="space-y-2">
                <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-gray-400">
                  <span>{{ item.air_date || item.date || '日期未知' }}</span>
                  <span v-if="item.eps_count || item.eps">{{ item.eps_count || item.eps }} 话</span>
                  <span v-if="item.rating && item.rating.score" class="chip chip-pink px-2 py-0.5 text-[10px]"><UaIcon name="star" class="h-3 w-3" /> {{ item.rating.score }}</span>
                  <span v-if="item.is_collected" class="chip chip-green px-2 py-0.5 text-[10px]">已追</span>
                </div>
                <button
                  type="button"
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

    <AnimeDetailDialogs :detail="detail" />
  </div>
</template>

<script setup>
import UaIcon from '../components/UaIcon.vue';
import AnimeDetailDialogs from '../components/AnimeDetailDialogs.vue';
import { ref, computed, onMounted, onUnmounted } from 'vue';
import { SearchBangumi, GetLocalFollows, EventsOn } from '../api.js';
import { proxyImg } from '../utils/image.js';
import { readStorage, writeStorage } from '../utils/storage.js';
import { useAnimeDetail } from '../composables/useAnimeDetail.js';
import { toggleSubjectFollow, followBusy } from '../composables/useFollowToggle.js';

const HISTORY_KEY = 'ua-backlog-history';
const HISTORY_LIMIT = 8;

const keyword = ref('');
const results = ref([]);
const localFollows = ref([]);
const loading = ref(false);
const error = ref('');
const searched = ref(false);
const lastQuery = ref('');
const sortBy = ref('relevance');
const sortOptions = [
  { id: 'relevance', label: '相关度' },
  { id: 'rating', label: '评分' },
  { id: 'year-desc', label: '年份 新→旧' },
  { id: 'year-asc', label: '年份 旧→新' },
];

const loadHistory = () => {
  try {
    const value = JSON.parse(readStorage(HISTORY_KEY, '[]'));
    return Array.isArray(value) ? value.filter(v => typeof v === 'string' && v).slice(0, HISTORY_LIMIT) : [];
  } catch { return []; }
};
const history = ref(loadHistory());
const pushHistory = (word) => {
  history.value = [word, ...history.value.filter(v => v !== word)].slice(0, HISTORY_LIMIT);
  writeStorage(HISTORY_KEY, JSON.stringify(history.value));
};
const clearHistory = () => { history.value = []; writeStorage(HISTORY_KEY, '[]'); };

let alive = true, searchSeq = 0, followSeq = 0;

const refreshFollows = async () => {
  const request = ++followSeq;
  try {
    const follows = await GetLocalFollows();
    if (alive && request === followSeq && Array.isArray(follows)) localFollows.value = follows;
  } catch (err) { console.warn('refresh follows failed', err); }
};

const detail = useAnimeDetail(undefined, refreshFollows, { autoFollow: true });

const onImgError = (event, originalUrl) => {
  const img = event.target;
  if (!img || !originalUrl || img.dataset.fallback === '1') return;
  img.dataset.fallback = '1'; img.src = originalUrl.replace(/^http:[/][/]/i, 'https://');
};

const search = async (word = keyword.value) => {
  const query = String(word ?? '').trim();
  if (!query) return;
  keyword.value = query;
  const request = ++searchSeq;
  loading.value = true; error.value = '';
  try {
    const found = await SearchBangumi(query);
    if (!alive || request !== searchSeq) return;
    results.value = Array.isArray(found) ? found : [];
    lastQuery.value = query; searched.value = true;
    pushHistory(query);
    refreshFollows();
  } catch (err) {
    if (alive && request === searchSeq) { error.value = String(err); searched.value = true; }
  } finally {
    if (alive && request === searchSeq) loading.value = false;
  }
};

const yearOf = (item) => parseInt(String(item.air_date || item.date || '').slice(0, 4), 10) || 0;
const scoreOf = (item) => Number(item.rating?.score) || 0;

const withStatus = computed(() => results.value.map(item => ({
  ...item, is_collected: localFollows.value.some(f => f.subject_id === item.id),
})));
const sortedResults = computed(() => {
  const list = [...withStatus.value];
  if (sortBy.value === 'rating') return list.sort((a, b) => scoreOf(b) - scoreOf(a));
  if (sortBy.value === 'year-desc') return list.sort((a, b) => (yearOf(b) || -1) - (yearOf(a) || -1));
  if (sortBy.value === 'year-asc') return list.sort((a, b) => (yearOf(a) || 9999) - (yearOf(b) || 9999));
  return list;
});

const toggleCollection = async (item) => {
  const subject = { id: item.id, name: item.name, name_cn: item.name_cn, images: item.images, air_date: item.air_date || item.date };
  try {
    await toggleSubjectFollow(subject, item.is_collected, async target => {
      if (!alive) return;
      followSeq++;
      localFollows.value = localFollows.value.filter(f => f.subject_id !== item.id);
      if (target) localFollows.value.push({ ...subject, subject_id: item.id });
      if (detail.detailData.value?.subject.id === item.id) detail.detailData.value.is_followed = target;
      await refreshFollows();
    });
  } catch (err) { if (alive) alert('错误: ' + err); }
};

let stopDownloadEvents;
onMounted(() => {
  refreshFollows();
  stopDownloadEvents = EventsOn('download-complete', (data) => {
    const current = detail.detailData.value;
    if (current && current.subject.id === data.subject_id) {
      if (!current.downloaded_eps) current.downloaded_eps = [];
      if (!current.downloaded_eps.includes(data.ep_sort)) current.downloaded_eps.push(data.ep_sort);
    }
  });
});
onUnmounted(() => { alive = false; searchSeq++; followSeq++; stopDownloadEvents?.(); });
</script>
