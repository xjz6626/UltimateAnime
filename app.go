package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	// 统一使用 UltimateAnime 作为模块前缀
	"UltimateAnime/pkg/bangumi"
	"UltimateAnime/pkg/config"
	"UltimateAnime/pkg/crawler"
	"UltimateAnime/pkg/imgproxy"
	"UltimateAnime/pkg/pikpak"
	"UltimateAnime/pkg/storage"
)

// App application struct
type App struct {
	ctx           context.Context
	configMgr     *config.Manager
	pikpakClient  *pikpak.PikPakClient
	bangumiClient *bangumi.BangumiClient
	crawler       *crawler.Crawler
	imgProxy      *imgproxy.Proxy     // 图片代理服务
	logHistory    []map[string]string // 日志历史
	logMu         sync.RWMutex
	jsonCacheMu   sync.RWMutex
	followMu      sync.Mutex
	// Lock order: downloadMu before followMu/danmakuMu; never take downloadMu while holding followMu.
	downloadMu            sync.Mutex
	downloads             map[string]DownloadTask
	downloadDanmaku       map[string]context.CancelFunc
	downloadDanmakuTokens map[string]uint64 // owner job of each downloadDanmaku entry; protected by downloadMu
	downloadDanmakuSeq    uint64            // protected by downloadMu
	downloadPersist       downloadPersistState
	downloadClientMu      sync.Mutex
	downloadClients       map[string]cachedDownloadClient // non-current task accounts; protected by downloadClientMu
	downloadSlots         chan struct{}
	downloadRuns          map[string]*downloadRun
	workCtx               context.Context
	workCancel            context.CancelFunc
	playerMu              sync.Mutex
	playerSessions        map[string]*playerSession
	embeddedPlayer        *embeddedPlayback
	nextPlayback          *NextPlayback
	nextPlaybackCancel    context.CancelFunc
	calendarMu            sync.Mutex
	calendarRefresh       chan struct{}
	airingMu              sync.Mutex
	airingRefreshing      bool
	progressMu            sync.Mutex
	progressRefreshing    map[int]bool
	mappingMu             sync.Mutex
	mappingRefresh        chan struct{}
	searchMu              sync.Mutex
	danmakuMu             sync.Mutex
	bilibiliLoginMu       sync.Mutex
	bilibiliLogin         *bilibiliLoginSession
	searches              map[string]context.CancelFunc
	webEvents             *webEventHub
	webMu                 sync.Mutex
	webServers            []*http.Server
	loginMu               sync.Mutex
	storageClearMu        sync.Mutex
	storageClearing       map[string]struct{} // accounts with a running ClearPikPakStorage; protected by storageClearMu
	taskMu                sync.Mutex
	accountMu             sync.Mutex
	accountUsage          map[string]int
	accountClearing       map[string]bool
	stateMu               sync.RWMutex
	currentAccountIndex   int               // 当前使用的账号索引
	blockedAccounts       map[string]string // 账号封禁状态 map[username]date (YYYY-MM-DD)
	offlineUsageMemory    offlineUsageData
}

type bangumiCacheEntry[T any] struct {
	FetchedAt time.Time `json:"fetched_at"`
	Data      T         `json:"data"`
}

type bangumiSubjectCache struct {
	Subject  bangumi.SubjectDetail `json:"subject"`
	Episodes []bangumi.Episode     `json:"episodes"`
}

var windowsPathReplacer = strings.NewReplacer(
	"<", "_",
	">", "_",
	":", "_",
	"\"", "_",
	"/", "_",
	"\\", "_",
	"|", "_",
	"?", "_",
	"*", "_",
)

var windowsReservedNames = map[string]struct{}{
	"CON":  {},
	"PRN":  {},
	"AUX":  {},
	"NUL":  {},
	"COM1": {},
	"COM2": {},
	"COM3": {},
	"COM4": {},
	"COM5": {},
	"COM6": {},
	"COM7": {},
	"COM8": {},
	"COM9": {},
	"LPT1": {},
	"LPT2": {},
	"LPT3": {},
	"LPT4": {},
	"LPT5": {},
	"LPT6": {},
	"LPT7": {},
	"LPT8": {},
	"LPT9": {},
}

func sanitizePathSegment(name string) string {
	cleaned := strings.TrimSpace(name)
	cleaned = windowsPathReplacer.Replace(cleaned)
	cleaned = strings.TrimRight(cleaned, ". ")
	if cleaned == "" {
		return "unnamed"
	}

	if _, isReserved := windowsReservedNames[strings.ToUpper(cleaned)]; isReserved {
		cleaned = "_" + cleaned
	}

	return cleaned
}

func (a *App) getCacheDir() string {
	return filepath.Join(a.dataDir(), "cache")
}

func (a *App) loadJSONCache(path string, target any) (bool, error) {
	a.jsonCacheMu.RLock()
	data, err := os.ReadFile(path)
	a.jsonCacheMu.RUnlock()
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}

	if err := json.Unmarshal(data, target); err != nil {
		return false, err
	}
	return true, nil
}

func (a *App) saveJSONCache(path string, payload any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	a.jsonCacheMu.Lock()
	defer a.jsonCacheMu.Unlock()
	return storage.WriteAtomic(path, data)
}

// NewApp creates a new App application struct
func NewApp() *App {
	// 1. 初始化配置管理器 (自动读取 config.json)
	cfgMgr := config.NewManager()

	// 2. 初始化 Bangumi 客户端
	// 从配置中读取 Token (复刻 bangumi_api.py 的逻辑)
	bgmToken := cfgMgr.Data.GlobalSettings.BangumiApiToken
	proxy := cfgMgr.Data.GlobalSettings.Proxy
	bgmClient := bangumi.NewClient(bgmToken, proxy)

	// 3. 初始化资源爬虫 (复刻 search_torrents.py 的逻辑)
	// 从配置中读取 torrent_api_url (默认 api.animes.garden)
	torrentApiUrl := cfgMgr.Data.GlobalSettings.TorrentApiUrl
	// 各数据源统一使用保存的代理配置。
	crawlerClient := crawler.NewCrawler(torrentApiUrl, proxy)

	// 4. 初始化图片代理服务（用于绕过 Webview 直连 bgm.tv 被切的问题）
	imgProxySvc := imgproxy.New(filepath.Join(filepath.Dir(cfgMgr.ConfigPath), "cache", "images"))
	imgProxySvc.SetProxy(proxy)

	return &App{
		configMgr:       cfgMgr,
		bangumiClient:   bgmClient,
		crawler:         crawlerClient,
		imgProxy:        imgProxySvc,
		logHistory:      make([]map[string]string, 0),
		webEvents:       newWebEventHub(),
		blockedAccounts: make(map[string]string),
	}
}

