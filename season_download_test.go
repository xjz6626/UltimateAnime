package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"UltimateAnime/pkg/bangumi"
	"UltimateAnime/pkg/pikpak"
)

func seasonTestApp(t *testing.T, users ...string) *App {
	t.Helper()
	a := libraryApp(t)
	a.configMgr.Data.Danmaku.Enabled = false
	a.configMgr.Data.GlobalSettings.PikPakUsers = users
	a.configMgr.Data.GlobalSettings.PikPakPassword = "password"
	if result := a.FollowLocal(bangumi.Subject{ID: 42, Name: "Test"}); result != "Success" {
		t.Fatal(result)
	}
	return a
}

func TestPrepareSeasonDownloadCountsOfflineQuota(t *testing.T) {
	a := seasonTestApp(t, "one", "two")
	a.recordOfflineSubmit("one")
	for range pikpakDailyOfflineLimit {
		a.recordOfflineSubmit("two")
	}
	if err := a.markEpisodeDownloaded(42, 2, "x.mkv"); err != nil {
		t.Fatal(err)
	}
	plan, err := a.PrepareSeasonDownload(42, []float64{3, 1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(plan.Episodes) != "[1 3 4]" || fmt.Sprint(plan.Skipped) != "[2]" {
		t.Fatalf("episodes=%v skipped=%v", plan.Episodes, plan.Skipped)
	}
	if plan.OfflineNeeded != 3 || plan.OfflineAvailable != 2 || !plan.CanStart || len(plan.Accounts) != 2 {
		t.Fatalf("plan=%+v", plan)
	}
	if len(plan.Reusable) != 0 {
		t.Fatalf("unexpected reusable episodes: %v", plan.Reusable)
	}
	for range pikpakDailyOfflineLimit {
		a.recordOfflineSubmit("one")
	}
	if plan, _ = a.PrepareSeasonDownload(42, []float64{1}); plan.CanStart || !strings.Contains(plan.Reason, "已用完") {
		t.Fatalf("exhausted plan=%+v", plan)
	}
	if _, err := a.PrepareSeasonDownload(99, []float64{1}); err == nil {
		t.Fatal("unfollowed subject accepted")
	}
	if _, err := a.PrepareSeasonDownload(42, []float64{-1}); err == nil {
		t.Fatal("invalid episode accepted")
	}
}

func TestStartSeasonDownloadQueuesEachEpisode(t *testing.T) {
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "episode.mkv", time.Time{}, strings.NewReader("video"))
	}))
	var submits atomic.Int32
	client := pikpak.NewPikPakClient("owner", "password", "")
	client.Client.SetTransport(pikpakRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Path == "/v1/shield/captcha/init":
			return pikpakJSONResponse(r, 200, `{"captcha_token":"captcha"}`), nil
		case r.Method == http.MethodPost && r.URL.Path == "/drive/v1/files":
			n := submits.Add(1)
			return pikpakJSONResponse(r, 200, fmt.Sprintf(`{"file":{"id":"video%d","name":"episode.mkv"}}`, n)), nil
		default:
			return pikpakJSONResponse(r, 200, fmt.Sprintf(`{"id":"video","name":"episode.mkv","size":"5","kind":"drive#file","web_content_link":%q}`, media.URL)), nil
		}
	}))
	a := seasonTestApp(t, "owner")
	a.pikpakClient = client
	t.Cleanup(func() { a.shutdown(context.Background()); media.Close() })
	// Cached magnets keep the test off the network crawler.
	for _, ep := range []float64{1, 2} {
		if result := a.SaveEpisodeMagnet(42, ep, fmt.Sprintf("magnet:?xt=urn:btih:ep%g", ep)); result != "Success" {
			t.Fatal(result)
		}
	}
	if result := a.StartSeasonDownload(42, []float64{1, 2}); result != "Started" {
		t.Fatal(result)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tasks, _ := a.GetDownloadTasks()
		done := len(tasks) == 2
		for _, task := range tasks {
			done = done && task.State == "completed"
		}
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tasks, _ := a.GetDownloadTasks()
	if len(tasks) != 2 {
		t.Fatalf("tasks=%+v", tasks)
	}
	for _, task := range tasks {
		if task.State != "completed" {
			t.Fatalf("task=%+v", task)
		}
	}
	if submits.Load() != 2 || a.offlineUsageToday("owner") != 2 {
		t.Fatalf("submits=%d recorded=%d", submits.Load(), a.offlineUsageToday("owner"))
	}
	if result := a.StartSeasonDownload(42, []float64{1, 2}); !strings.HasPrefix(result, "Error") {
		t.Fatal("downloaded season restarted:", result)
	}
}
