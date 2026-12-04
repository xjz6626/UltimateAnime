package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"UltimateAnime/pkg/bangumi"
	"UltimateAnime/pkg/storage"
)

func completedEpisode(t *testing.T) (*App, string) {
	t.Helper()
	a := libraryApp(t)
	if result := a.FollowLocal(bangumi.Subject{ID: 42, Name: "Test"}); result != "Success" {
		t.Fatal(result)
	}
	path := filepath.Join(a.dataDir(), "video.mkv")
	if err := os.WriteFile(path, []byte("video"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.markEpisodeDownloaded(42, 1, path); err != nil {
		t.Fatal(err)
	}
	a.downloadMu.Lock()
	defer a.downloadMu.Unlock()
	if err := a.loadDownloadsLocked(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"42:1", "older-copy"} {
		if err := a.saveDownloadLocked(DownloadTask{ID: id, SubjectID: 42, Episode: 1, Path: path, State: "completed", LocalReady: true, Progress: 100}); err != nil {
			t.Fatal(err)
		}
	}
	return a, path
}

func TestLocalInvalidationUpdatesAllMatchingDownloadTasks(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "delete", true: "missing"}[missing], func(t *testing.T) {
			a, path := completedEpisode(t)
			// A different local encode and another episode must stay untouched.
			for _, task := range []DownloadTask{{ID: "other-path", SubjectID: 42, Episode: 1, Path: path + ".other", State: "completed", LocalReady: true}, {ID: "other-episode", SubjectID: 42, Episode: 2, Path: path, State: "completed", LocalReady: true}} {
				if err := a.saveDownloadLocked(task); err != nil {
					t.Fatal(err)
				}
			}
			events, unsubscribe := a.webEvents.subscribe()
			defer unsubscribe()
			var result string
			if missing {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				result = a.removeEpisodeRecord(42, 1, path)
			} else {
				result = a.DeleteEpisodeData(42, 1)
			}
			if result != "Success" {
				t.Fatal(result)
			}
			var stored map[string]DownloadTask
			data, err := os.ReadFile(filepath.Join(a.dataDir(), "downloads.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &stored); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"42:1", "older-copy"} {
				task := stored[id]
				if task.State != "removed" || task.LocalReady || task.Revision != 2 || task.Progress != 0 {
					t.Fatalf("invalidated: %+v", task)
				}
			}
			for _, id := range []string{"other-path", "other-episode"} {
				if stored[id].State != "completed" {
					t.Fatalf("unrelated task changed: %+v", stored[id])
				}
			}
			for range 2 {
				select {
				case data := <-events:
					var event struct {
						Data DownloadTask `json:"data"`
					}
					if err := json.Unmarshal(data, &event); err != nil {
						t.Fatal(err)
					}
					if event.Data.State != "removed" || event.Data.Revision != stored[event.Data.ID].Revision {
						t.Fatalf("event: %s", data)
					}
				default:
					t.Fatal("missing removal event")
				}
			}
			list, err := a.readLibrary()
			if err != nil || len(list[0].DownloadedEps) != 0 || list[0].LocalFiles["1"] != "" {
				t.Fatalf("library: %+v %v", list, err)
			}
		})
	}
}

func TestInvalidationPersistenceFailureIsVisibleAndRetryable(t *testing.T) {
	a, path := completedEpisode(t)
	backup := filepath.Join(a.dataDir(), "downloads.json.bak")
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	result := a.DeleteEpisodeData(42, 1)
	if !strings.HasPrefix(result, "Error:") {
		t.Fatal(result)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("media not deleted: %v", err)
	}
	tasks, err := a.GetDownloadTasks()
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		if task.LocalReady || task.State != "removed" || !strings.Contains(task.Error, "保存任务失败") {
			t.Fatalf("untruthful live state: %+v", task)
		}
	}
	list, _ := a.readLibrary()
	if list[0].LocalFiles["1"] != path {
		t.Fatal("retry record discarded")
	}
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if result := a.DeleteEpisodeData(42, 1); result != "Success" {
		t.Fatal(result)
	}
	loaded := &App{configMgr: a.configMgr}
	persisted, err := loaded.GetDownloadTasks()
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range persisted {
		if task.State != "removed" || task.Error != "" || task.Revision != 3 {
			t.Fatalf("retry: %+v", task)
		}
	}
}