// startup is called when the app starts
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.workCtx, a.workCancel = context.WithCancel(ctx)
	if a.imgProxy != nil {
		a.imgProxy.Mux().HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
			client := a.currentPikPakClient()
			if client == nil {
				http.Error(w, "PikPak 尚未连接", http.StatusServiceUnavailable)
				return
			}
			client.ServeStream(w, r)
		})
	}

	// 🖼️ 立即启动图片代理服务（独立于 PikPak，不依赖登录）
	if a.imgProxy != nil {
		if err := a.imgProxy.Start("54321"); err != nil {
			fmt.Printf("❌ [ImgProxy] 启动失败: %v\n", err)
		}
	}
	a.startWebServer(a.workCtx)
	if _, err := a.GetDownloadTasks(); err != nil {
		a.Log("ERROR", "读取下载任务失败: "+err.Error())
	}
	go a.refreshCalendarLoop(ctx)
	a.Log("INFO", "PikPak 将在开始下载时连接")
}

func (a *App) refreshCalendarLoop(ctx context.Context) {
	refresh := func() {
		if _, err := a.GetBangumiCalendar(); err != nil {
			a.Log("WARN", fmt.Sprintf("后台刷新新番日历失败: %v", err))
		}
	}
	refresh()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		}
	}
}

func (a *App) currentPikPakClient() *pikpak.PikPakClient {
	a.stateMu.RLock()
	defer a.stateMu.RUnlock()
	return a.pikpakClient
}

func (a *App) activatePikPakClient(client *pikpak.PikPakClient, index int) {
	a.stateMu.Lock()
	previous := a.pikpakClient
	a.pikpakClient = client
	if index >= 0 {
		a.currentAccountIndex = index
	}
	a.stateMu.Unlock()
	if previous != nil && previous != client {
		previous.CloseIdleConnections()
	}
	a.Log("SUCCESS", "PikPak 登录成功")
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "pikpak-status", "Success")
	}
	a.webEvents.publish("pikpak-status", "Success")
}

// --- 1. 用户认证 & 基础功能 ---

// Login 登录 PikPak (前端调用)
func (a *App) Login(username, password string) string {
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	fmt.Printf("💻 登录请求: %s\n", username)

	// 初始化 PikPak 客户端
	proxy := a.configMgr.Snapshot().GlobalSettings.Proxy
	client := pikpak.NewPikPakClient(username, password, proxy)

	// 尝试登录
	if err := client.LoginContext(a.taskContext()); err != nil {
		client.CloseIdleConnections()
		return fmt.Sprintf("Error: %v", err)
	}

	// 登录成功，保存实例
	a.activatePikPakClient(client, -1)

	return "Success"
}

// SaveBangumiToken 保存 Bangumi Token 到配置文件
func (a *App) SaveBangumiToken(token string, uid string) string {
	if err := a.configMgr.SetBangumiToken(token, uid); err != nil {
		return fmt.Sprintf("Error: %v", err)
	}
	// 实时更新当前客户端状态，无需重启
	a.bangumiClient.SetToken(token)

	return "Success"
}

// --- 2. 资源管理 (PikPak) ---

// GetFileList 获取网盘文件列表
func (a *App) GetFileList(parentID string) ([]pikpak.File, error) {
	fmt.Printf("📂 [PikPak] 获取文件列表, ParentID: %s\n", parentID)
	client := a.currentPikPakClient()
	if client == nil {
		return nil, fmt.Errorf("请先登录 PikPak")
	}
	return client.FileListContext(a.taskContext(), parentID)
}

// GetPlayLink 获取播放链接 (返回本地代理地址)
func (a *App) GetPlayLink(fileID string) string {
	fmt.Printf("▶️ [PikPak] 获取播放链接: %s\n", fileID)
	// 直接返回流式代理地址，前端 <video> 标签可用
	return fmt.Sprintf("http://127.0.0.1:54321/stream?id=%s", fileID)
}

// AddTask 添加离线下载任务 (磁力/URL)
func (a *App) AddTask(magnet string) string {
	client := a.currentPikPakClient()
	if client == nil {
		if err := a.loginForDownload(); err != nil {
			return fmt.Sprintf("Error: PikPak 登录失败: %v", err)
		}
		client = a.currentPikPakClient()
	}

	task, _, err := a.addOfflineTaskWithRecovery(client, magnet, len(a.configMgr.Snapshot().GlobalSettings.PikPakUsers), a.nextPikPakClient)
	if err != nil {
		return fmt.Sprintf("Error: %v", err)
	}
	// 返回格式: Success|任务ID|文件名
	return fmt.Sprintf("Success|%s|%s", task.ID, task.Name)
}

// GetTasks 获取离线任务列表 (用于前端进度条)
func (a *App) GetTasks() ([]pikpak.OfflineTask, error) {
	// fmt.Println("🔄 [PikPak] 刷新任务列表") // 轮询太频繁，暂不打印
	client := a.currentPikPakClient()
	if client == nil {
		return nil, fmt.Errorf("not logged in")
	}
	// false = 只获取进行中/出错的任务，不看已完成的历史
	return client.OfflineListContext(a.taskContext(), false)
}

// DeleteTask 删除任务
func (a *App) DeleteTask(taskID string) string {
	fmt.Printf("🗑️ [PikPak] 删除任务: %s\n", taskID)
	client := a.currentPikPakClient()
	if client == nil {
		return "Error: Not logged in"
	}
	// true 表示同时删除源文件，false 表示只删除任务记录
	if err := client.DeleteTaskContext(a.taskContext(), taskID, false); err != nil {
		return fmt.Sprintf("Error: %v", err)
	}
	return "Success"
}

// --- 3. 动漫信息 (Bangumi API) ---

// GetBangumiCalendar 获取新番日历
func (a *App) GetBangumiCalendar() ([]bangumi.CalendarItem, error) {
	fmt.Println("📅 [Bangumi] 获取新番日历...")
	airings := a.GetFollowAirings()
	follows := a.GetLocalFollows()
	cachePath := filepath.Join(a.getCacheDir(), "bangumi_calendar.json")
	a.calendarMu.Lock()
	var cache bangumiCacheEntry[[]bangumi.CalendarItem]
	cacheLoaded, cacheErr := a.loadJSONCache(cachePath, &cache)
	if cacheErr != nil {
		a.Log("WARN", fmt.Sprintf("读取日历缓存失败: %v", cacheErr))
	}

	if cacheLoaded && sameLocalDay(cache.FetchedAt, time.Now()) {
		a.calendarMu.Unlock()
		a.Log("INFO", "使用本地 Bangumi 日历缓存")
		return mergeFollowedContinuations(cache.Data, follows, airings, time.Now()), nil
	}

	if pending := a.calendarRefresh; pending != nil {
		a.calendarMu.Unlock()
		if cacheLoaded {
			return mergeFollowedContinuations(cache.Data, follows, airings, time.Now()), nil
		}
		select {
		case <-pending:
			return a.GetBangumiCalendar()
		case <-a.taskContext().Done():
			return nil, a.taskContext().Err()
		}
	}
	pending := make(chan struct{})
	a.calendarRefresh = pending
	a.calendarMu.Unlock()
	defer func() { a.calendarMu.Lock(); a.calendarRefresh = nil; close(pending); a.calendarMu.Unlock() }()
	data, err := a.bangumiClient.GetCalendarContext(a.taskContext())
	if err != nil {
		if cacheLoaded {
			a.Log("WARN", fmt.Sprintf("获取日历失败，使用本地缓存: %v", err))
			return mergeFollowedContinuations(cache.Data, follows, airings, time.Now()), nil
		}
		return nil, err
	}

	_ = a.saveJSONCache(cachePath, bangumiCacheEntry[[]bangumi.CalendarItem]{
		FetchedAt: time.Now(),
		Data:      data,
	})

	return mergeFollowedContinuations(data, follows, airings, time.Now()), nil
}

