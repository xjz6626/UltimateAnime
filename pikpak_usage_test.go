package main

import (
	"context"
	"errors"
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

func TestAccountProtectedAcrossCloudWaitAndTransfer(t *testing.T) {
	a := libraryApp(t)
	a.FollowLocal(bangumi.Subject{ID: 42, Name: "Test"})
	a.SaveEpisodeDanmakuSource(42, 1, DanmakuChoice{Kind: "skip"})
	a.workCtx, a.workCancel = context.WithCancel(context.Background())
	defer a.shutdown(context.Background())
	transferStarted := make(chan struct{})
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(transferStarted)
		<-r.Context().Done()
	}))
	defer media.Close()
	var complete atomic.Bool
	var posts, deletes atomic.Int32
	client := pikpak.NewPikPakClient("first", "password", "")
	client.Client.SetTransport(pikpakRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.URL.Path == "/v1/shield/captcha/init":
			return pikpakJSONResponse(r, 200, `{"captcha_token":"ok"}`), nil
		case r.Method == http.MethodPost && r.URL.Path == "/drive/v1/files":
			if posts.Add(1) == 1 {
				return pikpakJSONResponse(r, 200, `{"task":{"id":"cloud","phase":"PHASE_TYPE_RUNNING"}}`), nil
			}
			return pikpakJSONResponse(r, 200, `{"error_code":8,"error":"file_space_not_enough"}`), nil
		case r.URL.Path == "/drive/v1/tasks":
			if complete.Load() {
				return pikpakJSONResponse(r, 200, `{"tasks":[{"id":"cloud","phase":"PHASE_TYPE_COMPLETE","file_id":"video","file_name":"video.mkv"}]}`), nil
			}
			return pikpakJSONResponse(r, 200, `{"tasks":[{"id":"cloud","phase":"PHASE_TYPE_RUNNING"}]}`), nil
		case r.Method == http.MethodDelete || strings.Contains(r.URL.Path, "batchDelete") || strings.Contains(r.URL.Path, "trash"):
			deletes.Add(1)
			return pikpakJSONResponse(r, 200, `{}`), nil
		default:
			return pikpakJSONResponse(r, 200, fmt.Sprintf(`{"id":"video","kind":"drive#file","name":"video.mkv","size":"5","web_content_link":%q}`, media.URL)), nil
		}
	}))
	a.pikpakClient = client
	if result := a.DownloadEpisode(42, 1, "magnet:?xt=urn:btih:example"); result != "Started" {
		t.Fatal(result)
	}
	waitDownload(t, a, "cloud_pending")
	if result := a.ClearPikPakStorage(""); !strings.Contains(result, "有下载任务") {
		t.Fatal(result)
	}
	if _, _, err := a.addOfflineTaskWithContext(a.taskContext(), client, "second", 1, nil); err == nil || !strings.Contains(err.Error(), "有下载任务") {
		t.Fatalf("unsafe automatic clear: %v", err)
	}
	if deletes.Load() != 0 {
		t.Fatal("cloud files deleted while polling")
	}
	complete.Store(true)
	select {
	case <-transferStarted:
	case <-time.After(offlinePollInterval + 3*time.Second):
		t.Fatal("transfer not reached")
	}
	if result := a.ClearPikPakStorage("first"); !strings.Contains(result, "有下载任务") {
		t.Fatal(result)
	}
	if result := a.PauseDownload("42:1"); result != "Success" {
		t.Fatal(result)
	}
	waitDownload(t, a, "paused")
	release, err := a.beginPikPakClear("first", false)
	if err != nil {
		t.Fatalf("lease leaked after pause: %v", err)
	}
	defer release()
	if _, err := a.usePikPakAccount("first"); err == nil {
		t.Fatal("download entered an account being cleared")
	}
	// Clearing another account is independent of this reservation.
	other, err := a.usePikPakAccount("second")
	if err != nil {
		t.Fatal(err)
	}
	other()
}

