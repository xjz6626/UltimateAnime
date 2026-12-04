package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestSSEUnsubscribesOnAppShutdown(t *testing.T) {
	a := libraryApp(t)
	a.workCtx, a.workCancel = context.WithCancel(context.Background())
	server := httptest.NewServer(http.HandlerFunc(a.handleWebEvents))
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	a.workCancel()
	done := make(chan error, 1)
	go func() { _, err := io.ReadAll(response.Body); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("SSE survived shutdown")
	}
	a.webEvents.mu.Lock()
	defer a.webEvents.mu.Unlock()
	if len(a.webEvents.clients) != 0 {
		t.Fatal("SSE subscription leaked")
	}
}

type blockedSSEWriter struct {
	headers   http.Header
	started   chan struct{}
	unblock   chan struct{}
	once      sync.Once
	mu        sync.Mutex
	deadlines []time.Time
}

func (w *blockedSSEWriter) Header() http.Header { return w.headers }
func (w *blockedSSEWriter) WriteHeader(int)     {}
func (w *blockedSSEWriter) Flush()              {}
func (w *blockedSSEWriter) Write([]byte) (int, error) {
	close(w.started)
	<-w.unblock
	return 0, io.ErrClosedPipe
}
func (w *blockedSSEWriter) SetWriteDeadline(at time.Time) error {
	w.mu.Lock()
	w.deadlines = append(w.deadlines, at)
	w.mu.Unlock()
	if !at.After(time.Now()) {
		w.once.Do(func() { close(w.unblock) })
	}
	return nil
}

func TestSSEShutdownInterruptsBlockedWrite(t *testing.T) {
	a := libraryApp(t)
	a.workCtx, a.workCancel = context.WithCancel(context.Background())
	defer a.workCancel()
	writer := &blockedSSEWriter{headers: make(http.Header), started: make(chan struct{}), unblock: make(chan struct{})}
	done := make(chan struct{})
	go func() { a.handleWebEvents(writer, httptest.NewRequest("GET", "/api/events", nil)); close(done) }()
	select {
	case <-writer.started:
	case <-time.After(time.Second):
		t.Fatal("write not reached")
	}
	a.workCancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked SSE write leaked")
	}
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if len(writer.deadlines) < 2 || writer.deadlines[0].IsZero() {
		t.Fatal("write deadline missing")
	}
}

func TestWebShutdownTimeoutForceClosesActiveRequests(t *testing.T) {
	started, finished := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(finished) }))
	defer server.Close()
	done := make(chan struct{})
	go func() {
		response, err := http.Get(server.URL)
		if err == nil {
			response.Body.Close()
		}
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request not reached")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	shutdownHTTPServer(ctx, server.Config)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("timed out shutdown left handler alive")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("client connection leaked")
	}
}
