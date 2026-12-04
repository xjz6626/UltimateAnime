import { ref, onUnmounted } from 'vue';
import { GetAppConfig, SaveAppConfig } from '../api.js';

const cookieFields = ['bilibili_cookie', 'bilibili_cookie_base', 'bilibili_cookie_revision'];
export function useAppConfig() {
  const config = ref({
    global_settings: { pikpak_users: [''], pikpak_password: '', proxy: '' },
    local_storage: { anime_dir: '' },
    torrent_searcher: { auto_select_magnet: false },
    danmaku: { enabled: true, auto_select: false, bilibili_cookie: '' },
    player: { mpv_path: '', mpv_args: '' },
  });
  const loading = ref(true), loaded = ref(false), saving = ref(false), loadError = ref('');
  let generation = 0, sessionGeneration = 0, alive = true;
  let unsyncedCookie;
  const sameCookie = (form, cookie) => form === config.value && cookieFields.every(field => form.danmaku[field] === cookie[field]);
  const loadConfig = async () => {
    if (saving.value || !alive) return;
    const request = ++generation;
    sessionGeneration++;
    loading.value = true; loaded.value = false; loadError.value = '';
    try {
      const result = await GetAppConfig();
      if (!alive || request !== generation) return;
      result.global_settings ||= {};
      if (!result.global_settings.pikpak_users?.length) result.global_settings.pikpak_users = [''];
      result.local_storage ||= { anime_dir: '' };
      result.torrent_searcher ||= { auto_select_magnet: false };
      result.danmaku ||= { enabled: true, auto_select: false, bilibili_cookie: '' };
      result.player ||= { mpv_path: '', mpv_args: '' };
      config.value = result; loaded.value = true;
    } catch (error) {
      if (alive && request === generation) loadError.value = '加载配置失败，原文件已保留：' + error;
    } finally { if (alive && request === generation) loading.value = false; }
  };
  const refreshCookie = async (form, cookie) => {
    const request = ++sessionGeneration;
    const latest = await GetAppConfig();
    if (!alive || request !== sessionGeneration || !sameCookie(form, cookie)) return false;
    // Keep the backend's digest and revision together with the cookie. The digest
    // lets an unchanged form preserve a login completed after this read.
    for (const field of cookieFields) form.danmaku[field] = latest.danmaku[field];
    return true;
  };
  const updateBilibiliSession = () => refreshCookie(config.value, { ...config.value.danmaku });
  const saveConfig = async () => {
    if (!alive || saving.value || loading.value || !loaded.value || loadError.value) return;
    saving.value = true;
    try {
      // A saved manual edit needs its new digest before it can be submitted
      // again. Otherwise a failed read would replay that edit over a later login.
      if (unsyncedCookie) {
        const synced = await refreshCookie(unsyncedCookie.form, unsyncedCookie.cookie);
        if (!alive) return;
        if (!synced && sameCookie(unsyncedCookie.form, unsyncedCookie.cookie)) throw new Error('B 站登录信息正在更新，请稍后保存');
        unsyncedCookie = undefined;
      }
      const form = config.value, cookie = { ...form.danmaku }, session = sessionGeneration;
      const submitted = JSON.stringify(form);
      const result = await SaveAppConfig(submitted);
      if (alive && result === 'Success') {
        unsyncedCookie = { form, cookie };
        if (session === sessionGeneration) {
          try { if (await refreshCookie(form, cookie)) unsyncedCookie = undefined; }
          catch (error) { throw new Error('配置已保存，但刷新 B 站登录信息失败，请重试：' + error); }
        }
      }
      return result;
    } finally { saving.value = false; }
  };
  onUnmounted(() => { alive = false; generation++; sessionGeneration++; });
  return { config, loading, loaded, saving, loadError, loadConfig, saveConfig, updateBilibiliSession };
}
