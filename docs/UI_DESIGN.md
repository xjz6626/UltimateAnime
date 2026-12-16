# UltimateAnime UI 设计规范

> 主题：**樱花 × 星空**。可爱但不幼稚，装饰只放在品牌位和空状态，功能区保持干净。
> 本文档描述当前实现（2026-12-12），改 UI 前先读，改完同步更新。

## 1. 设计原则

1. **一套组件类走天下**：页面只用 `src/style.css` 里的组件类（`ua-card`、`btn-*`、`chip-*` 等），不要再手写渐变、圆角和阴影。
2. **图标统一用 `<UaIcon>`**：界面里不再使用 emoji 当图标。emoji 只允许出现在颜文字文案里（如 PikPak 状态的 `(｡•̀ᴗ-)✧`）。
3. **颜色走主题变量**：灰阶一律用 Tailwind `gray-*`（已映射到 CSS 变量），两套主题自动切换；不要写死 `#1b1631` 这类底色。
4. **装饰不可交互**：樱花飘落、星芒、看板猫都要 `aria-hidden="true"`，并在 `prefers-reduced-motion` 下关闭或减弱动画。
5. **点击区域 ≥ 44px**：图标按钮用 `.btn-icon`，普通按钮加 `min-h-[44px]`。

## 2. 品牌资产

| 资产 | 文件 | 用途 |
|---|---|---|
| 应用图标源文件 | `build/appicon.svg` | 唯一源；改图标只改这里 |
| 应用图标 | `build/appicon.png`（1024）、`build/windows/icon.ico`（16–256） | 由 `scripts/gen-icons.cjs` 生成，用法见脚本开头 |
| 网页 favicon | `frontend/public/favicon.svg`、`favicon.ico`、`apple-touch-icon.png` | 网页模式标签页 / 手机主屏，同样由 `scripts/gen-icons.cjs` 生成 |
| Logo 标记 | `frontend/src/assets/logo-mark.svg` | 侧栏 / 顶栏的 `.logo-badge` 内，白色樱花 + 花心播放键 |
| 加载樱花 | `frontend/src/assets/sakura.svg` | `.sakura-spinner` |
| 看板猫 | `frontend/src/assets/mascot.svg` | `.mascot` / `.mascot-sm`，只用于空状态 |

应用图标构成：樱粉→紫渐变圆角底（`#ff8cc6 → #f4509c → #7c3aed`）+ 左上高光 + 白色五瓣樱花 + 深紫花心（`#3b2363`）内粉色播放键 + 暖黄星芒（`#fff3b0`）。

## 3. 颜色

### 3.1 主题灰阶（`--g-50` ~ `--g-950`）

| 用途 | 类 | 夜空（默认） | 樱花白 |
|---|---|---|---|
| 主文字 | `text-gray-50` | `#f8f5ff` | `#1b1631` |
| 次要文字 | `text-gray-400` | `#a596cf` | `#6f5f87` |
| 占位 / 弱提示 | `text-gray-500` | `#8172ad` | `#76678e` |
| 边框 | `border-gray-700/60` | `#40366a` | `#ecdff0` |
| 卡片底 | `bg-gray-800` | `#2b2449` | `#ffffff` |
| 弹窗底 | `bg-gray-900` | `#1b1631` | `#fcf5fa` |
| 页面底 | `bg-gray-950` | `#110d21` | `#f7eef6` |

樱花白是色阶反转：`gray-50` 变成最深的文字色，`gray-900` 变成浅底。所以**不要用 `text-white` 表示“正文”**，只有渐变按钮 / 选中态等彩色底上才用 `text-white`。

### 3.2 品牌色

| Token | 值 | 用途 |
|---|---|---|
| `sakura-300` | `#ff9fcd` | 强调文字（夜空） |
| `sakura-400` | `#ff77b7` | 焦点环、hover 边框 |
| `sakura-500` | `#f4509c` | 渐变中段 |
| 紫 | `#a855f7` | 渐变末端 |
| `--accent-text` | 夜空 `#ff9fcd` / 樱花白 `#be185d` | 图标强调色、`.btn-outline` 文字 |

