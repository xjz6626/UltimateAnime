package main

import (
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"UltimateAnime/pkg/storage"
)

type SeasonCleanupResult struct {
	Plan    string   `json:"plan"`
	Cutoff  string   `json:"cutoff"`
	Videos  int      `json:"videos"`
	Bytes   int64    `json:"bytes"`
	Missing int      `json:"missing"`
	Skipped int      `json:"skipped"`
	Errors  []string `json:"errors"`
}

// Desktop settings only. Use the library's indexed paths, including archived
// follows and earlier download directories. Never traverse a media directory.
func (a *App) CleanPastSeasonVideos(confirmedPlan string) (SeasonCleanupResult, error) {
	return a.cleanPastSeasonVideos(quarterStart(time.Now()), confirmedPlan)
}

func (a *App) cleanPastSeasonVideos(cutoff time.Time, confirmedPlan string) (SeasonCleanupResult, error) {
	result := SeasonCleanupResult{Cutoff: cutoff.Format("2006-01-02")}
	a.playerMu.Lock()
	defer a.playerMu.Unlock()
	a.downloadMu.Lock()
	defer a.downloadMu.Unlock()
	if err := a.loadDownloadsLocked(); err != nil {
		return result, err
	}
	a.followMu.Lock()
	defer a.followMu.Unlock()
	list, err := a.readLibraryLocked()
	if err != nil {
		return result, err
	}
	files := a.pastSeasonFilesLocked(list, cutoff, &result)
	// Bind confirmation to the files that were previewed, including their
	// versions. Downloads can complete while the confirmation dialog is open.
	var fingerprints []string
	for _, f := range files {
		fingerprints = append(fingerprints, fmt.Sprintf("%d/%q/%q/%d/%d/%t", f.item.SubjectID, f.key, f.path, f.size, f.modified, f.missing))
	}
	slices.Sort(fingerprints)
	result.Plan = fmt.Sprintf("%x", sha256.Sum256([]byte(result.Cutoff+"\n"+strings.Join(fingerprints, "\n"))))
	if confirmedPlan != "" && confirmedPlan != result.Plan {
		return result, fmt.Errorf("待清理的视频已变化，请重新预览")
	}
	changed := false
	for _, f := range files {
		if confirmedPlan != "" {
			if err := a.removeSeasonVideo(f.path); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", f.path, err))
				continue
			}
			if task, ok := a.downloads[downloadKey(f.item.SubjectID, f.ep)]; ok && filepath.Clean(a.absoluteMediaPath(task.Path)) == f.path && (task.LocalReady || task.State == "completed") {
				task.State, task.Progress, task.LocalReady = "removed", 0, false
				task.DanmakuState, task.DanmakuCount, task.Error = "", 0, ""
				if err := a.saveDownloadLocked(task); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("更新任务 %s 失败: %v", task.ID, err))
					continue
				}
			}
			delete(f.item.LocalFiles, f.key)
			clearDownloadRecord(f.item, f.ep)
			changed = true
		}
		if f.missing {
			result.Missing++
		} else {
			result.Videos++
			result.Bytes += f.size
		}
	}
	if changed {
		if err := storage.WriteJSON(filepath.Join(a.dataDir(), "followed.json"), list); err != nil {
			return result, fmt.Errorf("已处理视频，保存片库失败，请重试清理: %w", err)
		}
	}
	return result, nil
}

type pastSeasonFile struct {
	item           *FollowedItem
	key, path      string
	ep             float64
	size, modified int64
	missing        bool
}

func (a *App) pastSeasonFilesLocked(list []FollowedItem, cutoff time.Time, result *SeasonCleanupResult) []pastSeasonFile {
	var files []pastSeasonFile
	// Two tracked paths can refer to different encodes with one shared ASS.
	references := make(map[string]int)
	for _, item := range list {
		for _, path := range item.LocalFiles {
			references[strings.ToLower(danmakuPath(filepath.Clean(a.absoluteMediaPath(path))))]++
		}
	}
	for i := range list {
		item := &list[i]
		premiere, err := time.ParseInLocation("2006-01-02", item.AirDate, cutoff.Location())
		if err != nil {
			result.Skipped += len(item.LocalFiles)
			continue
		}
		if !premiere.Before(cutoff) {
			continue
		}
		for key, indexed := range item.LocalFiles {
			ep, err := strconv.ParseFloat(key, 64)
			path := filepath.Clean(a.absoluteMediaPath(indexed))
			id := downloadKey(item.SubjectID, ep)
			task := a.downloads[id]
			if err != nil || ep <= 0 || math.IsNaN(ep) || math.IsInf(ep, 0) || !isCleanupVideo(path) ||
				references[strings.ToLower(danmakuPath(path))] > 1 ||
				a.playerSessions[id] != nil || activeDownload(task.State) || a.downloadRuns[id] != nil || a.downloadDanmaku[id] != nil ||
				(a.nextPlayback != nil && a.nextPlayback.SubjectID == item.SubjectID && a.nextPlayback.Episode == ep) {
				result.Skipped++
				continue
			}
			info, err := os.Lstat(path)
			missing := os.IsNotExist(err)
			if missing {
				// An unmounted drive should keep its library entry for a later retry.
				_, err = os.Stat(filepath.Dir(path))
			}
			if err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", path, err))
				continue
			}
			if !missing && !info.Mode().IsRegular() {
				result.Skipped++
				continue
			}
			f := pastSeasonFile{item: item, key: key, path: path, ep: ep, missing: missing}
			if !missing {
				f.size, f.modified = info.Size(), info.ModTime().UnixNano()
			}
			files = append(files, f)
		}
	}
	return files
}

func isCleanupVideo(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mkv", ".mp4", ".avi", ".webm", ".mov", ".flv", ".wmv", ".m4v", ".ts", ".m2ts", ".mpg", ".mpeg", ".ogm", ".rmvb", ".vob", ".3gp", ".asf", ".m2v", ".mts":
		return true
	}
	return false
}

func (a *App) removeSeasonVideo(path string) error {
	a.danmakuMu.Lock()
	defer a.danmakuMu.Unlock()
	for _, file := range []string{danmakuPath(path), path} {
		info, err := os.Lstat(file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s 不是普通文件", file)
		}
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
