package main

import (
	"context"
	"net/http"
	"time"
)

func (a *App) shutdown(_ context.Context) {
	if a.workCancel != nil {
		a.workCancel()
	}
	var pending []<-chan struct{}
	a.playerMu.Lock()
	a.cancelNextLocked()
	for _, session := range a.playerSessions {
		session.cancel()
		pending = append(pending, session.done)
	}
	a.playerMu.Unlock()
	a.downloadMu.Lock()
	for _, run := range a.downloadRuns {
		run.cancel()
		pending = append(pending, run.done)
	}
	for _, cancel := range a.downloadDanmaku {
		cancel()
	}
	a.downloadMu.Unlock()
	// All proxy resources are closed even when a worker exceeds its grace period.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		a.webMu.Lock()
		servers := append([]*http.Server(nil), a.webServers...)
		a.webMu.Unlock()
		for _, server := range servers {
			shutdownHTTPServer(ctx, server)
		}
		if a.imgProxy != nil {
			_ = a.imgProxy.Shutdown(ctx)
		}
		if client := a.currentPikPakClient(); client != nil {
			_ = client.Shutdown(ctx)
		}
	}()
	// Allow IPC readers to flush and download workers to persist checkpoints.
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for _, done := range pending {
		select {
		case <-done:
		case <-deadline.C:
			return
		}
	}
}
