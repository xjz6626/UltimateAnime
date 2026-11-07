package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPastSeasonCleanupPreviewScopeAndRetry(t *testing.T) {
	a := libraryApp(t)
	oldFile := "1_old.MKV"
	old := FollowedItem{SubjectID: 1, AirDate: "2026-09-30", Archived: true, DownloadedEps: []float64{1, 2, 3, 4, 5},
		WatchedEps: []float64{1}, EpisodeMagnets: map[string]string{"1": "magnet"},
		LocalFiles: map[string]string{"1": oldFile, "2": "2_busy.mp4", "3": "missing.mp4", "4": "4_playing.mp4", "5": "config.json"}}
	list := []FollowedItem{old}
	for i, date := range []string{"2026-10-01", "2027-01-01", ""} {
		list = append(list, FollowedItem{SubjectID: i + 2, AirDate: date, LocalFiles: map[string]string{"1": date + "safe.mp4"}})
	}
	for _, item := range list {
		for _, path := range item.LocalFiles {
			if path != "missing.mp4" {
				if err := os.WriteFile(a.absoluteMediaPath(path), []byte("content"), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, path := range []string{danmakuPath(oldFile), "untracked.mp4"} {
		if err := os.WriteFile(a.absoluteMediaPath(path), []byte("keep or delete"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if result := a.saveFollowedList(list); result != "Success" {
		t.Fatal(result)
	}
	if err := a.loadDownloadsLocked(); err != nil {
		t.Fatal(err)
	}
	a.downloads["1:1"] = DownloadTask{ID: "1:1", State: "completed", LocalReady: true, Path: a.absoluteMediaPath(oldFile)}
	a.downloads["1:2"] = DownloadTask{ID: "1:2", State: "downloading"}
	a.playerSessions = map[string]*playerSession{"1:4": {}}
	cutoff := quarterStart(time.Date(2026, 11, 7, 0, 0, 0, 0, time.Local))
	plan := ""
	for _, preview := range []bool{true, false} {
		result, err := a.cleanPastSeasonVideos(cutoff, plan)
		plan = result.Plan
		if err != nil || result.Cutoff != "2026-10-01" || result.Videos != 1 || result.Bytes != 7 || result.Missing != 1 || result.Skipped != 4 || len(result.Errors) != 0 {
			t.Fatal(preview, result, err)
		}
		for _, path := range []string{oldFile, danmakuPath(oldFile)} {
			_, err := os.Stat(a.absoluteMediaPath(path))
			if preview && err != nil || !preview && !os.IsNotExist(err) {
				t.Fatal(path, preview, err)
			}
		}
	}
	for _, path := range []string{"2_busy.mp4", "4_playing.mp4", "config.json", "2026-10-01safe.mp4", "2027-01-01safe.mp4", "safe.mp4", "untracked.mp4"} {
		if _, err := os.Stat(filepath.Join(a.dataDir(), path)); err != nil {
			t.Fatal(err)
		}
	}
	after, err := a.readLibrary()
	if err != nil || len(after[0].LocalFiles) != 3 || len(after[0].DownloadedEps) != 3 || len(after[0].WatchedEps) != 1 || after[0].EpisodeMagnets["1"] != "magnet" || !after[0].Archived {
		t.Fatal(after, err)
	}
	if task := a.downloads["1:1"]; task.State != "removed" || task.LocalReady {
		t.Fatal(task)
	}
	if r, err := a.cleanPastSeasonVideos(cutoff, plan); err == nil || r.Videos != 0 || r.Missing != 0 {
		t.Fatal(r, err)
	}
}

func TestCleanupRequiresCurrentPreviewAndKeepsFailuresRetryable(t *testing.T) {
	a := libraryApp(t)
	item := FollowedItem{SubjectID: 7, AirDate: "2026-07-01", LocalFiles: map[string]string{"1": "show.mp4"}, DownloadedEps: []float64{1}}
	if r := a.saveFollowedList([]FollowedItem{item}); r != "Success" {
		t.Fatal(r)
	}
	video := a.absoluteMediaPath("show.mp4")
	if err := os.WriteFile(video, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	plan, err := a.cleanPastSeasonVideos(cutoff, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(video, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.cleanPastSeasonVideos(cutoff, plan.Plan); err == nil {
		t.Fatal("accepted stale preview")
	}
	if err := os.Mkdir(danmakuPath(video), 0700); err != nil {
		t.Fatal(err)
	}
	plan, err = a.cleanPastSeasonVideos(cutoff, "")
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.cleanPastSeasonVideos(cutoff, plan.Plan)
	if err != nil || len(result.Errors) != 1 || result.Videos != 0 {
		t.Fatal(result, err)
	}
	list, err := a.readLibrary()
	if err != nil || list[0].LocalFiles["1"] == "" {
		t.Fatal(list, err)
	}
	if _, err := os.Stat(video); err != nil {
		t.Fatal(err)
	}
}