func TestDownloadRevisionOrdersStaleSnapshotsAndConcurrentMutations(t *testing.T) {
	a := libraryApp(t)
	a.downloadMu.Lock()
	if err := a.loadDownloadsLocked(); err != nil {
		t.Fatal(err)
	}
	task := DownloadTask{ID: "42:1", State: "downloading"}
	if err := a.saveDownloadLocked(task); err != nil {
		t.Fatal(err)
	}
	a.downloadMu.Unlock()
	events, unsubscribe := a.webEvents.subscribe()
	defer unsubscribe()
	var group sync.WaitGroup
	for range 12 {
		group.Add(1)
		go func() {
			defer group.Done()
			snapshot := task
			snapshot.Progress = 50
			if err := a.updateDownload(&snapshot); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	for want := uint64(2); want <= 13; want++ {
		var event struct {
			Data DownloadTask `json:"data"`
		}
		select {
		case data := <-events:
			if err := json.Unmarshal(data, &event); err != nil {
				t.Fatal(err)
			}
			if event.Data.Revision != want {
				t.Fatalf("revision=%d want=%d", event.Data.Revision, want)
			}
		default:
			t.Fatal("missing update")
		}
	}
	tasks, err := a.GetDownloadTasks()
	if err != nil || tasks[0].Revision != 13 {
		t.Fatalf("snapshot: %+v %v", tasks, err)
	}
	// A failed transactional write neither emits nor advances the public revision.
	backup := filepath.Join(a.dataDir(), "downloads.json.bak")
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	if err := a.updateDownload(&task); err == nil {
		t.Fatal("expected persistence error")
	}
	tasks, _ = a.GetDownloadTasks()
	if tasks[0].Revision != 13 {
		t.Fatalf("failed save advanced revision: %+v", tasks[0])
	}
	select {
	case <-events:
		t.Fatal("uncommitted event emitted")
	default:
	}
}

func TestRecoveryMutationAdvancesAndPersistsRevision(t *testing.T) {
	a := libraryApp(t)
	task := DownloadTask{ID: "42:1", State: "downloading", Revision: 19, DanmakuState: "preparing", BytesPerSecond: 900}
	if err := storage.WriteJSON(filepath.Join(a.dataDir(), "downloads.json"), map[string]DownloadTask{task.ID: task}); err != nil {
		t.Fatal(err)
	}
	tasks, err := a.GetDownloadTasks()
	if err != nil || tasks[0].Revision != 20 || tasks[0].State != "interrupted" {
		t.Fatalf("recovery: %+v %v", tasks, err)
	}
	next := &App{configMgr: a.configMgr}
	tasks, err = next.GetDownloadTasks()
	if err != nil || tasks[0].Revision != 20 {
		t.Fatalf("repeated recovery: %+v %v", tasks, err)
	}
}

func TestSaveAppConfigPreservesLoginButHonorsManualCookieEdits(t *testing.T) {
	a := libraryApp(t)
	stale := a.configMgr.Snapshot()
	if err := a.configMgr.UpdateBilibiliCookie("SESSDATA=fresh"); err != nil {
		t.Fatal(err)
	}
	stale.Player.MPVArgs = "--fullscreen"
	save := func(cfg any) {
		t.Helper()
		data, _ := json.Marshal(cfg)
		if result := a.SaveAppConfig(string(data)); result != "Success" {
			t.Fatal(result)
		}
	}
	save(stale)
	current := a.configMgr.Snapshot()
	if current.Danmaku.BilibiliCookie != "SESSDATA=fresh" || current.Player.MPVArgs != "--fullscreen" || current.Danmaku.BilibiliCookieRevision != 1 {
		t.Fatal("stale config overwrote QR cookie or settings")
	}
	// Even a form opened before login can deliberately enter a different cookie.
	stale.Danmaku.BilibiliCookie = "SESSDATA=manual"
	save(stale)
	if a.configMgr.Snapshot().Danmaku.BilibiliCookie != "SESSDATA=manual" {
		t.Fatal("manual edit ignored")
	}
	clear := a.configMgr.Snapshot()
	clear.Danmaku.BilibiliCookie = ""
	save(clear)
	if a.configMgr.Snapshot().Danmaku.BilibiliCookie != "" {
		t.Fatal("manual clear ignored")
	}
	// A login clear is also protected against a stale settings snapshot.
	old := a.configMgr.Snapshot()
	if err := a.configMgr.UpdateBilibiliCookie("login-two"); err != nil {
		t.Fatal(err)
	}
	if result := a.ClearBilibiliLogin(); result != "Success" {
		t.Fatal(result)
	}
	save(old)
	if a.configMgr.Snapshot().Danmaku.BilibiliCookie != "" {
		t.Fatal("stale snapshot undid logout")
	}
}

func TestJSONCacheConcurrentReadersNeverSeePartialWrites(t *testing.T) {
	a := libraryApp(t)
	path := filepath.Join(a.getCacheDir(), "atomic.json")
	payload := map[string]string{"data": strings.Repeat("value", 20000)}
	if err := a.saveJSONCache(path, payload); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 4 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 12 {
				if err := a.saveJSONCache(path, payload); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	for range 60 {
		var result map[string]string
		if ok, err := a.loadJSONCache(path, &result); !ok || err != nil || result["data"] != payload["data"] {
			t.Fatalf("partial cache: %v", err)
		}
	}
	group.Wait()
	files, _ := filepath.Glob(filepath.Join(a.getCacheDir(), ".atomic.json-*"))
	if len(files) != 0 {
		t.Fatalf("orphan temp files: %v", files)
	}
}

func TestDanmakuSelectionBackupAndFailurePreserveChoice(t *testing.T) {
	a := libraryApp(t)
	a.FollowLocal(bangumi.Subject{ID: 42, Name: "Test"})
	save := func(kind string) string { return a.SaveEpisodeDanmakuSource(42, 1, DanmakuChoice{Kind: kind}) }
	if result := save("skip"); result != "Success" {
		t.Fatal(result)
	}
	if result := save("auto"); result != "Success" {
		t.Fatal(result)
	}
	path, _ := a.danmakuChoicePath(42, 1)
	backup, err := os.ReadFile(path + ".bak")
	if err != nil || !strings.Contains(string(backup), `"skip"`) {
		t.Fatalf("backup: %s %v", backup, err)
	}
	if err := os.Remove(path + ".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".bak", 0700); err != nil {
		t.Fatal(err)
	}
	if result := save("skip"); !strings.HasPrefix(result, "Error:") {
		t.Fatal(result)
	}
	choice, err := a.loadDanmakuChoice(42, 1)
	if err != nil || choice.Kind != "auto" {
		t.Fatalf("choice lost: %+v %v", choice, err)
	}
}

func TestAppLockWaitCanBeCancelled(t *testing.T) {
	var mu sync.Mutex
	mu.Lock()
	defer mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := lockContext(ctx, &mu); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