// SearchBangumi 搜索番剧信息
func (a *App) SearchBangumi(keyword string) ([]bangumi.Subject, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return []bangumi.Subject{}, nil
	}
	fmt.Printf("🔍 [Bangumi] 搜索番剧: %s\n", keyword)
	return a.bangumiClient.SearchSubject(keyword)
}

// GetMyCollection 获取我的在看列表 (需要 Token)
func (a *App) GetMyCollection() ([]bangumi.UserCollection, error) {
	fmt.Println("📚 [Bangumi] 获取我的收藏...")
	// 如果 config.json 里配了 user_id 就用，否则用 "me"
	uid := a.configMgr.Snapshot().GlobalSettings.BangumiUserID
	if uid == "" {
		uid = "me"
	}
	return a.bangumiClient.GetUserCollection(uid)
}

// --- 4. 资源搜索 (Crawler API) ---

// SearchResource 从 AnimeGarden 和蜜柑计划搜索磁力链接
func (a *App) SearchResource(keyword string) ([]crawler.TorrentItem, error) {
	fmt.Printf("🔍 [Crawler] 搜索资源: %s\n", keyword)

	// 使用 config.json 里配置的 API URL 进行搜索
	items, err := a.crawler.SearchResource(keyword)
	if err != nil {
		return nil, fmt.Errorf("搜索失败: %v", err)
	}

	return items, nil
}

// Log 发送日志到前端
func (a *App) Log(level, message string) {
	// 打印到控制台
	fmt.Printf("[%s] %s\n", level, message)

	logEntry := map[string]string{
		"level":   level,
		"message": message,
		"time":    time.Now().Format("2006-01-02 15:04:05"),
	}

	// 保存到历史
	a.logMu.Lock()
	a.logHistory = append(a.logHistory, logEntry)
	// 限制历史长度
	if len(a.logHistory) > 1000 {
		a.logHistory = a.logHistory[1:]
	}
	a.logMu.Unlock()

	// 发送到前端
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "log-message", logEntry)
	}
	a.webEvents.publish("log-message", logEntry)
}

// GetLogs 获取日志历史
func (a *App) GetLogs() []map[string]string {
	a.logMu.RLock()
	defer a.logMu.RUnlock()
	return append([]map[string]string(nil), a.logHistory...)
}

// GetPikPakStatus 获取 PikPak 登录状态
func (a *App) GetPikPakStatus() string {
	if a.currentPikPakClient() != nil {
		return "Success"
	}
	return "未登录"
}

// UpdateCollectionStatus 更新番剧收藏状态
func (a *App) UpdateCollectionStatus(subjectID int, status int) string {
	a.Log("INFO", fmt.Sprintf("更新收藏状态: ID=%d, Status=%d", subjectID, status))
	if err := a.bangumiClient.UpdateCollectionStatus(subjectID, status); err != nil {
		a.Log("ERROR", fmt.Sprintf("更新失败: %v", err))
		return fmt.Sprintf("Error: %v", err)
	}
	return "Success"
}

// GetAppConfig 获取当前配置
func (a *App) GetAppConfig() (config.AppConfig, error) {
	return a.configMgr.Snapshot(), a.configMgr.LoadError()
}

// GetAutoSelectMagnet 只暴露磁力选择模式，网页端无需读取包含账号密码的完整配置。
func (a *App) GetAutoSelectMagnet() bool {
	return a.configMgr.Snapshot().TorrentSearcher.AutoSelectMagnet
}

// SaveAppConfig 保存配置
func (a *App) SaveAppConfig(jsonStr string) string {
	a.Log("INFO", "保存配置...")
	newConfig := config.NewDefaultConfig()
	if strings.TrimSpace(jsonStr) == "null" {
		return "Error: 配置不能为空"
	}
	if err := json.Unmarshal([]byte(jsonStr), &newConfig); err != nil {
		return fmt.Sprintf("Error: 解析配置失败 %v", err)
	}

	if _, err := parsePlayerArgs(newConfig.Player.MPVArgs); err != nil {
		return "Error: " + err.Error()
	}
	a.taskMu.Lock()
	defer a.taskMu.Unlock()
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	oldConfig := a.configMgr.Snapshot()
	newConfig.GlobalSettings.DisabledAccounts = oldConfig.GlobalSettings.DisabledAccounts
	newConfig.GlobalSettings.QuotaBlockedUntil = oldConfig.GlobalSettings.QuotaBlockedUntil
	if err := a.configMgr.Replace(newConfig); err != nil {
		return fmt.Sprintf("Error: 保存文件失败 %v", err)
	}
	if !newConfig.Player.AutoNext {
		a.CancelNextPlayback()
	}
	if oldConfig.GlobalSettings.PikPakPassword != newConfig.GlobalSettings.PikPakPassword ||
		oldConfig.GlobalSettings.Proxy != newConfig.GlobalSettings.Proxy ||
		!slices.Equal(oldConfig.GlobalSettings.PikPakUsers, newConfig.GlobalSettings.PikPakUsers) {
		a.stateMu.Lock()
		if a.pikpakClient != nil {
			a.pikpakClient.CloseIdleConnections()
		}
		a.pikpakClient = nil
		a.currentAccountIndex = 0
		a.stateMu.Unlock()
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "pikpak-status", "未登录")
		}
		a.webEvents.publish("pikpak-status", "未登录")
	}

	// 实时应用部分配置
	if a.bangumiClient != nil {
		a.bangumiClient.Configure(newConfig.GlobalSettings.BangumiApiToken, newConfig.GlobalSettings.Proxy)
	}

	// 同步更新图片代理的上游代理地址
	if a.imgProxy != nil {
		a.imgProxy.SetProxy(newConfig.GlobalSettings.Proxy)
	}
	if a.crawler != nil {
		a.crawler.Configure(newConfig.GlobalSettings.TorrentApiUrl, newConfig.GlobalSettings.Proxy)
	}

	return "Success"
}

// FollowedItem 本地追番条目
type FollowedItem struct {
	SubjectID      int                         `json:"subject_id"`
	Name           string                      `json:"name"`
	NameCN         string                      `json:"name_cn"`
	Image          string                      `json:"image"`
	AirDate        string                      `json:"air_date"`
	AddedAt        string                      `json:"added_at"`
	Playback       map[string]PlaybackProgress `json:"playback,omitempty"`
	WatchOverrides map[string]bool             `json:"watch_overrides,omitempty"`
	Archived       bool                        `json:"archived,omitempty"`
	WatchedEps     []float64                   `json:"watched_eps"`     // 已观看的集数 (Sort)
	DownloadedEps  []float64                   `json:"downloaded_eps"`  // 已下载的集数 (Sort)
	EpisodeMagnets map[string]string           `json:"episode_magnets"` // 集数对应的磁力链接 (key: sort, value: magnet)
	LocalFiles     map[string]string           `json:"local_files"`     // 本地文件路径 (key: sort, value: path)
}

