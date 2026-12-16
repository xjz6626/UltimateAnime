package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"UltimateAnime/pkg/config"
	"UltimateAnime/pkg/pikpak"
)

func offlineUsageApp(t *testing.T) *App {
	t.Helper()
	m := config.NewManager()
	m.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	return &App{configMgr: m}
}

func TestOfflineUsageAccumulatesAndResetsAtMidnight(t *testing.T) {
	a := offlineUsageApp(t)
	now := time.Date(2026, 12, 13, 23, 59, 0, 0, time.Local)
	offlineUsageNow = func() time.Time { return now }
	t.Cleanup(func() { offlineUsageNow = time.Now })
	a.recordOfflineSubmit("account")
	a.recordOfflineSubmit("account")
	if got := a.offlineUsageToday("account"); got != 2 {
		t.Fatalf("count=%d", got)
	}
	now = now.Add(2 * time.Minute)
	if got := a.offlineUsageToday("account"); got != 0 {
		t.Fatalf("next-day count=%d", got)
	}
	a.recordOfflineSubmit("account")
	if got := a.offlineUsageToday("account"); got != 1 {
		t.Fatalf("reset count=%d", got)
	}
}

func TestOfflineRemainingBlockedAndDisabledAccounts(t *testing.T) {
	a := offlineUsageApp(t)
	a.markAccountBlocked("blocked", "quota")
	if got := a.offlineRemaining("blocked"); got != 0 {
		t.Fatalf("blocked remaining=%d", got)
	}
	disabled := true
	if err := a.configMgr.SetAccountState("disabled", &disabled, ""); err != nil {
		t.Fatal(err)
	}
	if got := a.offlineRemaining("disabled"); got != 0 {
		t.Fatalf("disabled remaining=%d", got)
	}
}

func TestOfflineUsageCorruptFileIsToleratedAndReplaced(t *testing.T) {
	a := offlineUsageApp(t)
	path := filepath.Join(a.dataDir(), "pikpak_offline_usage.json")
	if err := os.WriteFile(path, []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := a.offlineUsageToday("account"); got != 0 {
		t.Fatalf("count=%d", got)
	}
	a.recordOfflineSubmit("account")
	if got := a.offlineUsageToday("account"); got != 1 {
		t.Fatalf("count after recovery=%d", got)
	}
}

func TestOfflineUsageWithoutConfigStaysInMemory(t *testing.T) {
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	a := &App{}
	a.recordOfflineSubmit("memory-account")
	if got := a.offlineUsageToday("memory-account"); got != 1 {
		t.Fatalf("count=%d", got)
	}
	if _, err := os.Stat(filepath.Join(cwd, "pikpak_offline_usage.json")); !os.IsNotExist(err) {
		t.Fatalf("usage file unexpectedly exists: %v", err)
	}
}

func TestCreateOfflineTaskRecordsSuccessfulSubmit(t *testing.T) {
	a := offlineUsageApp(t)
	client := pikpak.NewPikPakClient("account", "password", "")
	client.Client.SetTransport(pikpakRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return pikpakJSONResponse(req, 200, `{"task":{"id":"task-1"}}`), nil
	}))
	task, _, err := a.addOfflineTaskWithRecovery(client, "magnet:?xt=urn:btih:example", 1, nil)
	if err != nil || task == nil {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	if got := a.offlineUsageToday(client.Username); got != 1 {
		t.Fatalf("successful submit count=%d", got)
	}
}
