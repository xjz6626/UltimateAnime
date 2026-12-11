package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"UltimateAnime/pkg/bangumi"
)

func assertReturnsPromptly(t *testing.T, call func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { call(); close(done) }()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("unrelated request serialized behind network I/O")
	}
}

// A stalled CONNECT simulates a slow remote without depending on public hosts.
func stalledProxy(t *testing.T) (*httptest.Server, <-chan struct{}, func(), *atomic.Int32) {
	t.Helper()
	started, release := make(chan struct{}, 8), make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		started <- struct{}{}
		<-release
		http.Error(w, "offline", http.StatusBadGateway)
	}))
	var closed atomic.Bool
	unblock := func() {
		if closed.CompareAndSwap(false, true) {
			close(release)
		}
	}
	t.Cleanup(func() { unblock(); server.Close() })
	return server, started, unblock, &calls
}

func TestProgressNetworkDoesNotHoldGlobalLockOrBlockOtherSubjects(t *testing.T) {
	a := libraryApp(t)
	proxy, started, release, calls := stalledProxy(t)
	a.configMgr.Data.GlobalSettings.Proxy = proxy.URL
	now := time.Now()
	if err := a.saveJSONCache(filepath.Join(a.getCacheDir(), "airing_mappings.json"), airingMappingCache{FetchedAt: now, Entries: map[int]int{42: 142}}); err != nil {
		t.Fatal(err)
	}
	if err := a.saveJSONCache(filepath.Join(a.getCacheDir(), "episode_progress_7.json"), episodeProgressCache{FetchedAt: now, Progress: episodeAiringProgress{Available: true, AiredEpisode: 9}}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { a.subjectEpisodeProgress(42, now); close(done) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("remote lookup not reached")
	}
	if !a.progressMu.TryLock() {
		t.Fatal("progressMu held during I/O")
	}
	a.progressMu.Unlock()
	assertReturnsPromptly(t, func() {
		if got := a.subjectEpisodeProgress(7, now); got.AiredEpisode != 9 {
			t.Errorf("cached subject: %+v", got)
		}
	})
	assertReturnsPromptly(t, func() { a.subjectEpisodeProgress(42, now) })
	if calls.Load() != 1 {
		t.Fatal("duplicate progress refresh")
	}
	release()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("refresh not finished")
	}
}

func TestAiringRefreshServesSnapshotWithoutHoldingGlobalLock(t *testing.T) {
	a := libraryApp(t)
	a.FollowLocal(bangumi.Subject{ID: 42, Name: "Test"})
	proxy, started, release, calls := stalledProxy(t)
	a.configMgr.Data.GlobalSettings.Proxy = proxy.URL
	now := time.Now()
	a.saveJSONCache(filepath.Join(a.getCacheDir(), "airing_mappings.json"), airingMappingCache{FetchedAt: now, Entries: map[int]int{42: 142}})
	a.saveJSONCache(filepath.Join(a.getCacheDir(), "followed_airings.json"), followedAiringCache{WeeklyCheckedAt: now.Add(-2 * time.Hour), DailyDate: now.Format("2006-01-02"), Entries: map[int]followedAiring{42: {AniListID: 142, ReleaseStatus: "RELEASING"}}})
	done := make(chan struct{})
	go func() { a.GetFollowAirings(); close(done) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("remote lookup not reached")
	}
	if !a.airingMu.TryLock() {
		t.Fatal("airingMu held during I/O")
	}
	a.airingMu.Unlock()
	assertReturnsPromptly(t, func() {
		if got := a.GetFollowAirings(); got[42].AniListID != 142 {
			t.Error("stale snapshot discarded")
		}
	})
	if calls.Load() != 1 {
		t.Fatal("duplicate airing refresh")
	}
	release()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("refresh not finished")
	}
}