**主渐变（承载白字）**：`linear-gradient(135deg, #db2777, #be185d 50%, #9333ea)`，用于主按钮、导航选中、星期贴纸、NEW 丝带，两套主题通用，白字 ≥ 4.6:1。**装饰渐变**：`#ff77b7 → #f4509c → #a855f7`，只用于不放文字的 Logo 徽章和应用图标。新代码直接用 `.btn-primary`，不要再写 `bg-gradient-to-r from-pink-500 to-purple-500`。

### 3.3 语义色（胶囊 `chip-*`）

| 类 | 含义 |
|---|---|
| `chip-pink` | 品牌 / 默认标签 |
| `chip-blue` | 体积、数量等信息 |
| `chip-violet` | 来源、字幕组 |
| `chip-green` | 成功 / 已就绪 |
| `chip-amber` | 进行中 / 提醒 |
| `chip-red` | 错误 / 危险 |
| `chip-muted` | 日期等次要信息 |

### 3.4 浅色主题对比度（WCAG AA）

目标：正文 ≥ 4.5:1，图标 / 焦点环等非文字 ≥ 3:1。以页面底 `#f7eef6` 计：

| 元素 | 颜色 | 对比度 |
|---|---|---|
| 次要文字 `gray-400` | `#6f5f87` | 5.06 |
| 弱提示 `gray-500` | `#76678e` | 4.51 |
| 强调文字 / 粉色文字 | `#be185d` | 5.32 |
| 红 / 琥珀 / 蓝 / 绿 / 紫 | `#b91c1c` / `#92400e` / `#1d4ed8` / `#047857` / `#6d28d9` | 4.8 ~ 6.3 |
| 主按钮白字（加深渐变 `#db2777 → #be185d → #9333ea`） | 白 | ≥ 4.6 |

- `style.css` 末尾的「亮色兜底」会把 `text-pink-*`、`text-red-*` 等常见彩色文字类在浅色主题下自动加深；新增彩色文字类时记得补进去。
- `gray-600` 及更浅的色阶（< 3:1）**只能用于边框和装饰**，不能用于文字。
- 白字彩色底在两套主题下都用加深渐变，夜空主题同样达标；不要再把白字放在 `#ff77b7` 这类浅粉上（约 2.5:1）。

## 4. 字体与排版

- 字体栈：`Nunito` → `HarmonyOS Sans SC` → `MiSans` → `PingFang SC` → `Microsoft YaHei UI`。
- 页面标题：`.page-title`（22px / ≥640px 时 26px，800 字重），结构固定为 `图标 + 渐变文字`：
  ```html
  <h1 class="page-title"><UaIcon name="sakura" /> <span class="text-anime-gradient">我的追番</span></h1>
  ```
- 区块标题：`.section-title`（17px，800 字重，图标自动用强调色），用于设置页分组、卡片内小标题：
  ```html
  <h2 class="section-title"><UaIcon name="cloud" /> PikPak 账号</h2>
  ```
- 正文 `text-sm`，辅助说明 `text-xs text-gray-400`。

## 5. 圆角、阴影、间距

| 层级 | 圆角 | 用在 |
|---|---|---|
| 胶囊 | `999px` | `chip`、圆形按钮、进度条 |
| 控件 | `0.9rem`（≈14px） | 按钮、输入框、导航项 |
| 卡片 | `1.25rem`（20px） | `ua-card`、日志面板、登录框、骨架屏 |
| 弹窗 | `rounded-3xl`（24px） | `ua-panel` 详情 / 磁力 / 弹幕弹窗（`sm:` 以上） |

- 卡片阴影已内置在 `ua-card`；可点击卡片加 `ua-card-hover`（上浮 4px + 粉色光晕）。
- 强调光晕：Tailwind `shadow-glow`。
- 页面内边距 `p-4 sm:p-6`，卡片间距 `gap-4`。

