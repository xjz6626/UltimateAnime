/** @type {import('tailwindcss').Config} */

// 二次元主题：gray 色阶改为 CSS 变量（定义在 src/style.css）。
// 夜空主题 = 深紫色阶；樱花白主题 = 反转后的浅色阶。
// 因此页面里的 bg-gray-800 / text-gray-400 会随主题自动切换。
const shades = [50, 100, 200, 300, 400, 500, 600, 700, 800, 900, 950]
const gray = Object.fromEntries(shades.map((k) => [k, `rgb(var(--g-${k}) / <alpha-value>)`]))

module.exports = {
  content: [
    "./index.html",
    "./src/**/*.{vue,js,ts,jsx,tsx}",
  ],
  theme: {
    extend: {
      colors: {
        gray,
        sakura: {
          100: '#ffe4f1',
          200: '#ffc8e3',
          300: '#ff9fcd',
          400: '#ff77b7',
          500: '#f4509c',
        },
      },
      fontFamily: {
        sans: ['Nunito', '"HarmonyOS Sans SC"', 'MiSans', '"PingFang SC"', '"Microsoft YaHei UI"', '"Microsoft YaHei"', 'sans-serif'],
      },
      boxShadow: {
        glow: '0 0 0 1px rgba(255,159,205,0.35), 0 10px 28px -8px rgba(236,72,153,0.55)',
      },
    },
  },
  plugins: [],
}