// FollowLocal restores a collection without discarding its media or history.
func (a *App) FollowLocal(item bangumi.Subject) string {
	if item.ID <= 0 {
		return "Error: 无效的番剧 ID"
	}
	return a.updateLibrary(func(list *[]FollowedItem) error {
		for i := range *list {
			if (*list)[i].SubjectID == item.ID {
				(*list)[i].Archived = false
				return nil
			}
		}
		image := item.Images.Large
		if image == "" {
			image = item.Images.Common
		}
		*list = append(*list, FollowedItem{SubjectID: item.ID, Name: item.Name, NameCN: item.NameCN, Image: image, AirDate: item.AirDate, AddedAt: time.Now().Format("2006-01-02 15:04:05"), WatchedEps: []float64{}, DownloadedEps: []float64{}, EpisodeMagnets: map[string]string{}, LocalFiles: map[string]string{}})
		return nil
	})
}

func (a *App) ToggleEpisodeWatched(subjectID int, epSort float64) string {
	return a.updateLibraryItem(subjectID, func(item *FollowedItem) error {
		if slices.Contains(item.WatchedEps, epSort) {
			item.WatchedEps = slices.DeleteFunc(item.WatchedEps, func(v float64) bool { return v == epSort })
		} else {
			item.WatchedEps = append(item.WatchedEps, epSort)
		}
		if item.WatchOverrides == nil {
			item.WatchOverrides = map[string]bool{}
		}
		item.WatchOverrides[fmt.Sprint(epSort)] = slices.Contains(item.WatchedEps, epSort)
		return nil
	})
}

// SearchEpisodeMagnet 搜索集数磁力链接
func (a *App) SearchEpisodeMagnet(subjectID int, epSort float64) string {
	a.Log("INFO", fmt.Sprintf("搜索磁力: ID=%d, Ep=%v", subjectID, epSort))

	// 1. 获取追番信息
	list, loadErr := a.readLibrary()
	if loadErr != nil {
		return "Error: " + loadErr.Error()
	}
	var targetItem *FollowedItem

	for i, v := range list {
		if v.SubjectID == subjectID {
			targetItem = &list[i]
			break
		}
	}

	if targetItem == nil {
		return "Error: 请先追番"
	}

	// 2. 检查本地缓存
	epKey := fmt.Sprintf("%v", epSort)
	if magnet, ok := targetItem.EpisodeMagnets[epKey]; ok && magnet != "" {
		a.Log("INFO", "命中本地磁力缓存")
		return magnet
	}

	// 3. 构造搜索关键词
	keywords, err := a.episodeSearchKeywords(subjectID, "")
	if err != nil {
		return fmt.Sprintf("Error: %v", err)
	}

	// 4. 调用爬虫
	res, err := a.crawler.SearchEpisode(keywords, epSort)
	if err != nil {
		a.Log("WARN", fmt.Sprintf("搜索失败: %v", err))
		return fmt.Sprintf("Error: %v", err)
	}
	a.Log("INFO", fmt.Sprintf("自动优选资源: %s (来源: %s)", res.Title, res.Source))

	if saved := a.SaveEpisodeMagnet(subjectID, epSort, res.Magnet); saved != "Success" {
		return saved
	}

	return res.Magnet
}

// SearchEpisodeMagnetList 搜索集数磁力链接，返回候选列表
func (a *App) SearchEpisodeMagnetList(subjectID int, epSort float64, customKeywords string) ([]crawler.TorrentItem, error) {
	a.Log("INFO", fmt.Sprintf("搜索磁力列表: ID=%d, Ep=%v, Keywords=%s", subjectID, epSort, customKeywords))

	// 1. 构造搜索关键词
	keywords, err := a.episodeSearchKeywords(subjectID, customKeywords)
	if err != nil {
		return nil, err
	}

	// 2. 调用爬虫获取候选列表
	return a.crawler.SearchEpisodeList(keywords, epSort)
}

func (a *App) SaveEpisodeMagnet(subjectID int, epSort float64, magnet string) string {
	return a.updateLibraryItem(subjectID, func(item *FollowedItem) error {
		if item.EpisodeMagnets == nil {
			item.EpisodeMagnets = map[string]string{}
		}
		item.EpisodeMagnets[fmt.Sprint(epSort)] = magnet
		return nil
	})
}

func (a *App) UnfollowLocal(subjectID int) string {
	return a.updateLibraryItem(subjectID, func(item *FollowedItem) error { item.Archived = true; return nil })
}

// AnimeDetail 聚合的动漫详情
type AnimeDetail struct {
	Subject        bangumi.SubjectDetail `json:"subject"`
	Episodes       []bangumi.Episode     `json:"episodes"`
	CurrentEpisode float64               `json:"current_episode"` // 当前更新到的集数
	ProgressSource string                `json:"progress_source"`
	IsFollowed     bool                  `json:"is_followed"`
	WatchedEps     []float64             `json:"watched_eps"`     // 已观看集数
	DownloadedEps  []float64             `json:"downloaded_eps"`  // 已下载集数
	EpisodeMagnets map[string]string     `json:"episode_magnets"` // 集数对应的磁力链接
}

// GetAnimeDetail 获取动漫详细信息 (包含集数更新情况)
func (a *App) GetAnimeDetail(subjectID int) (*AnimeDetail, error) {
	a.Log("INFO", fmt.Sprintf("获取动漫详情: %d", subjectID))

	cachePath := filepath.Join(a.getCacheDir(), fmt.Sprintf("bangumi_subject_%d.json", subjectID))
	var cache bangumiCacheEntry[bangumiSubjectCache]
	cacheLoaded, cacheErr := a.loadJSONCache(cachePath, &cache)
	if cacheErr != nil {
		a.Log("WARN", fmt.Sprintf("读取详情缓存失败: %v", cacheErr))
	}

	var subject *bangumi.SubjectDetail
	var episodes []bangumi.Episode

	if cacheLoaded && time.Since(cache.FetchedAt) < episodeProgressTTL {
		a.Log("INFO", "使用本地 Bangumi 详情缓存")
		subject = &cache.Data.Subject
		episodes = cache.Data.Episodes
	} else {
		// 1. 获取基本详情
		fetchedSubject, err := a.bangumiClient.GetSubjectDetail(subjectID)
		if err != nil {
			if cacheLoaded {
				a.Log("WARN", fmt.Sprintf("获取详情失败，使用本地缓存: %v", err))
				subject = &cache.Data.Subject
				episodes = cache.Data.Episodes
			} else {
				return nil, err
			}
		} else {
			subject = fetchedSubject
			// 2. 获取剧集列表
			fetchedEpisodes, err := a.bangumiClient.GetSubjectEpisodes(subjectID)
			if err != nil {
				// 如果获取剧集失败，降级处理
				a.Log("WARN", fmt.Sprintf("获取剧集失败: %v", err))
				if cacheLoaded {
					episodes = cache.Data.Episodes
				} else {
					episodes = []bangumi.Episode{}
				}
			} else {
				episodes = fetchedEpisodes
				_ = a.saveJSONCache(cachePath, bangumiCacheEntry[bangumiSubjectCache]{
					FetchedAt: time.Now(),
					Data: bangumiSubjectCache{
						Subject:  *subject,
						Episodes: episodes,
					},
				})
			}
		}
	}

	// Prefer confirmed airing schedules; Bangumi dates remain the offline fallback.
	progress := a.subjectEpisodeProgress(subjectID, time.Now())
	currentEp := currentEpisode(episodes, progress, time.Now())
	episodes = includeAiredEpisodes(episodes, currentEp)
	progressSource := "Bangumi"
	if progress.Available {
		progressSource = "AniList"
	}

	// 4. 检查是否已追番及观看进度
	isFollowed := false
	watchedEps := []float64{}
	downloadedEps := []float64{}
	episodeMagnets := make(map[string]string)
	localFollows, loadErr := a.readLibrary()
	if loadErr != nil {
		return nil, loadErr
	}
	for _, f := range localFollows {
		if f.SubjectID == subjectID {
			isFollowed = !f.Archived
			watchedEps = f.WatchedEps
			downloadedEps = f.DownloadedEps
			episodeMagnets = f.EpisodeMagnets
			break
		}
	}

	return &AnimeDetail{
		Subject:        *subject,
		Episodes:       episodes,
		CurrentEpisode: currentEp,
		ProgressSource: progressSource,
		IsFollowed:     isFollowed,
		WatchedEps:     watchedEps,
		DownloadedEps:  downloadedEps,
		EpisodeMagnets: episodeMagnets,
	}, nil
}