func TestCalendarRefreshServesStaleCacheWithoutHoldingGlobalLock(t *testing.T) {
	a := libraryApp(t)
	a.workCtx, a.workCancel = context.WithCancel(context.Background())
	defer a.workCancel()
	proxy, started, release, calls := stalledProxy(t)
	a.bangumiClient = bangumi.NewClient("", proxy.URL)
	a.saveJSONCache(filepath.Join(a.getCacheDir(), "bangumi_calendar.json"), bangumiCacheEntry[[]bangumi.CalendarItem]{FetchedAt: time.Now().AddDate(0, 0, -1), Data: []bangumi.CalendarItem{{Items: []bangumi.Subject{{ID: 42}}}}})
	done := make(chan struct{})
	go func() { a.GetBangumiCalendar(); close(done) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("calendar remote not reached")
	}
	if !a.calendarMu.TryLock() {
		t.Fatal("calendarMu held during I/O")
	}
	a.calendarMu.Unlock()
	assertReturnsPromptly(t, func() {
		got, err := a.GetBangumiCalendar()
		if err != nil || len(got) != 1 || got[0].Items[0].ID != 42 {
			t.Error("stale calendar lost", err)
		}
	})
	if calls.Load() != 1 {
		t.Fatal("duplicate calendar refresh")
	}
	a.workCancel()
	release()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("refresh not finished")
	}
}

func TestMappingRefreshReusesStaleEntriesWithoutHoldingLock(t *testing.T) {
	a := libraryApp(t)
	now := time.Now()
	a.saveJSONCache(filepath.Join(a.getCacheDir(), "airing_mappings.json"), airingMappingCache{FetchedAt: now.Add(-31 * 24 * time.Hour), Entries: map[int]int{42: 142}})
	started, release := make(chan struct{}), make(chan struct{})
	var released atomic.Bool
	unblock := func() {
		if released.CompareAndSwap(false, true) {
			close(release)
		}
	}
	defer unblock()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Write([]byte(`{"items":[{"sites":[{"site":"bangumi","id":"42"},{"site":"aniList","id":"242"}]}]}`))
	}))
	t.Cleanup(server.Close)
	source := airingSource{client: server.Client(), mappingURL: server.URL}
	done := make(chan struct{})
	go func() {
		a.cachedAiringMappings(context.Background(), source, []FollowedItem{{SubjectID: 42}}, now)
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("mapping refresh not reached")
	}
	if !a.mappingMu.TryLock() {
		t.Fatal("mappingMu held during I/O")
	}
	a.mappingMu.Unlock()
	assertReturnsPromptly(t, func() {
		got, err := a.cachedAiringMappings(context.Background(), source, []FollowedItem{{SubjectID: 42}}, now)
		if err != nil || got[42] != 142 {
			t.Error("stale mapping unavailable", err)
		}
	})
	unblock()
	<-done
	got, err := a.cachedAiringMappings(context.Background(), source, []FollowedItem{{SubjectID: 42}}, now)
	if err != nil || got[42] != 242 {
		t.Fatal("refreshed mapping not published", err)
	}
}

func TestMappingRefreshWaitsForMissingSubject(t *testing.T) {
	a := libraryApp(t)
	now := time.Now()
	if err := a.saveJSONCache(filepath.Join(a.getCacheDir(), "airing_mappings.json"), airingMappingCache{FetchedAt: now.Add(-31 * 24 * time.Hour), Entries: map[int]int{42: 142}}); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = w.Write([]byte(`{"items":[{"sites":[{"site":"bangumi","id":"7"},{"site":"aniList","id":"107"}]}]}`))
	}))
	t.Cleanup(func() { unblock(); server.Close() })
	source := airingSource{client: server.Client(), mappingURL: server.URL}
	refreshDone := make(chan struct{})
	go func() {
		defer close(refreshDone)
		_, _ = a.cachedAiringMappings(context.Background(), source, []FollowedItem{{SubjectID: 42}}, now)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("mapping refresh not reached")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := a.cachedAiringMappings(ctx, source, []FollowedItem{{SubjectID: 7}}, now)
		result <- err
	}()
	// An absent mapping in a stale cache is not an authoritative negative result.
	// The waiter must remain cancellable while the shared refresh is stalled.
	select {
	case err := <-result:
		cancel()
		t.Fatalf("missing mapping returned before refresh completed: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("wait error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("mapping waiter ignored cancellation")
	}
	unblock()
	<-refreshDone
	got, err := a.cachedAiringMappings(context.Background(), source, []FollowedItem{{SubjectID: 7}}, now)
	if err != nil || got[7] != 107 {
		t.Fatalf("refreshed mapping: %v %v", got, err)
	}
}
