package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"UltimateAnime/pkg/pikpak"
)

func readSavedDownloads(t *testing.T, a *App) map[string]DownloadTask {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(a.dataDir(), "downloads.json"))
	if err != nil {
		t.Fatal(err)
	}
	tasks := map[string]DownloadTask{}
	if err := json.Unmarshal(data, &tasks); err != nil {
		t.Fatal(err)
	}
	return tasks
}

func seedDownload(t *testing.T, a *App, task DownloadTask) {
	t.Helper()
	if _, err := a.GetDownloadTasks(); err != nil {
		t.Fatal(err)
	}
	a.downloadMu.Lock()
	defer a.downloadMu.Unlock()
	if err := a.saveDownloadLocked(task); err != nil {
		t.Fatal(err)
	}
}

func TestProgressUpdatesThrottleDiskButStateChangesPersist(t *testing.T) {
	a := libraryApp(t)
	task := DownloadTask{ID: "42:1", SubjectID: 42, Episode: 1, State: "downloading", Retries: 1}
	seedDownload(t, a, task)
	for i := 1; i <= 50; i++ {
		task.Progress = float64(i)
		if err := a.updateDownloadProgress(&task); err != nil {
			t.Fatal(err)
		}
	}
	if saved := readSavedDownloads(t, a)[task.ID]; saved.Progress != 0 {
		t.Fatalf("every progress tick was written: %+v", saved)
	}
	if tasks, _ := a.GetDownloadTasks(); len(tasks) != 1 || tasks[0].Progress != 50 {
		t.Fatalf("live snapshot missed progress: %+v", tasks)
	}

	a.downloadMu.Lock()
	a.downloadPersist.savedAt = time.Now().Add(-downloadProgressPersistInterval)
	a.downloadMu.Unlock()
	task.Progress = 60
	if err := a.updateDownloadProgress(&task); err != nil {
		t.Fatal(err)
	}
	if saved := readSavedDownloads(t, a)[task.ID]; saved.Progress != 60 {
		t.Fatalf("progress not flushed after interval: %+v", saved)
	}
	task.Progress = 70
	if err := a.updateDownloadProgress(&task); err != nil {
		t.Fatal(err)
	}
	if saved := readSavedDownloads(t, a)[task.ID]; saved.Progress != 60 {
		t.Fatalf("progress flushed inside interval: %+v", saved)
	}

	task.State = "paused"
	if err := a.updateDownload(&task); err != nil {
		t.Fatal(err)
	}
	if saved := readSavedDownloads(t, a)[task.ID]; saved.State != "paused" || saved.Progress != 70 {
		t.Fatalf("state change not written immediately: %+v", saved)
	}

	// A stale snapshot generation must not overwrite newer data.
	if err := a.writeDownloadSnapshot(1, map[string]DownloadTask{task.ID: {ID: task.ID, State: "downloading"}}); err != nil {
		t.Fatal(err)
	}
	if saved := readSavedDownloads(t, a)[task.ID]; saved.State != "paused" {
		t.Fatalf("stale snapshot overwrote newer state: %+v", saved)
	}
}

func TestOfflinePollingBacksOffAndWarnsOncePerOutage(t *testing.T) {
	oldInterval, oldMax := offlinePollInterval, offlinePollMaxInterval
	offlinePollInterval, offlinePollMaxInterval = time.Millisecond, 4*time.Millisecond
	t.Cleanup(func() { offlinePollInterval, offlinePollMaxInterval = oldInterval, oldMax })
	a := libraryApp(t)
	client := pikpak.NewPikPakClient("owner", "x", "")
	var calls atomic.Int32
	client.Client.SetTransport(pikpakRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch n := calls.Add(1); {
		case n <= 4 || n == 6 || n == 7:
			return pikpakJSONResponse(r, 400, `{"error_code":500,"error":"busy"}`), nil
		case n == 5:
			return pikpakJSONResponse(r, 200, `{"tasks":[{"id":"cloud","phase":"PHASE_TYPE_RUNNING"}]}`), nil
		default:
			return pikpakJSONResponse(r, 200, `{"tasks":[{"id":"cloud","phase":"PHASE_TYPE_COMPLETE","file_id":"file"}]}`), nil
		}
	}))
	got, err := a.waitOfflineTask(context.Background(), client, pikpak.OfflineTask{ID: "cloud"})
	if err != nil || got.FileID != "file" {
		t.Fatalf("got %+v, %v", got, err)
	}
	warns, recovers := 0, 0
	a.logMu.RLock()
	for _, entry := range a.logHistory {
		switch {
		case entry["level"] == "WARN" && strings.Contains(entry["message"], "云端任务暂时无法查询"):
			warns++
		case entry["level"] == "INFO" && strings.Contains(entry["message"], "云端任务查询已恢复"):
			recovers++
		}
	}
	a.logMu.RUnlock()
	if warns != 2 || recovers != 2 {
		t.Fatalf("warns=%d recovers=%d calls=%d", warns, recovers, calls.Load())
	}
}