func isPikPakStorageError(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "file_space_not_enough") || strings.Contains(message, "api error 8")
}

func isPikPakQuotaError(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "task_daily_create_limit") || strings.Contains(message, "api error 11")
}

func (a *App) nextPikPakClient() (*pikpak.PikPakClient, error) {
	return a.nextPikPakClientContext(a.taskContext())
}

func (a *App) nextPikPakClientContext(ctx context.Context) (*pikpak.PikPakClient, error) {
	if err := a.switchToNextAccountContext(ctx); err != nil {
		return nil, err
	}
	return a.currentPikPakClient(), nil
}

// addOfflineTaskWithRecovery 空间不足时先清空并重试，确认次数耗尽后才切换账号。
func (a *App) addOfflineTaskWithRecovery(client *pikpak.PikPakClient, magnet string, accountCount int, switchAccount func() (*pikpak.PikPakClient, error)) (*pikpak.OfflineTask, *pikpak.PikPakClient, error) {
	return a.addOfflineTaskWithContext(a.taskContext(), client, magnet, accountCount, switchAccount)
}

func (a *App) addOfflineTaskWithContext(ctx context.Context, client *pikpak.PikPakClient, magnet string, accountCount int, switchAccount func() (*pikpak.PikPakClient, error)) (*pikpak.OfflineTask, *pikpak.PikPakClient, error) {
	return a.createOfflineTask(ctx, client, magnet, accountCount, switchAccount, nil)
}

func (a *App) createOfflineTask(ctx context.Context, client *pikpak.PikPakClient, magnet string, accountCount int, switchAccount func() (*pikpak.PikPakClient, error), retain func(func())) (*pikpak.OfflineTask, *pikpak.PikPakClient, error) {
	if err := lockContext(ctx, &a.taskMu); err != nil {
		return nil, nil, err
	}
	defer a.taskMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if current := a.currentPikPakClient(); current != nil {
		client = current
	}
	if client != nil && a.isAccountBlocked(client.Username) {
		if err := a.loginForDownloadContext(ctx); err != nil {
			return nil, nil, err
		}
		client = a.currentPikPakClient()
	}
	if client == nil {
		return nil, nil, fmt.Errorf("PikPak 尚未登录")
	}
	if accountCount < 1 {
		accountCount = 1
	}
	for accountAttempt := 0; accountAttempt < accountCount; accountAttempt++ {
		// Local bookkeeping says today's submissions are spent: move on instead of wasting a request.
		if accountAttempt < accountCount-1 && switchAccount != nil && a.offlineRemaining(client.Username) <= 0 {
			a.Log("INFO", fmt.Sprintf("账号 %s 今日离线次数已用完，切换账号", client.Username))
			if nextClient, switchErr := switchAccount(); switchErr == nil && nextClient != nil {
				client = nextClient
				continue
			}
		}
		release, usageErr := a.usePikPakAccount(client.Username)
		if usageErr != nil {
			return nil, nil, usageErr
		}
		// A successful persistent task takes ownership of this lease.
		retained := false
		defer func() {
			if !retained {
				release()
			}
		}()
		cleared := false
		for {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			a.Log("INFO", fmt.Sprintf("正在通过账号 %s 添加离线任务", client.Username))
			task, err := client.OfflineDownloadContext(ctx, magnet, "", "")
			if err == nil {
				a.recordOfflineSubmit(client.Username)
				if retain != nil {
					retain(release)
					retained = true
				}
				return task, client, nil
			}
			if cancelErr := ctx.Err(); cancelErr != nil {
				return nil, nil, cancelErr
			}
			if isPikPakStorageError(err) {
				if cleared {
					return nil, nil, fmt.Errorf("账号 %s 清空后仍空间不足: %w", client.Username, err)
				}
				a.Log("WARN", fmt.Sprintf("账号 %s 空间不足，正在永久清空云盘后重试", client.Username))
				if clearErr := a.clearPikPakAccount(ctx, client, true); clearErr != nil {
					return nil, nil, fmt.Errorf("账号 %s 清空云盘失败: %w", client.Username, clearErr)
				}
				cleared = true
				a.Log("SUCCESS", fmt.Sprintf("账号 %s 云盘已清空，重试当前账号", client.Username))
				continue
			}
			if !isPikPakQuotaError(err) {
				return nil, nil, fmt.Errorf("添加离线任务失败: %w", err)
			}
			if !cleared {
				full, quotaErr := client.IsStorageFullContext(ctx)
				if cancelErr := ctx.Err(); cancelErr != nil {
					return nil, nil, cancelErr
				}
				if quotaErr != nil {
					a.Log("WARN", fmt.Sprintf("查询账号 %s 的云盘容量失败: %v", client.Username, quotaErr))
				} else if full {
					a.Log("WARN", fmt.Sprintf("账号 %s 空间和离线任务次数均已耗尽，先永久清空云盘", client.Username))
					if clearErr := a.clearPikPakAccount(ctx, client, true); clearErr != nil {
						return nil, nil, fmt.Errorf("账号 %s 清空云盘失败: %w", client.Username, clearErr)
					}
					cleared = true
					a.Log("SUCCESS", fmt.Sprintf("账号 %s 云盘已清空", client.Username))
				}
			}
			if cancelErr := ctx.Err(); cancelErr != nil {
				return nil, nil, cancelErr
			}
			a.markAccountBlocked(client.Username, "每日配额已满")
			if accountAttempt == accountCount-1 || switchAccount == nil {
				return nil, nil, fmt.Errorf("所有可用账号的离线任务次数已耗尽: %w", err)
			}
			a.Log("WARN", fmt.Sprintf("账号 %s 离线任务次数已耗尽，切换账号", client.Username))
			nextClient, switchErr := switchAccount()
			if switchErr != nil {
				return nil, nil, fmt.Errorf("切换 PikPak 账号失败: %w", switchErr)
			}
			if nextClient == nil {
				return nil, nil, fmt.Errorf("切换 PikPak 账号后未获得客户端")
			}
			release()
			client = nextClient
			break
		}
	}
	return nil, nil, fmt.Errorf("所有账号均无法添加离线任务")
}

