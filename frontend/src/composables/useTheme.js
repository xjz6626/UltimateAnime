import { ref, computed } from 'vue'

// 主题：'dark' = 夜空，'light' = 樱花白。通过 <html data-theme> 切换 CSS 变量。
const KEY = 'ua-theme'
const theme = ref('dark')
let initialized = false

function applyTheme(value) {
  theme.value = value === 'light' ? 'light' : 'dark'
  try {
    document.documentElement.dataset.theme = theme.value
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', theme.value === 'light' ? '#fcf5fa' : '#1b1631')
  } catch { /* 非浏览器环境 */ }
  try { localStorage.setItem(KEY, theme.value) } catch { /* 存储不可用 */ }
}

export function useTheme() {
  if (!initialized) {
    initialized = true
    let stored = null
    try { stored = localStorage.getItem(KEY) } catch { /* ignore */ }
    applyTheme(stored)
  }
  return {
    theme,
    isLight: computed(() => theme.value === 'light'),
    toggleTheme: () => applyTheme(theme.value === 'light' ? 'dark' : 'light'),
  }
}
