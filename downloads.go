package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"UltimateAnime/pkg/pikpak"
	"UltimateAnime/pkg/storage"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// A task owns its account and cloud IDs even after the active account changes.
type DownloadTask struct {
	Revision       uint64    `json:"revision"`
	BytesPerSecond int64     `json:"bytes_per_second,omitempty"`
	DanmakuCount   int       `json:"danmaku_count,omitempty"`
	ID             string    `json:"id"`
	SubjectID      int       `json:"subject_id"`
	Episode        float64   `json:"ep_sort"`
	Name           string    `json:"name"`
	Magnet         string    `json:"magnet"`
	Account        string    `json:"account"`
	CloudID        string    `json:"cloud_id"`
	CloudFailed    bool      `json:"cloud_failed,omitempty"`
	FileID         string    `json:"file_id"`
	FileName       string    `json:"file_name"`
	FileSize       int64     `json:"file_size"`
	Directory      string    `json:"directory"`
	Path           string    `json:"path"`
	State          string    `json:"state"`
	Progress       float64   `json:"progress"`
	Error          string    `json:"error"`
	Retries        int       `json:"retries"`
	LocalReady     bool      `json:"local_ready"`
	DanmakuState   string    `json:"danmaku_state"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func activeDownload(state string) bool {
	return state == "queued" || state == "cloud_pending" || state == "downloading" || state == "pausing" || state == "cancelling"
}
func downloadKey(id int, episode float64) string { return fmt.Sprintf("%d:%g", id, episode) }
func (a *App) taskContext() context.Context {
	if a.workCtx != nil {
		return a.workCtx
	}
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}
func (a *App) emit(name string, data any) {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, name, data)
	}
	a.webEvents.publish(name, data)
}

func (a *App) loadDownloadsLocked() error {
	if a.downloads != nil {
		return nil
	}
	tasks := map[string]DownloadTask{}
	data, err := os.ReadFile(filepath.Join(a.dataDir(), "downloads.json"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(data, &tasks); err != nil {
			return fmt.Errorf("下载任务文件损坏，原文件已保留: %w", err)
		}
		if tasks == nil {
			return fmt.Errorf("下载任务文件不能为 null")
		}
	}
	recovered := false
	for id, task := range tasks {
		previous := task
		task.BytesPerSecond = 0
		if task.DanmakuState == "preparing" {
			task.DanmakuState = "interrupted"
		}
		if activeDownload(task.State) {
			task.State = "interrupted"
			task.Error = "应用退出中断；可继续已有云端任务"
		}
		if task != previous {
			task.Revision++
			task.UpdatedAt = time.Now()
			recovered = true
		}
		tasks[id] = task
	}
	if recovered {
		if err := storage.WriteJSON(filepath.Join(a.dataDir(), "downloads.json"), tasks); err != nil {
			return err
		}
	}
	a.downloads = tasks
	a.downloadSlots = make(chan struct{}, 2)
	a.downloadRuns = map[string]*downloadRun{}
	return nil
}

func (a *App) GetDownloadTasks() ([]DownloadTask, error) {
	a.downloadMu.Lock()
	defer a.downloadMu.Unlock()
	if err := a.loadDownloadsLocked(); err != nil {
		return nil, err
	}
	tasks := make([]DownloadTask, 0, len(a.downloads))
	for _, task := range a.downloads {
		tasks = append(tasks, task)
	}
	slices.SortFunc(tasks, func(a, b DownloadTask) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return tasks, nil
}

func (a *App) saveDownloadLocked(task DownloadTask) error {
	if task.State != "downloading" {
		task.BytesPerSecond = 0
	}
	previous, existed := a.downloads[task.ID]
	task.Revision = previous.Revision + 1
	task.UpdatedAt = time.Now()
	a.downloads[task.ID] = task
	a.downloadPersist.gen++
	if err := a.writeDownloadSnapshot(a.downloadPersist.gen, a.downloads); err != nil {
		if existed {
			a.downloads[task.ID] = previous
		} else {
			delete(a.downloads, task.ID)
		}
		return err
	}
	a.downloadPersist.savedAt = time.Now()
	a.emit("download-task", task)
	return nil
}

// Pure progress ticks reach disk at most this often; state changes are written at once.
const downloadProgressPersistInterval = 5 * time.Second

// downloadPersistState orders downloads.json writes. Lock order: downloadMu before mu.
type downloadPersistState struct {
	mu      sync.Mutex
	written uint64    // generation already on disk; protected by mu
	gen     uint64    // latest snapshot generation; protected by downloadMu
	savedAt time.Time // last snapshot time; protected by downloadMu
}

// writeDownloadSnapshot never lets an older snapshot overwrite a newer one.
func (a *App) writeDownloadSnapshot(gen uint64, tasks map[string]DownloadTask) error {
	p := &a.downloadPersist
	p.mu.Lock()
	defer p.mu.Unlock()
	if gen <= p.written {
		return nil
	}
	if err := storage.WriteJSON(filepath.Join(a.dataDir(), "downloads.json"), tasks); err != nil {
		return err
	}
	p.written = gen
	return nil
}

// mergeLatestDownloadLocked rejects superseded runs and keeps fields owned by
// the danmaku worker or the pause/cancel controls.
func (a *App) mergeLatestDownloadLocked(task *DownloadTask) (DownloadTask, bool, error) {
	latest, ok := a.downloads[task.ID]
	if !ok {
		return latest, false, nil
	}
	if latest.Retries != task.Retries || latest.State == "removed" {
		return latest, true, fmt.Errorf("任务已被新的一次运行替代")
	}
	task.DanmakuState, task.DanmakuCount = latest.DanmakuState, latest.DanmakuCount
	if latest.State == "pausing" || latest.State == "cancelling" {
		task.State = latest.State
	}
	return latest, true, nil
}

func (a *App) updateDownload(task *DownloadTask) error {
	a.downloadMu.Lock()
	defer a.downloadMu.Unlock()
	if _, _, err := a.mergeLatestDownloadLocked(task); err != nil {
		return err
	}
	if err := a.saveDownloadLocked(*task); err != nil {
		return err
	}
	*task = a.downloads[task.ID]
	return nil
}

// updateDownloadProgress publishes progress immediately but throttles disk
// writes, which run outside downloadMu so readers never wait on I/O.
func (a *App) updateDownloadProgress(task *DownloadTask) error {
	a.downloadMu.Lock()
	latest, ok, err := a.mergeLatestDownloadLocked(task)
	if err != nil {
		a.downloadMu.Unlock()
		return err
	}
	if !ok || latest.State != task.State {
		defer a.downloadMu.Unlock()
		if err := a.saveDownloadLocked(*task); err != nil {
			return err
		}
		*task = a.downloads[task.ID]
		return nil
	}
	if task.State != "downloading" {
		task.BytesPerSecond = 0
	}
	task.Revision = latest.Revision + 1
	task.UpdatedAt = time.Now()
	a.downloads[task.ID] = *task
	a.emit("download-task", *task)
	p := &a.downloadPersist
	if time.Since(p.savedAt) < downloadProgressPersistInterval {
		a.downloadMu.Unlock()
		return nil
	}
	p.gen++
	gen, snapshot := p.gen, maps.Clone(a.downloads)
	p.savedAt = time.Now()
	a.downloadMu.Unlock()
	return a.writeDownloadSnapshot(gen, snapshot)
}

func (a *App) downloadDirectory(subjectID int) (string, string, error) {
	list, err := a.readLibrary()
	if err != nil {
		return "", "", err
	}
	name := ""
	for _, item := range list {
		if item.SubjectID == subjectID {
			name = item.NameCN
			if name == "" {
				name = item.Name
			}
			break
		}
	}
	if name == "" {
		return "", "", fmt.Errorf("请先追番")
	}
	root := strings.TrimSpace(a.configMgr.Snapshot().LocalStorage.AnimeDir)
	if root == "" {
		root = "Downloads"
	}
	if !filepath.IsAbs(root) {
		root = filepath.Join(a.dataDir(), root)
	}
	directory := filepath.Join(root, fmt.Sprintf("%s_%d", sanitizePathSegment(name), subjectID))
	if err := os.MkdirAll(directory, 0755); err != nil {
		return "", "", err
	}
	probe, err := os.CreateTemp(directory, ".write-check-*")
	if err != nil {
		return "", "", fmt.Errorf("下载目录不可写: %w", err)
	}
	probe.Close()
	os.Remove(probe.Name())
	return directory, name, nil
}

func (a *App) DownloadEpisode(subjectID int, episode float64, magnet string) string {
	if subjectID <= 0 || episode <= 0 || math.IsNaN(episode) || math.IsInf(episode, 0) || !strings.HasPrefix(strings.ToLower(magnet), "magnet:?xt=urn:btih:") {
		return "Error: 无效的番剧、集数或磁力链接"
	}
	if a.configMgr == nil {
		return "Error: PikPak 配置未初始化"
	}
	if err := a.configMgr.LoadError(); err != nil {
		return "Error: 配置加载失败: " + err.Error()
	}
	settings := a.configMgr.Snapshot().GlobalSettings
	if a.currentPikPakClient() == nil && (len(settings.PikPakUsers) == 0 || settings.PikPakPassword == "") {
		return "Error: 请先在桌面设置中配置 PikPak 账号和密码"
	}
	key := downloadKey(subjectID, episode)
	var (
		task, old       DownloadTask
		exists          bool
		directory, name string
	)
	// downloadDirectory takes followMu and probes the disk, so it runs outside
	// downloadMu; the task is re-checked once the lock is held again.
	a.downloadMu.Lock()
	for {
		if err := a.loadDownloadsLocked(); err != nil {
			a.downloadMu.Unlock()
			return "Error: " + err.Error()
		}
		old, exists = a.downloads[key]
		if exists && (activeDownload(old.State) || a.downloadRuns[key] != nil) {
			a.downloadMu.Unlock()
			return "Existing"
		}
		if directory != "" || (exists && old.Magnet == magnet) {
			break
		}
		a.downloadMu.Unlock()
		var err error
		if directory, name, err = a.downloadDirectory(subjectID); err != nil {
			return "Error: " + err.Error()
		}
		a.downloadMu.Lock()
	}
	defer a.downloadMu.Unlock()
	if exists && old.Magnet == magnet {
		if old.State == "completed" {
			if info, err := os.Stat(old.Path); err == nil && info.Mode().IsRegular() && info.Size() == old.FileSize {
				return "Completed"
			}
		}
		task = old
		if old.State == "completed" {
			task.LocalReady = false
		}
		task.State, task.Error = "queued", ""
		task.Retries++
		if task.CloudFailed {
			task.CloudID, task.FileID, task.Account = "", "", ""
			task.CloudFailed, task.LocalReady = false, false
		}
	} else {
		task = DownloadTask{ID: key, SubjectID: subjectID, Episode: episode, Name: name, Magnet: magnet, Directory: directory, State: "queued"}
		if exists {
			if err := pikpak.DiscardPartial(old.Path); err != nil {
				return "Error: 清理旧资源缓存失败: " + err.Error()
			}
			task.Retries = old.Retries + 1
		}
	}
	// A resumed task already owns cloud files, including while it waits for a slot.
	var releaseAccount func()
	if task.Account != "" && (task.CloudID != "" || task.FileID != "") {
		var err error
		releaseAccount, err = a.usePikPakAccount(task.Account)
		if err != nil {
			return "Error: " + err.Error()
		}
	}
	if err := a.saveDownloadLocked(task); err != nil {
		if releaseAccount != nil {
			releaseAccount()
		}
		return "Error: 保存下载任务失败: " + err.Error()
	}
	ctx, cancel := context.WithCancel(a.taskContext())
	run := &downloadRun{cancel: cancel, done: make(chan struct{}), releaseAccount: releaseAccount}
	a.downloadRuns[task.ID] = run
	go a.runDownloadTask(ctx, task, run)
	return "Started"
}

func (a *App) RetryDownload(id string) string {
	a.downloadMu.Lock()
	if err := a.loadDownloadsLocked(); err != nil {
		a.downloadMu.Unlock()
		return "Error: " + err.Error()
	}
	task, ok := a.downloads[id]
	a.downloadMu.Unlock()
	if !ok {
		return "Error: 未找到任务"
	}
	return a.DownloadEpisode(task.SubjectID, task.Episode, task.Magnet)
}

var errCloudTaskFailed = errors.New("云端下载失败")

// Cloud polling starts at offlinePollInterval and doubles after each failure.
var (
	offlinePollInterval    = 3 * time.Second
	offlinePollMaxInterval = 30 * time.Second
)

func (a *App) waitOfflineTask(ctx context.Context, client *pikpak.PikPakClient, task pikpak.OfflineTask) (pikpak.OfflineTask, error) {
	if task.Phase == "PHASE_TYPE_COMPLETE" && task.FileID != "" {
		return task, nil
	}
	delay, failing := offlinePollInterval, false
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return task, ctx.Err()
		case <-timer.C:
		}
		tasks, err := client.OfflineListContext(ctx, true)
		if err != nil {
			if ctx.Err() != nil {
				return task, ctx.Err()
			}
			// Warn once per outage; further failures only widen the interval.
			if !failing {
				failing = true
				a.Log("WARN", "云端任务暂时无法查询，将退避重试: "+err.Error())
			}
			delay = min(delay*2, offlinePollMaxInterval)
			timer.Reset(delay)
			continue
		}
		if failing {
			failing = false
			a.Log("INFO", "云端任务查询已恢复，继续跟踪")
		}
		delay = offlinePollInterval
		for _, next := range tasks {
			if next.ID == task.ID {
				if next.Phase == "PHASE_TYPE_ERROR" {
					return next, fmt.Errorf("%w: %s", errCloudTaskFailed, next.Message)
				}
				if next.Phase == "PHASE_TYPE_COMPLETE" && next.FileID != "" {
					return next, nil
				}
			}
		}
		timer.Reset(delay)
	}
}

func (a *App) taskClientContext(ctx context.Context, task DownloadTask) (*pikpak.PikPakClient, error) {
	task.Account = strings.TrimSpace(task.Account)
	if task.Account == "" {
		if err := a.loginForDownloadContext(ctx); err != nil {
			return nil, err
		}
		client := a.currentPikPakClient()
		if client == nil {
			return nil, fmt.Errorf("PikPak 配置已更新，请重试")
		}
		return client, nil
	}
	if a.isAccountBlocked(task.Account) {
		a.dropDownloadClient(task.Account)
		return nil, fmt.Errorf("任务所属账号已停用或暂不可用，请恢复账号后重试")
	}
	if client := a.currentPikPakClient(); client != nil && client.Username == task.Account {
		return client, nil
	}
	cfg := a.configMgr.Snapshot().GlobalSettings
	if !slices.ContainsFunc(cfg.PikPakUsers, func(user string) bool { return strings.TrimSpace(user) == task.Account }) {
		a.dropDownloadClient(task.Account)
		return nil, fmt.Errorf("任务所属账号已移除，请恢复账号后重试")
	}
	return a.downloadClientFor(ctx, task.Account, cfg.PikPakPassword, cfg.Proxy)
}

// cachedDownloadClient is a logged-in client for a task account that is not current.
type cachedDownloadClient struct {
	client          *pikpak.PikPakClient
	password, proxy string
}

// downloadClientFor reuses an account's client until its password or proxy
// changes; it is dropped when the account is disabled, removed or fails auth.
func (a *App) downloadClientFor(ctx context.Context, account, password, proxy string) (*pikpak.PikPakClient, error) {
	if err := lockContext(ctx, &a.downloadClientMu); err != nil {
		return nil, err
	}
	defer a.downloadClientMu.Unlock()
	if cached, ok := a.downloadClients[account]; ok {
		if cached.password == password && cached.proxy == proxy {
			return cached.client, nil
		}
		cached.client.CloseIdleConnections()
		delete(a.downloadClients, account)
	}
	client := pikpak.NewPikPakClient(account, password, proxy)
	if err := client.LoginContext(ctx); err != nil {
		client.CloseIdleConnections()
		return nil, err
	}
	if a.downloadClients == nil {
		a.downloadClients = map[string]cachedDownloadClient{}
	}
	a.downloadClients[account] = cachedDownloadClient{client: client, password: password, proxy: proxy}
	return client, nil
}

func (a *App) dropDownloadClient(account string) {
	a.downloadClientMu.Lock()
	cached, ok := a.downloadClients[account]
	delete(a.downloadClients, account)
	a.downloadClientMu.Unlock()
	if ok {
		cached.client.CloseIdleConnections()
	}
}

// isPikPakAuthError matches failures left after the client's own re-login retry.
func isPikPakAuthError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, marker := range []string{"PikPak 重新登录失败", "api error 4121:", "api error 4122:", "api error 16:"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func (a *App) runDownloadTask(ctx context.Context, task DownloadTask, run *downloadRun) {
	defer a.finishDownloadRun(task.ID, run)
	defer run.cancel()
	if run.releaseAccount != nil {
		defer run.releaseAccount()
	}
	select {
	case a.downloadSlots <- struct{}{}:
		defer func() { <-a.downloadSlots }()
	case <-ctx.Done():
		task.State = "interrupted"
		task.Error = "应用退出，任务已中断"
		_ = a.updateDownload(&task)
		return
	}
	fail := func(err error) {
		if task.Account != "" && isPikPakAuthError(err) {
			a.dropDownloadClient(task.Account)
		}
		task.State = "failed"
		if ctx.Err() != nil {
			task.State = "interrupted"
		}
		task.Error = err.Error()
		if saveErr := a.updateDownload(&task); saveErr != nil {
			// Keep failure visible in the live snapshot even if the disk is unavailable,
			// but never let a superseded run overwrite the newer one.
			task.Error += "; 保存任务失败: " + saveErr.Error()
			if !a.storeUnsavedDownload(&task) {
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
		a.Log("ERROR", "下载失败: "+task.Error)
		a.emit("download-error", map[string]any{"id": task.ID, "revision": task.Revision, "subject_id": task.SubjectID, "ep_sort": task.Episode, "error": task.Error})
	}
	if err := ctx.Err(); err != nil {
		fail(err)
		return
	}
	if task.LocalReady {
		if info, err := os.Stat(task.Path); err != nil || !info.Mode().IsRegular() || info.Size() != task.FileSize {
			task.LocalReady = false
		}
	}
	if !task.LocalReady {
		client, err := a.taskClientContext(ctx, task)
		if err != nil {
			fail(err)
			return
		}
		defer func() { client.CloseIdleConnections() }()
		if err := ctx.Err(); err != nil {
			fail(err)
			return
		}
		var release func()
		defer func() {
			if release != nil {
				release()
			}
		}()
		if run.releaseAccount == nil && (task.FileID != "" || task.CloudID != "") {
			release, err = a.usePikPakAccount(client.Username)
			if err != nil {
				fail(err)
				return
			}
		}
		if task.FileID == "" {
			cloud := pikpak.OfflineTask{ID: task.CloudID}
			if task.CloudID == "" {
				created, owner, err := a.createOfflineTask(ctx, client, task.Magnet, len(a.configMgr.Snapshot().GlobalSettings.PikPakUsers), func() (*pikpak.PikPakClient, error) { return a.nextPikPakClientContext(ctx) }, func(done func()) { release = done })
				if err != nil {
					fail(err)
					return
				}
				cloud, client = *created, owner
				task.Account, task.CloudID = client.Username, cloud.ID
			}
			task.State = "cloud_pending"
			// Preserve instant-upload file IDs before any network/file operations.
			if cloud.Phase == "PHASE_TYPE_COMPLETE" {
				task.FileID, task.FileName = cloud.FileID, cloud.FileName
			}
			if err := a.updateDownload(&task); err != nil {
				fail(err)
				return
			}
			completed, err := a.waitOfflineTask(ctx, client, cloud)
			if err != nil {
				task.CloudFailed = errors.Is(err, errCloudTaskFailed)
				fail(err)
				return
			}
			task.FileID, task.FileName = completed.FileID, completed.FileName
			if task.FileName == "" {
				task.FileName = completed.Name
			}
			if err := a.updateDownload(&task); err != nil {
				fail(err)
				return
			}
		}
		if err := ctx.Err(); err != nil {
			fail(err)
			return
		}
		fileID, name, size, _, err := a.resolvePikPakFileContext(ctx, client, task.FileID, task.FileName, task.Episode)
		if err != nil {
			fail(err)
			return
		}
		task.FileID, task.FileName, task.FileSize = fileID, name, size
		if err := os.MkdirAll(task.Directory, 0755); err != nil {
			fail(err)
			return
		}
		if task.Path == "" {
			task.Path = filepath.Join(task.Directory, fmt.Sprintf("%g_%s", task.Episode, sanitizePathSegment(name)))
		}
		task.State = "downloading"
		if err := a.updateDownload(&task); err != nil {
			fail(err)
			return
		}
		a.startTaskDanmaku(task, false)
		var sample transferSample
		var progressErr error
		err = client.DownloadFileResumable(ctx, task.FileID, task.Path, task.FileSize, 16, func(current, total int64) {
			rate, publish := sample.observe(time.Now(), current, total)
			if !publish {
				return
			}
			task.Progress = float64(current) * 100 / float64(total)
			task.BytesPerSecond = rate
			if err := a.updateDownloadProgress(&task); err != nil {
				progressErr = err
			}
		})
		if err != nil {
			fail(err)
			return
		}
		task.LocalReady = true
		if err := a.updateDownload(&task); err != nil {
			fail(err)
			return
		}
		if progressErr != nil {
			a.Log("WARN", "下载过程中进度保存暂时失败，完成状态已恢复保存")
		}
	}
	if err := ctx.Err(); err != nil {
		fail(err)
		return
	}
	if err := a.markEpisodeDownloaded(task.SubjectID, task.Episode, task.Path); err != nil {
		fail(err)
		return
	}
	task.State, task.Progress, task.Error = "completed", 100, ""
	if err := a.updateDownload(&task); err != nil {
		fail(err)
		return
	}
	if task.State != "completed" {
		return
	}
	a.emit("download-complete", map[string]any{"id": task.ID, "revision": task.Revision, "subject_id": task.SubjectID, "ep_sort": task.Episode, "path": task.Path})
}

func (a *App) startTaskDanmaku(task DownloadTask, refresh bool) {
	a.downloadMu.Lock()
	current, ok := a.downloads[task.ID]
	if !ok || current.Path != task.Path || current.Retries != task.Retries || !refresh && current.State != "downloading" {
		a.downloadMu.Unlock()
		return
	}
	if a.downloadDanmaku == nil {
		a.downloadDanmaku = map[string]context.CancelFunc{}
	}
	if cancel := a.downloadDanmaku[task.ID]; cancel != nil {
		cancel()
	}
	ctx, cancel := context.WithCancel(a.taskContext())
	a.downloadDanmaku[task.ID] = cancel
	if a.downloadDanmakuTokens == nil {
		a.downloadDanmakuTokens = map[string]uint64{}
	}
	a.downloadDanmakuSeq++
	token := a.downloadDanmakuSeq
	a.downloadDanmakuTokens[task.ID] = token
	current.DanmakuState, current.DanmakuCount = "preparing", 0
	err := a.saveDownloadLocked(current)
	a.downloadMu.Unlock()
	if err != nil {
		a.Log("WARN", "保存弹幕状态失败: "+err.Error())
	}
	go func() {
		defer cancel()
		// Only the job that still owns the entry removes it, on every exit path.
		defer a.releaseTaskDanmaku(task.ID, token)
		state, count := a.prepareDanmaku(ctx, task.SubjectID, task.Episode, task.Path, refresh)
		if ctx.Err() != nil {
			return
		}
		a.downloadMu.Lock()
		defer a.downloadMu.Unlock()
		current, ok := a.downloads[task.ID]
		if ctx.Err() != nil || !ok || current.Path != task.Path || current.Retries != task.Retries {
			return
		}
		current.DanmakuState, current.DanmakuCount = state, count
		if err := a.saveDownloadLocked(current); err != nil {
			a.Log("WARN", "保存弹幕状态失败: "+err.Error())
		}
	}()
}

func (a *App) releaseTaskDanmaku(id string, token uint64) {
	a.downloadMu.Lock()
	defer a.downloadMu.Unlock()
	if a.downloadDanmakuTokens[id] == token {
		delete(a.downloadDanmakuTokens, id)
		delete(a.downloadDanmaku, id)
	}
}

// storeUnsavedDownload keeps an unsaved result visible only while this run
// (same Retries generation) still owns the task.
func (a *App) storeUnsavedDownload(task *DownloadTask) bool {
	a.downloadMu.Lock()
	defer a.downloadMu.Unlock()
	if _, ok, err := a.mergeLatestDownloadLocked(task); !ok || err != nil {
		return false
	}
	a.publishDownloadFallbackLocked(*task)
	*task = a.downloads[task.ID]
	return true
}

// The first report includes any verified bytes from an earlier run. Retried
// ranges may roll progress back; only new positive deltas measure throughput.
type transferSample struct {
	at                 time.Time
	previous, received int64
}

func (s *transferSample) observe(now time.Time, current, total int64) (int64, bool) {
	if s.at.IsZero() {
		s.at, s.previous = now, current
		return 0, true
	}
	s.received += max(0, current-s.previous)
	s.previous = current
	elapsed := now.Sub(s.at)
	if elapsed <= 0 || (elapsed < time.Second && current != total) {
		return 0, false
	}
	rate := int64(float64(s.received) / elapsed.Seconds())
	s.at, s.received = now, 0
	return rate, true
}

// Used only after a failed disk write, so the live UI still reflects reality.
// A later successful save persists this revision and advances it again.
func (a *App) publishDownloadFallbackLocked(task DownloadTask) {
	task.Revision = a.downloads[task.ID].Revision + 1
	task.UpdatedAt = time.Now()
	if task.State != "downloading" {
		task.BytesPerSecond = 0
	}
	a.downloads[task.ID] = task
	a.emit("download-task", task)
}

// Persist all matching task invalidations together. If persistence fails after
// media is gone, retain library records for retry and publish the truthful live
// state with an explicit error instead of advertising playable completed media.
func (a *App) invalidateEpisodeDownloadsLocked(subjectID int, episode float64, path string) error {
	next := maps.Clone(a.downloads)
	var changed []DownloadTask
	for id, task := range next {
		matches := task.SubjectID == subjectID && task.Episode == episode || id == downloadKey(subjectID, episode)
		if !matches || (path != "" && filepath.Clean(a.absoluteMediaPath(task.Path)) != filepath.Clean(a.absoluteMediaPath(path))) {
			continue
		}
		if task.State != "completed" && !task.LocalReady && task.State != "removed" {
			continue
		}
		if activeDownload(task.State) {
			continue
		}
		if cancel := a.downloadDanmaku[id]; cancel != nil {
			cancel()
			delete(a.downloadDanmaku, id)
		}
		task.State, task.LocalReady, task.Progress, task.BytesPerSecond = "removed", false, 0, 0
		task.DanmakuState, task.DanmakuCount, task.Error = "", 0, ""
		task.Revision++
		task.UpdatedAt = time.Now()
		next[id] = task
		changed = append(changed, task)
	}
	if len(changed) == 0 {
		return nil
	}
	a.downloadPersist.gen++
	err := a.writeDownloadSnapshot(a.downloadPersist.gen, next)
	if err == nil {
		a.downloadPersist.savedAt = time.Now()
	}
	a.downloads = next
	for _, task := range changed {
		if err != nil {
			task.Error = "本地视频已移除，保存任务失败，请重试: " + err.Error()
			a.downloads[task.ID] = task
		}
		a.emit("download-task", task)
	}
	return err
}