// getPikPakFileFromMagnet 从磁力链接获取 PikPak 文件信息 (自动处理文件夹)
func (a *App) getPikPakFileFromMagnet(magnet string) (string, string, int64, *pikpak.PikPakClient, error) {
	if err := a.loginForDownload(); err != nil {
		return "", "", 0, nil, err
	}
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	task, client, err := a.createOfflineTask(a.taskContext(), a.currentPikPakClient(), magnet, len(a.configMgr.Snapshot().GlobalSettings.PikPakUsers), a.nextPikPakClient, func(done func()) { release = done })
	if err != nil {
		return "", "", 0, nil, err
	}
	ctx, cancel := context.WithTimeout(a.taskContext(), 10*time.Minute)
	defer cancel()
	completed, err := a.waitOfflineTask(ctx, client, *task)
	if err != nil {
		return "", "", 0, nil, err
	}
	return a.resolvePikPakFileContext(ctx, client, completed.FileID, completed.FileName, 0)
}

func (a *App) resolvePikPakFile(client *pikpak.PikPakClient, fileID, finalTaskName string, episode float64) (string, string, int64, *pikpak.PikPakClient, error) {
	return a.resolvePikPakFileContext(a.taskContext(), client, fileID, finalTaskName, episode)
}

func (a *App) resolvePikPakFileContext(ctx context.Context, client *pikpak.PikPakClient, fileID, finalTaskName string, episode float64) (string, string, int64, *pikpak.PikPakClient, error) {
	a.Log("INFO", fmt.Sprintf("离线完成，初始ID: %s", fileID))

	// 检查是否为文件夹
	fileInfo, err := client.GetFileContext(ctx, fileID)

	// 容错：如果 ID 找不到文件，尝试通过文件名在根目录搜索
	if err != nil {
		if ctx.Err() != nil {
			return "", "", 0, nil, ctx.Err()
		}
		a.Log("WARN", fmt.Sprintf("通过 ID 获取文件失败 (%v)，尝试搜索同名文件: %s", err, finalTaskName))
		if finalTaskName != "" {
			// 只获取前 100 个文件，避免太慢
			// 注意：这里调用 FileList 会获取所有文件，如果文件太多可能会慢
			// 暂时先这样，后续可以优化 FileList 支持 limit
			files, listErr := client.FileListContext(ctx, "")
			if ctx.Err() != nil {
				return "", "", 0, nil, ctx.Err()
			}
			if listErr == nil {
				for _, f := range files {
					if f.Name == finalTaskName {
						a.Log("INFO", fmt.Sprintf("✅ 找到同名文件: %s (ID: %s)", f.Name, f.Id))
						fCopy := f
						fileInfo = &fCopy
						fileID = f.Id
						err = nil
						break
					}
				}
			}
		}
	}

	if err != nil {
		return "", "", 0, nil, fmt.Errorf("无法获取文件信息: %w", err)
	}

	if fileInfo.Kind == "drive#folder" {
		a.Log("INFO", "检测到文件夹，正在寻找视频文件...")
		files, err := client.FileListContext(ctx, fileID)
		if err != nil {
			return "", "", 0, nil, fmt.Errorf("获取文件夹内容失败 %w", err)
		}

		var largestFile *pikpak.File
		videos := []pikpak.File{}
		for _, f := range files {
			if f.Kind == "drive#file" && strings.HasPrefix(f.MimeType, "video/") {
				videos = append(videos, f)
			}
		}
		if len(videos) > 1 {
			matching := []pikpak.File{}
			for _, f := range videos {
				if episode > 0 && crawler.ParseEpisodeNumber(f.Name) == episode {
					matching = append(matching, f)
				}
			}
			if len(matching) != 1 {
				return "", "", 0, nil, fmt.Errorf("目录包含多个视频，无法唯一确认第 %g 集，请选择单集资源", episode)
			}
			videos = matching
		}
		for _, f := range videos {
			if f.Kind == "drive#file" && strings.HasPrefix(f.MimeType, "video/") {
				if largestFile == nil {
					fCopy := f
					largestFile = &fCopy
				} else {
					s1, _ := strconv.ParseInt(f.Size, 10, 64)
					s2, _ := strconv.ParseInt(largestFile.Size, 10, 64)
					if s1 > s2 {
						fCopy := f
						largestFile = &fCopy
					}
				}
			}
		}

		if largestFile != nil {
			size, _ := strconv.ParseInt(largestFile.Size, 10, 64)
			a.Log("INFO", fmt.Sprintf("找到最大视频文件: %s (%d bytes)", largestFile.Name, size))
			return largestFile.Id, largestFile.Name, size, client, nil
		}
		return "", "", 0, nil, fmt.Errorf("文件夹中未找到视频文件")
	}

	// 如果是单文件
	if fileInfo != nil {
		size, _ := strconv.ParseInt(fileInfo.Size, 10, 64)
		return fileInfo.Id, fileInfo.Name, size, client, nil
	}

	return "", "", 0, nil, fmt.Errorf("无法获取文件信息")
}

func (a *App) markEpisodeDownloaded(subjectID int, epSort float64, filePath string) error {
	result := a.updateLibraryItem(subjectID, func(item *FollowedItem) error {
		if !slices.Contains(item.DownloadedEps, epSort) {
			item.DownloadedEps = append(item.DownloadedEps, epSort)
		}
		if item.LocalFiles == nil {
			item.LocalFiles = map[string]string{}
		}
		item.LocalFiles[fmt.Sprint(epSort)] = filePath
		return nil
	})
	if result != "Success" {
		return fmt.Errorf("%s", result)
	}
	return nil
}