## 6. 组件

### 按钮

| 类 | 用途 |
|---|---|
| `.btn-primary` | 每个区域最多一个的主操作（追番、保存、播放） |
| `.btn-outline` | 次要但想被看到的操作（选择弹幕） |
| `.btn-soft` | 普通操作（刷新、取消、筛选） |
| `.btn-danger` | 不可恢复的危险操作（清空云盘），必须配合二次确认 |
| `.btn-icon` | 44px 圆形纯图标按钮（关闭）；**必须写 `aria-label`** |

按钮里放图标：`<button class="btn-soft"><UaIcon name="refresh" /> 刷新</button>`，间距由按钮的 `gap` 处理，不要再加 `mr-2`。

### 卡片 / 面板

- `.ua-card`：内容卡片；`.ua-card-hover`：可点击。
- `.ua-panel`：弹窗主体（深色毛玻璃 + 粉色描边）。手机端全屏 `h-[100dvh]`，`sm:` 以上居中、圆角。

### 表单

- 输入框统一 `.ua-input`，聚焦时粉色描边 + 3px 光环。

### 状态

| 状态 | 写法 |
|---|---|
| 加载 | `.sakura-spinner`（小号 `.sakura-spinner-sm`）或 `.skeleton` 骨架屏 |
| 空状态 | `.empty-state` + `.mascot` / `.mascot-sm` + 一句提示文案 |
| 错误 | `chip-red` 或红色文字 + 可重试按钮 |
| 新内容 | `.ribbon-new` 丝带（容器需 `relative overflow-hidden`） |

### 当季新番专用

- `.day-sticker`：星期贴纸，随机微倾斜；`.is-active` 渐变实心，`.is-today` 右上黄色星点。

### 补番页与 AnimeDetailDialogs

- `views/Backlog.vue`（路由 `/backlog`，侧栏与移动端导航「补番」，图标 `search`）：用 `SearchBangumi` 搜索老番，结果卡片沿用 Discovery 的样式（`ua-card ua-card-hover`、`chip-*`、`proxyImg` + `onImgError`），支持相关度 / 评分 / 年份排序；最近 8 条搜索词存于 localStorage（`ua-backlog-history`），显示为可点击的 chip。
- 详情弹窗内可直接下载和播放：`useAnimeDetail(undefined, refresh, { autoFollow: true })`。下载、搜索磁力前若未追番，会先自动 `FollowLocal` 并提示「已加入我的追番，方便补完后续」；不传第三个参数时行为与原来完全一致。
- `components/AnimeDetailDialogs.vue`：番剧详情、磁力选择、剧集操作、一键补全确认四个弹窗，prop `detail` 传入 `useAnimeDetail()` 的返回值。目前只有补番页使用，Home / Discovery 仍保留各自的内联模板。
- 一键补全已播集：详情页按钮「一键补全已播集」（`btn-outline`，与「选择／更换 B 站弹幕」并排）。`openSeasonPlan` 取已播出、未下载且未标记看过的集调用 `PrepareSeasonDownload`，确认弹窗（`z-[60]`、`ua-panel`、`max-w-lg`）把要补的集显示为可切换按钮（`aria-pressed`，选中 `btn-primary`、未选 `btn-soft`，附「全选」「全不选」），只提交选中的集；显示已选集数、需要 / 今日剩余离线次数（可续传的集不计）、已看过自动跳过的集、每个账号 `chip`（有余量 `chip-green`，用完 `chip-muted`，格式 `账号 · 剩余/上限`）、跳过的集、`reason`（`text-red-400`）和 `warnings`（`text-amber-300`）。`can_start` 为假时「开始补全」禁用。
- 确认后调用 `StartSeasonDownload`，后端逐集自动找单集资源并加入下载队列；进度通过 `season-download-progress`、结果通过 `season-download-done` 事件推送，显示在 `operationMessage`（「正在找资源 3/12」「N 集已加入下载队列，M 集未能开始（原因）」）。每集占 1 次 PikPak 离线次数（每账号约 3 次/天，按本机记录估算），不提供整季合集：免费账号云盘仅 6 GB，放不下 12 集合集。

