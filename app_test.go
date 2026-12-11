package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"UltimateAnime/pkg/pikpak"
)

func TestClearPikPakStorageRejectsSameAccountWhileRunning(t *testing.T) {
	a := &App{webEvents: newWebEventHub()}
	a.pikpakClient = &pikpak.PikPakClient{Username: "alice"}
	if !a.beginStorageClear("alice") {
		t.Fatal("first claim must succeed")
	}
	for _, name := range []string{"", "alice"} {
		if got := a.ClearPikPakStorage(name); !strings.Contains(got, "正在清空") {
			t.Fatalf("ClearPikPakStorage(%q) = %q, want busy rejection", name, got)
		}
	}
	if !a.beginStorageClear("bob") {
		t.Fatal("another account must not be blocked")
	}
	a.endStorageClear("bob")
	a.endStorageClear("alice")
	if !a.beginStorageClear("alice") {
		t.Fatal("the account must be clearable again after release")
	}
	a.endStorageClear("alice")
}

func TestClearPikPakStorageStopsWithWorkContext(t *testing.T) {
	work, stop := context.WithCancel(context.Background())
	stop()
	a := &App{webEvents: newWebEventHub(), workCtx: work}
	a.pikpakClient = &pikpak.PikPakClient{Username: "alice"}
	if got := a.ClearPikPakStorage(""); !strings.Contains(got, "应用正在退出") {
		t.Fatalf("got %q, want shutdown rejection", got)
	}
	if !a.beginStorageClear("alice") {
		t.Fatal("a rejected request must not leave the account marked")
	}
	a.runStorageClear(nil, "alice") // must return before touching the client
	if !a.beginStorageClear("alice") {
		t.Fatal("runStorageClear must release the mark on exit")
	}
}

func TestLogTimeIncludesDate(t *testing.T) {
	a := &App{webEvents: newWebEventHub()}
	a.Log("INFO", "hello")
	logs := a.GetLogs()
	if len(logs) == 0 {
		t.Fatal("no log recorded")
	}
	if _, err := time.Parse("2006-01-02 15:04:05", logs[len(logs)-1]["time"]); err != nil {
		t.Fatalf("log time %q lacks date: %v", logs[len(logs)-1]["time"], err)
	}
}