// PlayLocalEpisode 播放本地已下载的剧集
func (a *App) PlayLocalEpisode(subjectID int, epSort float64) string {
	return a.playLocalEpisode(subjectID, epSort, false)
}
func (a *App) RestartLocalEpisode(subjectID int, epSort float64) string {
	return a.playLocalEpisode(subjectID, epSort, true)
}
func (a *App) playLocalEpisode(subjectID int, epSort float64, restart bool) string {
	a.Log("INFO", fmt.Sprintf("请求播放本地文件: ID=%d, Ep=%v", subjectID, epSort))

	// 1. 查找文件路径
	list, loadErr := a.readLibrary()
	if loadErr != nil {
		return "Error: " + loadErr.Error()
	}
	var filePath string
	var title string
	found := false

	for _, v := range list {
		if v.SubjectID == subjectID {
			if v.LocalFiles != nil {
				epKey := fmt.Sprintf("%v", epSort)
				filePath = v.LocalFiles[epKey]
				if filePath != "" {
					title = episodePlaybackTitle(v, epSort)
					found = true
				}
			}
			break
		}
	}

	if !found {
		return "Error: 未找到本地文件记录"
	}

	if !filepath.IsAbs(filePath) {
		filePath = filepath.Join(a.dataDir(), filePath)
	}
	// 2. 检查文件是否存在
	if _, err := os.Stat(filePath); err != nil {
		if !os.IsNotExist(err) {
			return fmt.Sprintf("Error: 无法访问本地文件（记录已保留）: %v", err)
		}
		if _, dirErr := os.Stat(filepath.Dir(filePath)); dirErr != nil {
			return fmt.Sprintf("Error: 本地目录暂不可访问（记录已保留）: %v", dirErr)
		}
		if result := a.removeEpisodeRecord(subjectID, epSort, filePath); result != "Success" {
			return result
		}
		return "Error: FileMissing"
	}

	return a.launchLocalPlayer(subjectID, epSort, filePath, title, restart)
}

// PlayMagnet 添加磁力并调用 MPV 播放
func (a *App) PlayMagnet(magnet string) string {
	fileID, fileName, _, client, err := a.getPikPakFileFromMagnet(magnet)
	if err != nil {
		return fmt.Sprintf("Error: %v", err)
	}

	a.Log("INFO", fmt.Sprintf("准备播放文件: %s (ID: %s)", fileName, fileID))

	// 获取播放链接
	playUrl, err := client.GetDownloadUrlContext(a.taskContext(), fileID)
	if err != nil {
		return fmt.Sprintf("Error: 获取播放链接失败 %v", err)
	}

	return a.launchStreamPlayer(playUrl, fileName)
}

// GetBlockedAccounts 获取当前被封禁的账号列表
func (a *App) GetBlockedAccounts() map[string]string {
	result := map[string]string{}
	a.stateMu.RLock()
	for user, date := range a.blockedAccounts {
		if date == time.Now().Format("2006-01-02") {
			result[user] = "今日额度/登录受限"
		}
	}
	a.stateMu.RUnlock()
	if a.configMgr != nil {
		settings := a.configMgr.Snapshot().GlobalSettings
		for user, reset := range settings.QuotaBlockedUntil {
			if until, err := time.Parse(time.RFC3339, reset); err == nil && time.Now().Before(until) {
				result[user] = "今日额度/登录受限"
			}
		}
		for user, disabled := range settings.DisabledAccounts {
			if disabled {
				result[user] = "已停用"
			}
		}
	}
	return result
}

// SetAccountBlockStatus 手动设置账号封禁状态
func (a *App) SetAccountBlockStatus(username string, blocked bool) string {
	username = strings.TrimSpace(username)
	if username == "" {
		return "Error: 账号不能为空"
	}
	a.taskMu.Lock()
	defer a.taskMu.Unlock()
	if a.configMgr == nil {
		return "Error: 配置未初始化"
	}
	if err := a.configMgr.SetAccountState(username, &blocked, ""); err != nil {
		return "Error: " + err.Error()
	}
	return "Success"
}

// isAccountBlocked 检查账号是否今日不可用
func (a *App) isAccountBlocked(username string) bool {
	if a.configMgr != nil {
		settings := a.configMgr.Snapshot().GlobalSettings
		if settings.DisabledAccounts[username] {
			return true
		}
		if until, err := time.Parse(time.RFC3339, settings.QuotaBlockedUntil[username]); err == nil && time.Now().Before(until) {
			return true
		}
	}
	a.stateMu.RLock()
	defer a.stateMu.RUnlock()
	if a.blockedAccounts == nil {
		return false
	}
	date, ok := a.blockedAccounts[username]
	if !ok {
		return false
	}
	// 检查是否是今天
	today := time.Now().Format("2006-01-02")
	return date == today
}

// markAccountBlocked 标记账号今日不可用
func (a *App) markAccountBlocked(username string, reason string) {
	a.stateMu.Lock()
	if a.blockedAccounts == nil {
		a.blockedAccounts = make(map[string]string)
	}
	today := time.Now().Format("2006-01-02")
	a.blockedAccounts[username] = today
	a.stateMu.Unlock()
	if a.configMgr != nil {
		now := time.Now()
		reset := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location()).UTC().Format(time.RFC3339)
		if err := a.configMgr.SetAccountState(username, nil, reset); err != nil {
			a.Log("ERROR", "保存账号额度状态失败: "+err.Error())
		}
	}
	a.Log("WARN", fmt.Sprintf("账号 %s 已被标记为今日不可用 (原因: %s)", username, reason))
}

// loginForDownload 在开始下载时遍历已保存的 PikPak 账号。
func (a *App) loginForDownload() error { return a.loginForDownloadContext(a.taskContext()) }

func (a *App) loginForDownloadContext(ctx context.Context) error {
	if err := lockContext(ctx, &a.loginMu); err != nil {
		return err
	}
	defer a.loginMu.Unlock()
	return a.loginForDownloadLockedContext(ctx, false)
}

func (a *App) loginForDownloadLockedContext(ctx context.Context, next bool) error {
	if current := a.currentPikPakClient(); !next && current != nil && !a.isAccountBlocked(current.Username) {
		return nil
	}
	settings := a.configMgr.Snapshot().GlobalSettings
	users := settings.PikPakUsers
	if len(users) == 0 {
		return fmt.Errorf("未配置 PikPak 账号")
	}
	password := settings.PikPakPassword
	if password == "" {
		return fmt.Errorf("未配置 PikPak 密码")
	}

	a.stateMu.RLock()
	startIndex := a.currentAccountIndex
	a.stateMu.RUnlock()
	if startIndex >= len(users) {
		startIndex = 0
	}
	if next {
		startIndex = (startIndex + 1) % len(users)
	}
	count := len(users)

	for i := 0; i < count; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		idx := (startIndex + i) % count
		username := strings.TrimSpace(users[idx])
		if username == "" {
			continue
		}

		if a.isAccountBlocked(username) {
			a.Log("WARN", fmt.Sprintf("跳过今日不可用账号: %s", username))
			continue
		}

		a.Log("INFO", fmt.Sprintf("尝试登录账号 (%d/%d): %s", i+1, count, username))

		proxy := settings.Proxy
		client := pikpak.NewPikPakClient(username, password, proxy)
		err := client.LoginContext(ctx)
		if ctx.Err() != nil {
			client.CloseIdleConnections()
			return ctx.Err()
		}
		if err == nil {
			a.activatePikPakClient(client, idx)
			return nil
		}

		client.CloseIdleConnections()
		// 如果是风控错误，标记
		errMsg := err.Error()
		if strings.Contains(errMsg, "captcha") || strings.Contains(errMsg, "verify") || strings.Contains(errMsg, "risk") {
			a.markAccountBlocked(username, "登录风控/验证码")
		}

		a.Log("WARN", fmt.Sprintf("账号 %s 登录失败: %v，尝试下一个...", username, err))
	}

	return fmt.Errorf("所有账号均登录失败或不可用")
}

