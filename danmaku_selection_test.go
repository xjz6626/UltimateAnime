package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClaimManualDanmakuSingleFlightAndRelease(t *testing.T) {
	a := &App{}
	key := downloadKey(42, 2)
	var started atomic.Int32
	var wg sync.WaitGroup
	cancels := make(chan context.CancelFunc, 16)
	tokens := make(chan uint64, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, cancel, token, ok := a.claimManualDanmaku(key); ok {
				started.Add(1)
				cancels <- cancel
				tokens <- token
			}
		}()
	}
	wg.Wait()
	if got := started.Load(); got != 1 {
		t.Fatalf("concurrent refreshes started %d jobs, want 1", got)
	}
	cancel, token := <-cancels, <-tokens
	defer cancel()
	if _, otherCancel, otherToken, ok := a.claimManualDanmaku(downloadKey(42, 3)); !ok {
		t.Fatal("another episode must not be blocked")
	} else {
		otherCancel()
		a.releaseTaskDanmaku(downloadKey(42, 3), otherToken)
	}
	a.releaseTaskDanmaku(key, token+100)
	if a.downloadDanmaku[key] == nil {
		t.Fatal("a stale token must not remove the running job")
	}
	a.releaseTaskDanmaku(key, token)
	if a.downloadDanmaku[key] != nil || a.downloadDanmakuTokens[key] != 0 {
		t.Fatal("the owning job must clear its entry on exit")
	}
	_, again, _, ok := a.claimManualDanmaku(key)
	if !ok {
		t.Fatal("a new refresh must start after the previous one finished")
	}
	again()
}

func TestClaimManualDanmakuStopsWithWorkContext(t *testing.T) {
	work, stop := context.WithCancel(context.Background())
	a := &App{workCtx: work}
	ctx, cancel, _, ok := a.claimManualDanmaku(downloadKey(1, 1))
	if !ok {
		t.Fatal("claim failed")
	}
	defer cancel()
	stop()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("manual refresh must be cancelled when the app shuts down")
	}
}