## 7. 图标

实现：`src/components/icons.js`（图标数据）+ `src/components/UaIcon.vue`（渲染）。

**规格**：24×24 网格，线性描边 1.8px，圆角端点和拐角，颜色 `currentColor`；需要实心的局部（播放、星星、实心心）在路径上写 `fill="currentColor"`。默认尺寸 `1.15em`，跟随文字大小；需要固定尺寸时加 `h-* w-*`。

```html
<UaIcon name="search" />                 <!-- 跟随文字 -->
<UaIcon name="close" class="h-5 w-5" />  <!-- 固定尺寸 -->
```

**图标对照表**

| 名称 | 含义 | 名称 | 含义 |
|---|---|---|---|
| `sakura` | 我的追番 | `film` | 继续观看 |
| `sparkles` | 当季新番 | `tv` | 播放器设置 |
| `download` | 下载任务 | `message` | B 站弹幕 |
| `settings` | 系统设置 | `magnet` | 磁力 |
| `book` | 运行日志 | `cloud` | PikPak 账号 |
| `search` | 搜索 | `globe` | 远端网页 |
| `trash` | 删除 / 清空 | `code` | 高级设置 |
| `save` | 保存 | `package` | 文件体积 |
| `close` | 关闭 | `user` | 来源 / 字幕组 |
| `check` | 已观看 | `calendar` | 日期 |
| `refresh` | 刷新 / 重试 | `star` | 评分 |
| `play` / `pause` | 播放 / 暂停 | `music` | 自动播放提示 |
| `heart` / `heart-fill` | 追番 / 已追番 | `alert` | 警告 |
| `sun` / `moon` | 主题切换 | | |

**新增图标**：在 `icons.js` 按上面的规格添加，名称用小写短横线。`src/icons.test.js` 会检查所有 `<UaIcon name="...">` 都存在于图标集，并禁止图标数据里出现脚本或事件属性。

**无障碍**：`UaIcon` 默认 `aria-hidden`。纯图标按钮必须在按钮上写 `aria-label`（和 `title`）。

## 8. 主题与动效

- 主题切换：`useTheme()`，写入 `localStorage('ua-theme')`，`index.html` 在首帧前应用，避免闪烁。
- 背景：夜空 = 深紫渐变 + 星点闪烁；樱花白 = 浅粉紫渐变，无星点。
- 动效节奏：交互反馈 0.15s；卡片 / 导航弹性 0.25s `cubic-bezier(.34,1.56,.64,1)`；页面切换 0.22s 上浮淡入。
- `prefers-reduced-motion`：关闭樱花飘落、看板猫晃动、骨架屏闪光和所有位移，只保留淡入。
- 页面隐藏时暂停樱花动画（`sakuraPaused`）。

## 9. 文案语气

- 品牌位和空状态可以俏皮（“今天也要好好追番哦 ♪”、颜文字）。
- 按钮、错误、确认框要直白：说清楚发生了什么、怎么办。确认框不加 emoji，例如“确定要清空云盘吗？此操作将永久删除……无法恢复！”。

## 10. 新页面检查清单

- [ ] 标题用 `.page-title` + `UaIcon` + `text-anime-gradient`
- [ ] 只用组件类，没有手写渐变 / 写死底色
- [ ] 图标全部是 `UaIcon`，纯图标按钮有 `aria-label`
- [ ] 两套主题都看过，浅色下文字对比度足够
- [ ] 加载、空、错误三种状态都有
- [ ] 点击区域 ≥ 44px，手机宽度下不溢出
- [ ] `npm run build` 和 `npm test` 通过