// switchToNextAccount 切换到下一个账号
func (a *App) switchToNextAccount() error { return a.switchToNextAccountContext(a.taskContext()) }

func (a *App) switchToNextAccountContext(ctx context.Context) error {
	users := a.configMgr.Snapshot().GlobalSettings.PikPakUsers
	if len(users) <= 1 {
		return fmt.Errorf("只有一个账号，无法切换")
	}
	if err := lockContext(ctx, &a.loginMu); err != nil {
		return err
	}
	defer a.loginMu.Unlock()
	return a.loginForDownloadLockedContext(ctx, true)
}

// formatBytes 格式化字节数
func formatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

func clearDownloadRecord(item *FollowedItem, epSort float64) {
	item.DownloadedEps = slices.DeleteFunc(item.DownloadedEps, func(v float64) bool { return v == epSort })
	delete(item.LocalFiles, fmt.Sprint(epSort))
}

func (a *App) removeEpisodeRecord(subjectID int, epSort float64, expectedPath string) string {
	a.downloadMu.Lock()
	defer a.downloadMu.Unlock()
	if err := a.loadDownloadsLocked(); err != nil {
		return "Error: " + err.Error()
	}
	return a.updateLibraryItem(subjectID, func(item *FollowedItem) error {
		current := item.LocalFiles[fmt.Sprint(epSort)]
		if !filepath.IsAbs(current) {
			current = filepath.Join(a.dataDir(), current)
		}
		if current != expectedPath {
			return fmt.Errorf("文件记录已更新，请重试播放")
		}
		if _, err := os.Stat(current); err == nil {
			return fmt.Errorf("文件已恢复，请重试播放")
		} else if !os.IsNotExist(err) {
			return err
		}
		if _, err := os.Stat(filepath.Dir(current)); err != nil {
			return fmt.Errorf("本地目录暂不可访问，记录已保留: %w", err)
		}
		if err := a.invalidateEpisodeDownloadsLocked(subjectID, epSort, current); err != nil {
			return fmt.Errorf("更新下载任务失败，记录已保留供重试: %w", err)
		}
		clearDownloadRecord(item, epSort)
		return nil
	})
}

// DeleteEpisodeData keeps both indexes when removing the video fails.
func (a *App) DeleteEpisodeData(subjectID int, epSort float64) string {
	a.downloadMu.Lock()
	defer a.downloadMu.Unlock()
	if err := a.loadDownloadsLocked(); err != nil {
		return "Error: " + err.Error()
	}
	if task, ok := a.downloads[downloadKey(subjectID, epSort)]; ok && activeDownload(task.State) {
		return "Error: 此集正在下载，请等待任务结束后删除"
	}
	if cancel := a.downloadDanmaku[downloadKey(subjectID, epSort)]; cancel != nil {
		cancel()
		delete(a.downloadDanmaku, downloadKey(subjectID, epSort))
	}
	return a.updateLibraryItem(subjectID, func(item *FollowedItem) error {
		key := fmt.Sprint(epSort)
		a.danmakuMu.Lock()
		defer a.danmakuMu.Unlock()
		path := item.LocalFiles[key]
		if path != "" {
			if !filepath.IsAbs(path) {
				path = filepath.Join(a.dataDir(), path)
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("删除视频失败，记录已保留: %w", err)
			}
			if err := os.Remove(danmakuPath(path)); err != nil && !os.IsNotExist(err) {
				a.Log("WARN", fmt.Sprintf("删除弹幕文件失败: %v", err))
			}
		}
		if err := a.invalidateEpisodeDownloadsLocked(subjectID, epSort, path); err != nil {
			return fmt.Errorf("视频已删除，更新下载任务失败，请重试: %w", err)
		}
		clearDownloadRecord(item, epSort)
		delete(item.EpisodeMagnets, key)
		return nil
	})
}

// ClearPikPakStorage 手动清空指定 PikPak 账号的云盘空间
// username: 要清空的账号，如果为空则清空当前登录账号
// 同一账号同时只允许一个清空任务；后台任务绑定 workCtx，应用退出后不再启动或汇报。
func (a *App) ClearPikPakStorage(username string) string {
	ctx := a.taskContext()
	if ctx.Err() != nil {
		return "Error: 应用正在退出"
	}
	username = strings.TrimSpace(username)
	client := a.currentPikPakClient()
	if username == "" {
		if client == nil {
			return "Error: 请先登录 PikPak"
		}
		username = client.Username
	}
	if !a.beginStorageClear(username) {
		return fmt.Sprintf("Error: 账号 %s 正在清空中，请稍候", username)
	}
	started := false
	defer func() {
		if !started {
			a.endStorageClear(username)
		}
	}()
	release, err := a.beginPikPakClear(username, false)
	if err != nil {
		return "Error: " + err.Error()
	}
	defer func() {
		if !started {
			release()
		}
	}()
	if client == nil || client.Username != username {
		if a.configMgr == nil {
			return "Error: 配置未初始化"
		}
		settings := a.configMgr.Snapshot().GlobalSettings
		if settings.PikPakPassword == "" {
			return "Error: 未配置密码"
		}
		a.Log("INFO", fmt.Sprintf("🔐 切换到账号 %s 进行清空操作...", username))
		client = pikpak.NewPikPakClient(username, settings.PikPakPassword, settings.Proxy)
		if err := client.LoginContext(ctx); err != nil {
			client.CloseIdleConnections()
			return "Error: 登录失败 " + err.Error()
		}
	}
	a.Log("INFO", fmt.Sprintf("🧹 开始清空账号 %s 的云盘空间...", username))
	started = true
	go func() {
		defer release()
		defer client.CloseIdleConnections()
		a.runStorageClear(client, username)
	}()
	return "Started"
}

// runStorageClear owns the account's clearing mark and releases it on every exit path.
func (a *App) runStorageClear(client *pikpak.PikPakClient, username string) {
	defer a.endStorageClear(username)
	ctx := a.taskContext()
	if ctx.Err() != nil {
		return
	}
	err := client.ClearStorageContext(ctx)
	if ctx.Err() != nil {
		return // 应用已退出，不再汇报
	}
	if err != nil {
		a.Log("ERROR", fmt.Sprintf("❌ 账号 %s 清空失败: %v", username, err))
		return
	}
	a.Log("SUCCESS", fmt.Sprintf("✅ 账号 %s 的云盘空间已清空（所有文件已永久删除）", username))
}

// beginStorageClear marks username as being cleared; false while a clear for it is running.
func (a *App) beginStorageClear(username string) bool {
	a.storageClearMu.Lock()
	defer a.storageClearMu.Unlock()
	if _, busy := a.storageClearing[username]; busy {
		return false
	}
	if a.storageClearing == nil {
		a.storageClearing = map[string]struct{}{}
	}
	a.storageClearing[username] = struct{}{}
	return true
}

func (a *App) endStorageClear(username string) {
	a.storageClearMu.Lock()
	defer a.storageClearMu.Unlock()
	delete(a.storageClearing, username)
}
