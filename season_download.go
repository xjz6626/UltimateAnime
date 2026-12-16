package main

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// One-click season fill: every missing episode gets its own single-episode
// resource and download task. Each task spends one PikPak offline submission and
// fits in any free 6 GB account; createOfflineTask rotates accounts as quotas run out.

type SeasonAccount struct {
	Name      string `json:"name"`
	Remaining int    `json:"remaining"`
}

type SeasonPlan struct {
	Episodes         []float64       `json:"episodes"`
	Skipped          []float64       `json:"skipped_episodes"`
	Reusable         []float64       `json:"reusable_episodes"`
	OfflineNeeded    int             `json:"offline_needed"`
	OfflineAvailable int             `json:"offline_available"`
	OfflineLimit     int             `json:"offline_limit"`
	Accounts         []SeasonAccount `json:"accounts"`
	LocalFreeBytes   int64           `json:"local_free_bytes"`
	Warnings         []string        `json:"warnings"`
	CanStart         bool            `json:"can_start"`
	Reason           string          `json:"reason"`
}

type seasonRunKey struct {
	app     *App
	subject int
}

var seasonRuns sync.Map

func (a *App) PrepareSeasonDownload(subjectID int, episodes []float64) (SeasonPlan, error) {
	plan := SeasonPlan{Episodes: []float64{}, Skipped: []float64{}, Reusable: []float64{}, Accounts: []SeasonAccount{}, Warnings: []string{}, LocalFreeBytes: -1, OfflineLimit: pikpakDailyOfflineLimit}
	if subjectID <= 0 || len(episodes) == 0 {
		return plan, fmt.Errorf("无效的番剧或集数")
	}
	requested := []float64{}
	for _, ep := range episodes {
		if ep <= 0 || math.IsNaN(ep) || math.IsInf(ep, 0) {
			return plan, fmt.Errorf("无效的番剧或集数")
		}
		if !slices.Contains(requested, ep) {
			requested = append(requested, ep)
		}
	}
	slices.Sort(requested)
	if a.configMgr == nil {
		return plan, fmt.Errorf("PikPak 配置未初始化")
	}
	snapshot := a.configMgr.Snapshot()
	settings := snapshot.GlobalSettings
	if a.currentPikPakClient() == nil && (len(settings.PikPakUsers) == 0 || settings.PikPakPassword == "") {
		return plan, fmt.Errorf("请先在桌面设置中配置 PikPak 账号和密码")
	}
	list, err := a.readLibrary()
	if err != nil {
		return plan, err
	}
	var followed *FollowedItem
	for i := range list {
		if list[i].SubjectID == subjectID {
			followed = &list[i]
			break
		}
	}
	if followed == nil {
		return plan, fmt.Errorf("请先追番")
	}

	a.downloadMu.Lock()
	if err := a.loadDownloadsLocked(); err != nil {
		a.downloadMu.Unlock()
		return plan, err
	}
	for _, ep := range requested {
		key := downloadKey(subjectID, ep)
		task, tracked := a.downloads[key]
		if slices.Contains(followed.DownloadedEps, ep) || (tracked && activeDownload(task.State)) || a.downloadRuns[key] != nil {
			plan.Skipped = append(plan.Skipped, ep)
			continue
		}
		plan.Episodes = append(plan.Episodes, ep)
		// A paused or interrupted task that already owns a cloud copy resumes without a new submission.
		cached := followed.EpisodeMagnets[fmt.Sprint(ep)]
		reusable := tracked && cached != "" && task.Magnet == cached && !task.CloudFailed && (task.CloudID != "" || task.FileID != "")
		if reusable {
			plan.Reusable = append(plan.Reusable, ep)
		} else {
			plan.OfflineNeeded++
		}
	}
	a.downloadMu.Unlock()

	for _, user := range settings.PikPakUsers {
		user = strings.TrimSpace(user)
		if user == "" {
			continue
		}
		remaining := a.offlineRemaining(user)
		plan.Accounts = append(plan.Accounts, SeasonAccount{Name: user, Remaining: remaining})
		plan.OfflineAvailable += remaining
	}

	root := strings.TrimSpace(snapshot.LocalStorage.AnimeDir)
	if root == "" {
		root = "Downloads"
	}
	if !filepath.IsAbs(root) {
		root = filepath.Join(a.dataDir(), root)
	}
	plan.LocalFreeBytes = freeDiskBytes(root)

	switch {
	case len(plan.Episodes) == 0:
		plan.Reason = "所选集均已下载或正在下载"
	case plan.OfflineNeeded > 0 && plan.OfflineAvailable == 0:
		plan.Reason = fmt.Sprintf("今日所有账号的离线次数已用完（每账号约 %d 次/天），请明天再试", pikpakDailyOfflineLimit)
	default:
		plan.CanStart = true
	}
	if plan.OfflineNeeded > 0 {
		plan.Warnings = append(plan.Warnings, "剩余次数按本机记录估算；账号若在别处用过，实际可能更少")
	}
	return plan, nil
}

// StartSeasonDownload finds a resource for each episode in the background and
// queues it. Progress is published as season-download-progress events.
func (a *App) StartSeasonDownload(subjectID int, episodes []float64) string {
	plan, err := a.PrepareSeasonDownload(subjectID, episodes)
	if err != nil {
		return "Error: " + err.Error()
	}
	if !plan.CanStart {
		return "Error: " + plan.Reason
	}
	key := seasonRunKey{a, subjectID}
	if _, running := seasonRuns.LoadOrStore(key, true); running {
		return "Existing"
	}
	go func() {
		defer seasonRuns.Delete(key)
		ctx := a.taskContext()
		total := len(plan.Episodes)
		queued, failed := 0, []string{}
		for i, ep := range plan.Episodes {
			if ctx.Err() != nil {
				break
			}
			problem := ""
			magnet := a.SearchEpisodeMagnet(subjectID, ep)
			if !strings.HasPrefix(strings.ToLower(magnet), "magnet:") {
				problem = strings.TrimPrefix(magnet, "Error: ")
				if problem == "" {
					problem = "未找到资源"
				}
			} else if result := a.DownloadEpisode(subjectID, ep, magnet); result != "Started" && result != "Existing" && result != "Completed" {
				problem = strings.TrimPrefix(result, "Error: ")
			}
			if problem == "" {
				queued++
			} else {
				failed = append(failed, fmt.Sprintf("第 %g 集: %s", ep, problem))
				a.Log("WARN", fmt.Sprintf("一键补全第 %g 集未能开始: %s", ep, problem))
			}
			a.emit("season-download-progress", map[string]any{"subject_id": subjectID, "ep_sort": ep, "done": i + 1, "total": total, "error": problem})
		}
		a.Log("INFO", fmt.Sprintf("一键补全: %d 集加入下载队列，%d 集未找到资源或未能开始", queued, len(failed)))
		a.emit("season-download-done", map[string]any{"subject_id": subjectID, "queued": queued, "failed": failed})
	}()
	return "Started"
}