func TestTaskClientReusesCachedAccountAndDropsUnavailable(t *testing.T) {
	a := libraryApp(t)
	settings := &a.configMgr.Data.GlobalSettings
	settings.PikPakUsers = []string{"owner", "other"}
	cached := pikpak.NewPikPakClient("other", "x", "")
	cached.Client.SetTransport(pikpakRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Error("cached client unexpectedly logged in again")
		return pikpakJSONResponse(r, 500, `{}`), nil
	}))
	seed := func() {
		a.downloadClients = map[string]cachedDownloadClient{"other": {cached, settings.PikPakPassword, settings.Proxy}}
	}
	seed()
	task := DownloadTask{Account: "other"}
	for range 3 {
		if got, err := a.taskClientContext(a.taskContext(), task); err != nil || got != cached {
			t.Fatalf("cache not reused: %v", err)
		}
	}
	if result := a.SetAccountBlockStatus("other", true); result != "Success" {
		t.Fatal(result)
	}
	if _, err := a.taskClientContext(a.taskContext(), task); err == nil {
		t.Fatal("disabled account returned a client")
	}
	if _, ok := a.downloadClients["other"]; ok {
		t.Fatal("disabled account stayed cached")
	}
	if result := a.SetAccountBlockStatus("other", false); result != "Success" {
		t.Fatal(result)
	}
	seed()
	settings.PikPakUsers = []string{"owner"}
	if _, err := a.taskClientContext(a.taskContext(), task); err == nil {
		t.Fatal("removed account returned a client")
	}
	if _, ok := a.downloadClients["other"]; ok {
		t.Fatal("removed account stayed cached")
	}
}

func TestPikPakAuthErrorDetection(t *testing.T) {
	for _, err := range []error{
		fmt.Errorf("PikPak 重新登录失败: %w", errors.New("x")),
		errors.New("api error 4122: expired token"),
		errors.New("api error 16: unauthenticated"),
	} {
		if !isPikPakAuthError(err) {
			t.Errorf("missed auth error: %v", err)
		}
	}
	for _, err := range []error{nil, errors.New("api error 9: captcha"), context.Canceled} {
		if isPikPakAuthError(err) {
			t.Errorf("false auth error: %v", err)
		}
	}
}

func TestDanmakuEntryIsReleasedOnlyByItsOwner(t *testing.T) {
	a := libraryApp(t)
	a.downloadDanmaku = map[string]context.CancelFunc{"x": func() {}}
	a.downloadDanmakuTokens = map[string]uint64{"x": 2}
	a.releaseTaskDanmaku("x", 1)
	if a.downloadDanmaku["x"] == nil {
		t.Fatal("stale worker removed the newer entry")
	}
	a.releaseTaskDanmaku("x", 2)
	if len(a.downloadDanmaku) != 0 || len(a.downloadDanmakuTokens) != 0 {
		t.Fatal("owner did not release its entry")
	}
}

func TestDanmakuWorkerReleasesEntryOnEarlyExit(t *testing.T) {
	a := libraryApp(t)
	a.configMgr.Data.Danmaku.Enabled = false
	task := DownloadTask{ID: "42:1", SubjectID: 42, Episode: 1, State: "downloading", Path: filepath.Join(t.TempDir(), "ep.mkv")}
	seedDownload(t, a, task)
	a.startTaskDanmaku(task, false)
	a.downloadMu.Lock()
	cancel := a.downloadDanmaku[task.ID]
	a.downloadMu.Unlock()
	if cancel != nil {
		cancel() // force the ctx.Err() early-return path
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.downloadMu.Lock()
		left := len(a.downloadDanmaku) + len(a.downloadDanmakuTokens)
		a.downloadMu.Unlock()
		if left == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("danmaku entry leaked after worker exit")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestUnsavedFailureDoesNotOverwriteNewerRun(t *testing.T) {
	a := libraryApp(t)
	seedDownload(t, a, DownloadTask{ID: "42:1", SubjectID: 42, Episode: 1, State: "downloading", Retries: 2})
	if a.storeUnsavedDownload(&DownloadTask{ID: "42:1", State: "failed", Retries: 1}) {
		t.Fatal("stale run stored its failure")
	}
	if tasks, _ := a.GetDownloadTasks(); tasks[0].State != "downloading" {
		t.Fatalf("newer run overwritten: %+v", tasks[0])
	}
	if !a.storeUnsavedDownload(&DownloadTask{ID: "42:1", State: "failed", Retries: 2}) {
		t.Fatal("current run could not store its failure")
	}
}