func TestPauseCancelsInFlightPikPakCreationAndReleasesUsage(t *testing.T) {
	a := libraryApp(t)
	a.FollowLocal(bangumi.Subject{ID: 42, Name: "Test"})
	started := make(chan struct{})
	client := pikpak.NewPikPakClient("first", "pass", "")
	client.Client.SetTransport(pikpakRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	a.pikpakClient = client
	if result := a.DownloadEpisode(42, 1, "magnet:?xt=urn:btih:test"); result != "Started" {
		t.Fatal(result)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("creation not reached")
	}
	if result := a.PauseDownload("42:1"); result != "Success" {
		t.Fatal(result)
	}
	waitDownload(t, a, "paused")
	release, err := a.beginPikPakClear("first", false)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestCloudPollingRequestIsCancellable(t *testing.T) {
	a := libraryApp(t)
	client := pikpak.NewPikPakClient("first", "pass", "")
	started := make(chan struct{})
	client.Client.SetTransport(pikpakRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := a.waitOfflineTask(ctx, client, pikpak.OfflineTask{ID: "cloud"}); done <- err }()
	select {
	case <-started:
	case <-time.After(offlinePollInterval + 2*time.Second):
		t.Fatal("poll not reached")
	}
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("poll did not cancel")
	}
}

func TestQueuedResumeProtectsExistingCloudFiles(t *testing.T) {
	a := libraryApp(t)
	a.FollowLocal(bangumi.Subject{ID: 42, Name: "Test"})
	a.pikpakClient = pikpak.NewPikPakClient("first", "pass", "")
	if _, err := a.GetDownloadTasks(); err != nil {
		t.Fatal(err)
	}
	// Occupy both slots: this resume must retain its account before running.
	a.downloadSlots <- struct{}{}
	a.downloadSlots <- struct{}{}
	task := DownloadTask{ID: "42:1", SubjectID: 42, Episode: 1, Magnet: "magnet:?xt=urn:btih:test", Account: "first", CloudID: "cloud", FileID: "file", State: "paused"}
	if err := a.saveDownloadLocked(task); err != nil {
		t.Fatal(err)
	}
	if result := a.RetryDownload(task.ID); result != "Started" {
		t.Fatal(result)
	}
	if result := a.ClearPikPakStorage("first"); !strings.Contains(result, "有下载任务") {
		t.Fatal("queued resume was not protected", result)
	}
	if result := a.PauseDownload(task.ID); result != "Success" {
		t.Fatal(result)
	}
	waitDownload(t, a, "paused")
	release, err := a.beginPikPakClear("first", false)
	if err != nil {
		t.Fatal("queued lease leaked", err)
	}
	release()
}

func TestAccountUsageTreatsWhitespaceAliasesAsTheSameAccount(t *testing.T) {
	for _, user := range []string{"first", " first "} {
		a := libraryApp(t)
		release, err := a.usePikPakAccount(user)
		if err != nil {
			t.Fatal(err)
		}
		for _, alias := range []string{"first", " first "} {
			clear, err := a.beginPikPakClear(alias, false)
			if err == nil {
				clear()
				t.Errorf("clear of %q bypassed active account %q", alias, user)
			}
		}
		release()
		clear, err := a.beginPikPakClear(" first ", false)
		if err != nil {
			t.Fatal(err)
		}
		if use, err := a.usePikPakAccount("first"); err == nil {
			use()
			t.Error("download bypassed an in-flight clear via a whitespace alias")
		}
		clear()
	}
}

func TestClearStorageNormalizesAccountBeforeCheckingActiveUsage(t *testing.T) {
	a := libraryApp(t)
	a.pikpakClient = pikpak.NewPikPakClient("first", "pass", "")
	release, err := a.usePikPakAccount("first")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if result := a.ClearPikPakStorage(" first "); !strings.Contains(result, "有下载任务") {
		t.Fatalf("account clear missed the active lease: %s", result)
	}
}

func TestTaskClientRecognizesWhitespaceInConfiguredAccount(t *testing.T) {
	a := libraryApp(t)
	a.configMgr.Data.GlobalSettings.PikPakUsers = []string{" first "}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := a.taskClientContext(ctx, DownloadTask{Account: "first"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("configured account rejected before login: %v", err)
	}
}
