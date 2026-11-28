<template>
  <div class="p-6 text-white">
    <h1 class="text-2xl font-bold mb-6">⚙️ 系统设置</h1>
    <p v-if="loadError" role="alert" class="mb-4 text-red-300">{{ loadError }} <button @click="loadConfig" class="underline">重试</button></p>
    
    <div class="space-y-6 max-w-2xl">
      <!-- PikPak 设置 -->
      <div class="bg-gray-800 p-6 rounded-lg shadow-lg">
        <h2 class="text-lg font-semibold mb-4 text-pink-500 flex items-center">
          <span class="mr-2">☁️</span> PikPak 账号
        </h2>
        <div class="space-y-4">
          <div>
            <label class="block text-sm text-gray-400 mb-2">账号列表</label>
            <div v-for="(user, index) in config.global_settings.pikpak_users" :key="index" class="flex gap-2 mb-2 items-center">
              <input v-model="config.global_settings.pikpak_users[index]" type="text" class="flex-1 bg-gray-900 border border-gray-700 rounded p-2.5 text-white focus:border-pink-500 focus:outline-none transition-colors" placeholder="输入账号 (邮箱/手机)">
              
              <!-- 封禁状态控制 -->
              <button 
                v-if="user"
                @click="toggleBlockStatus(user)" 
                class="px-3 py-2.5 rounded transition text-sm font-bold whitespace-nowrap"
                :class="isBlocked(user) ? 'bg-red-600 text-white hover:bg-red-700' : 'bg-green-900/30 text-green-400 hover:bg-green-900/50'"
                :title="blockedAccounts[user] === '已停用' ? '点击启用；额度状态仍单独保留' : '点击停用，已有传输可继续'"
              >
                {{ blockedAccounts[user] || '可用' }}
              </button>

              <!-- 清空云盘按钮 -->
              <button 
                v-if="user"
                @click="clearStorageForUser(user)" 
                :disabled="clearingAccounts[user]"
                class="px-3 py-2.5 rounded transition text-sm font-bold whitespace-nowrap bg-orange-900/30 text-orange-400 hover:bg-orange-900/50 disabled:bg-gray-600 disabled:text-gray-400"
                title="清空该账号的云盘空间"
              >
                <span v-if="clearingAccounts[user]" class="animate-spin">⏳</span>
                <span v-else>🗑️ 清空</span>
              </button>

              <button @click="removeUser(index)" class="px-3 bg-red-900/50 text-red-400 rounded hover:bg-red-900 hover:text-white transition h-[42px]">🗑️</button>
            </div>
            <button @click="addUser" class="text-sm text-pink-400 hover:text-pink-300 flex items-center mt-2">
              <span class="mr-1">+</span> 添加账号
            </button>
          </div>
          
          <div class="pt-2 border-t border-gray-700">
            <label class="block text-sm text-gray-400 mb-1">统一密码 <span class="text-xs text-gray-500">(所有账号共用)</span></label>
            <input v-model="config.global_settings.pikpak_password" type="password" class="w-full bg-gray-900 border border-gray-700 rounded p-2.5 text-white focus:border-pink-500 focus:outline-none transition-colors" placeholder="输入密码">
          </div>

          <p class="text-sm text-gray-400 pt-2">PikPak 会在开始下载时登录。空间不足时会永久清空当前账号云盘并重试；次数也耗尽时才切换账号。</p>

          <!-- 去掉原来的手动清空云盘按钮区域 -->
        </div>
      </div>

      <!-- 磁力选择方式 -->
      <div class="bg-gray-800 p-6 rounded-lg shadow-lg">
        <h2 class="text-lg font-semibold mb-4 text-pink-500">🧲 磁力选择</h2>
        <label class="flex items-center justify-between gap-4 cursor-pointer">
          <span>
            <span class="block font-medium">自动优选并下载</span>
            <span class="block text-sm text-gray-400 mt-1">开启后先核对作品、季度与集数，再按字幕和画质优选；无法确认时转为手选。</span>
          </span>
          <input v-model="config.torrent_searcher.auto_select_magnet" type="checkbox" class="w-5 h-5 accent-pink-500 flex-shrink-0">
        </label>
        <p class="text-xs text-gray-400 mt-3">已保存的磁力链接会优先复用。自动搜索失败时会打开手选窗口。</p>
      </div>

      <div class="bg-gray-800 p-6 rounded-lg shadow-lg">
        <h2 class="text-lg font-semibold mb-4 text-pink-500">💬 B 站弹幕</h2>
        <label class="flex items-center justify-between gap-4 cursor-pointer">
          <span>
            <span class="block font-medium">下载并播放 B 站弹幕</span>
            <span class="block text-sm text-gray-400 mt-1">下载前选择 B 站普通视频作为弹幕来源，播放时由 MPV 自动加载。</span>
          </span>
          <input v-model="config.danmaku.enabled" type="checkbox" class="w-5 h-5 accent-pink-500 flex-shrink-0">
        </label>
        <label class="mt-4 flex cursor-pointer items-center justify-between gap-4">
          <span class="text-sm text-gray-300">自动匹配弹幕来源 <span class="mt-1 block text-xs text-gray-400">默认关闭，由你选择视频和集数；开启后按番剧名称、季度和集数匹配。</span></span>
          <input v-model="config.danmaku.auto_select" type="checkbox" class="h-5 w-5 shrink-0 accent-pink-500">
        </label>
        <BilibiliLogin class="mt-4" :configured="!!config.danmaku.bilibili_cookie" @session-updated="updateBilibiliSession" />
        <details class="mt-4">
          <summary class="cursor-pointer text-sm text-gray-400">手动填写 Cookie（高级）</summary>
          <label class="block text-sm text-gray-400 mb-1">B 站 Cookie <span class="text-xs text-gray-500">(可选)</span></label>
          <input v-model="config.danmaku.bilibili_cookie" type="password" autocomplete="off" class="w-full bg-gray-900 border border-gray-700 rounded p-2.5 text-white focus:border-pink-500 focus:outline-none transition-colors" placeholder="匿名搜索受限时，可填写已登录 B 站的 Cookie">
        </details>
        <p class="text-xs text-gray-400 mt-3">找不到对应番剧、集数或请求失败时会跳过弹幕，视频继续下载。弹幕来自当前弹幕池，不保证包含全部历史弹幕。</p>
      </div>

      <!-- 播放器设置 -->
      <div class="bg-gray-800 p-6 rounded-lg shadow-lg">
        <h2 class="text-lg font-semibold mb-4 text-blue-500 flex items-center">
          <span class="mr-2">🎬</span> 播放器设置 (MPV)
        </h2>
        <div class="space-y-4">
           <div>
            <label class="block text-sm text-gray-400 mb-1">自定义 MPV 路径 <span class="text-xs text-gray-500">(留空使用内置或系统 MPV)</span></label>
            <div class="flex gap-2">
                <input v-model="config.player.mpv_path" type="text" class="flex-1 bg-gray-900 border border-gray-700 rounded p-2.5 text-white focus:border-pink-500 focus:outline-none transition-colors" placeholder="例如: C:\Program Files\MPV\mpv.exe">
                <!-- 暂时不做文件选择器，让用户手动填 -->
            </div>
          </div>
           <div>
            <label class="block text-sm text-gray-400 mb-1">启动参数 <span class="text-xs text-gray-500">(可选)</span></label>
            <input v-model="config.player.mpv_args" type="text" class="w-full bg-gray-900 border border-gray-700 rounded p-2.5 text-white focus:border-pink-500 focus:outline-none transition-colors" placeholder="例如: --fullscreen --volume=50">
            <p class="mt-2 text-xs text-gray-400">本地播放自动保存进度，下次从上次位置继续。窗口、IPC、起播位置与初始暂停参数由应用管理。</p>
          </div>
          <label class="flex items-start gap-3">
            <input v-model="config.player.auto_next" type="checkbox" class="mt-1 accent-pink-500">
            <span>自动播放下一集<span class="mt-1 block text-sm text-gray-400">正常看完后，倒计时 8 秒播放已下载的下一整数集，可随时取消。默认关闭。</span></span>
          </label>
        </div>
      </div>

      <!-- 其他设置 -->
      <div class="bg-gray-800 p-6 rounded-lg shadow-lg">
        <h2 class="text-lg font-semibold mb-4 text-gray-400 flex items-center">
          <span class="mr-2">🛠️</span> 高级设置
        </h2>
        <div class="space-y-4">
           <div>
            <p class="text-xs text-gray-400">保存后统一用于后续 Bangumi、资源搜索、PikPak 和弹幕请求；正在运行的任务继续使用原连接。</p>
            <label class="block text-sm text-gray-400 mb-1">HTTP 代理 <span class="text-xs text-gray-500">(例如 http://127.0.0.1:7890)</span></label>
            <input v-model="config.global_settings.proxy" type="text" class="w-full bg-gray-900 border border-gray-700 rounded p-2.5 text-white focus:border-pink-500 focus:outline-none transition-colors" placeholder="留空则不使用代理">
          </div>
           <div>
            <label class="block text-sm text-gray-400 mb-1">下载目录</label>
            <p class="mb-2 text-xs text-gray-400">留空使用 Downloads；相对路径基于应用数据目录。仅影响新任务，已有文件不会迁移。</p>
            <input v-model="config.local_storage.anime_dir" type="text" class="w-full bg-gray-900 border border-gray-700 rounded p-2.5 text-white focus:border-pink-500 focus:outline-none transition-colors">
          </div>
          <div class="space-y-2">
            <button @click="cleanPastSeasons" :disabled="cleaning" class="rounded border border-red-800 px-3 py-2 text-sm text-red-300 disabled:opacity-50">{{ cleaning ? '正在检查片库…' : '清理往季本地视频' }}</button>
            <p class="text-xs text-gray-400">按番剧首播日期筛选，含跨季续播和已取消追番的作品。确认后删除视频及配套弹幕，保留观看记录和磁力链接。</p>
            <p v-if="cleanupMessage" role="status" class="whitespace-pre-line break-words text-sm text-gray-300">{{ cleanupMessage }}</p>
          </div>
      </div>
      </div>

      <div class="bg-gray-800 p-6 rounded-lg shadow-lg">
        <h2 class="text-lg font-semibold mb-3 text-blue-400">🌐 远端网页</h2>
        <p class="text-sm text-gray-300 mb-3">桌面应用运行时，可在本机打开 <a href="http://127.0.0.1:54322" target="_blank" rel="noopener noreferrer" class="text-blue-400 hover:underline">http://127.0.0.1:54322</a>。</p>
        <p class="text-sm text-gray-300 mb-2">要通过 Tailscale 从其他电脑访问，请先连接 Tailscale，并在家中电脑运行：</p>
        <code class="block bg-gray-950 border border-gray-700 rounded px-3 py-2 text-sm text-pink-300 select-all">tailscale ip -4</code>
        <p class="text-xs text-gray-400 mt-3">在另一台已登录同一 tailnet 的电脑上打开 http://显示的 IP:54322。家中电脑和本应用需要保持运行。</p>
      </div>

      <!-- 保存按钮 -->
      <div class="flex justify-end pt-4">
        <button @click="saveConfig" :disabled="saving || !!loadError" class="bg-pink-600 hover:bg-pink-700 disabled:bg-gray-600 text-white px-6 py-3 rounded-lg font-bold shadow-lg transition-all transform hover:scale-105 flex items-center">
          <span v-if="saving" class="animate-spin mr-2">⏳</span>
          {{ saving ? '保存中...' : '💾 保存配置' }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue';
import { GetAppConfig, SaveAppConfig, GetBlockedAccounts, SetAccountBlockStatus, ClearPikPakStorage, CleanPastSeasonVideos } from '../api';
import BilibiliLogin from '../components/BilibiliLogin.vue';

const cleaning = ref(false);
const cleanupMessage = ref('');
async function cleanPastSeasons() {
  if (cleaning.value) return;
  cleaning.value = true;
  cleanupMessage.value = '';
  try {
    const plan = await CleanPastSeasonVideos('');
    const details = result => [result.skipped ? '跳过 ' + result.skipped + ' 项' : '', ...(result.errors || [])].filter(Boolean).join('\n');
    if (!plan.videos && !plan.missing) {
      cleanupMessage.value = ['没有可清理的往季视频。', details(plan)].filter(Boolean).join('\n');
      return;
    }
    const size = (plan.bytes / 1048576).toFixed(1);
    if (!confirm('永久删除 ' + plan.cutoff + ' 之前首播番剧的 ' + plan.videos + ' 个本地视频（' + size + ' MiB）及配套弹幕？另有 ' + plan.missing + ' 条失效记录将清理。')) return;
    const result = await CleanPastSeasonVideos(plan.plan);
    cleanupMessage.value = ['已删除 ' + result.videos + ' 个视频，清理 ' + result.missing + ' 条失效记录。', details(result)].filter(Boolean).join('\n');
  } catch (err) { cleanupMessage.value = '清理失败：' + err; }
  finally { cleaning.value = false; }
}
const saving = ref(false);
const loadError = ref('');
const clearingAccounts = ref({});
const config = ref({
  global_settings: { pikpak_users: [''], pikpak_password: '', proxy: '' },
  local_storage: { anime_dir: '' },
  torrent_searcher: { auto_select_magnet: false },
  danmaku: { enabled: true, auto_select: false, bilibili_cookie: '' },
  player: { mpv_path: '', mpv_args: '' }
});
const blockedAccounts = ref({});

const loadConfig = async () => {
  try {
    loadError.value = '';
    const res = await GetAppConfig();
    // 确保数组存在
    if (!res.global_settings.pikpak_users) res.global_settings.pikpak_users = [''];
    if (res.global_settings.pikpak_users.length === 0) res.global_settings.pikpak_users.push('');
    if (!res.torrent_searcher) res.torrent_searcher = { auto_select_magnet: false };
    if (!res.danmaku) res.danmaku = { enabled: true, auto_select: false, bilibili_cookie: '' };
    // 确保 player 存在
    if (!res.player) res.player = { mpv_path: '', mpv_args: '' };
    
    config.value = res;
  } catch (err) {
    loadError.value = "加载配置失败，原文件已保留：" + err;
  }
};

const loadBlockedAccounts = async () => {
  try {
    blockedAccounts.value = await GetBlockedAccounts();
  } catch (err) {
    console.error("加载封禁列表失败", err);
  }
};

const updateBilibiliSession = async () => {
  try {
    const latest = await GetAppConfig();
    config.value.danmaku.bilibili_cookie = latest.danmaku.bilibili_cookie;
  } catch (err) { alert('读取 B 站登录状态失败：' + err); }
};

const isBlocked = (user) => {
  return !!blockedAccounts.value[user];
};

const getBlockDate = (user) => {
  return blockedAccounts.value[user] || '';
};

const toggleBlockStatus = async (user) => {
  if (!user) return;
  const currentStatus = blockedAccounts.value[user] === '已停用';
  // 如果当前是封禁状态，则解封(false)；如果是正常状态，则封禁(true)
  const newStatus = !currentStatus;
  
  try {
    const result = await SetAccountBlockStatus(user, newStatus);
    if (result !== 'Success') { alert(result); return; }
    // 刷新列表
    await loadBlockedAccounts();
  } catch (err) {
    alert("操作失败: " + err);
  }
};

const addUser = () => {
  config.value.global_settings.pikpak_users.push('');
};

const removeUser = (index) => {
  config.value.global_settings.pikpak_users.splice(index, 1);
  if (config.value.global_settings.pikpak_users.length === 0) {
    config.value.global_settings.pikpak_users.push('');
  }
};

const clearStorageForUser = async (username) => {
  if (!username || username.trim() === '') {
    alert("请先输入账号");
    return;
  }
  
  if (!confirm(`⚠️ 确定要清空账号 ${username} 的云盘吗？\n\n此操作将永久删除该账号的所有文件，无法恢复！`)) {
    return;
  }
  
  clearingAccounts.value[username] = true;
  try {
    const res = await ClearPikPakStorage(username);
    if (res === "Started") {
      alert(`✅ 账号 ${username} 的清空任务已启动！\n\n请在日志页面查看清理进度。`);
    } else if (res.startsWith("Error:")) {
      alert("❌ " + res);
    }
  } catch (err) {
    alert("操作失败: " + err);
  } finally {
    // 延迟 2 秒再恢复按钮，防止误点
    setTimeout(() => {
      clearingAccounts.value[username] = false;
    }, 2000);
  }
};

const saveConfig = async () => {
  saving.value = true;
  try {
    const jsonStr = JSON.stringify(config.value);
    const res = await SaveAppConfig(jsonStr);
    if (res === "Success") {
      alert("配置已保存。Token 与代理对后续请求生效；账号与下载目录用于新任务；播放器参数用于下次播放。");
    } else {
      alert("保存失败: " + res);
    }
  } catch (err) {
    alert("保存异常: " + err);
  } finally {
    saving.value = false;
  }
};
const clearStorage = async () => {
  if (!confirm("⚠️ 确定要清空云盘吗？\n\n此操作将永久删除当前账号的所有文件，无法恢复！")) {
    return;
  }
  
  clearing.value = true;
  try {
    const res = await ClearPikPakStorage();
    if (res === "Started") {
      alert("✅ 清空任务已启动！\n\n请在日志页面查看清理进度。");
    } else if (res.startsWith("Error:")) {
      alert("❌ " + res);
    }
  } catch (err) {
    alert("操作失败: " + err);
  } finally {
    // 延迟 2 秒再恢复按钮，防止误点
    setTimeout(() => {
      clearing.value = false;
    }, 2000);
  }
};


onMounted(() => {
  loadConfig();
  loadBlockedAccounts();
});
</script>

<style scoped>
.toggle-checkbox:checked {
  right: 0;
  border-color: #db2777;
}
.toggle-checkbox:checked + .toggle-label {
  background-color: #831843;
}
.translate-x-6 {
    transform: translateX(100%);
}
</style>
