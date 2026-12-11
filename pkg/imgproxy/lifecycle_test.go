package imgproxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStartReturnsBindErrorAndCanRetryAndShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strings.Split(listener.Addr().String(), ":")[1]
	p := New(t.TempDir())
	if err := p.Start(port); err == nil {
		t.Fatal("bind error hidden")
	}
	listener.Close()
	if err := p.Start(port); err != nil {
		t.Fatal(err)
	}
	response, err := http.Get("http://127.0.0.1:" + port + "/img/health")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	connection, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 100*time.Millisecond)
	if err == nil {
		connection.Close()
		t.Fatal("listener leaked after shutdown")
	}
	if err := p.Start(port); err != nil {
		t.Fatal("cannot restart", err)
	}
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestImageTransportReuseAndCloseOnProxyChange(t *testing.T) {
	var connections atomic.Int32
	closed := make(chan struct{}, 8)
	source := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("image")) }))
	source.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	source.Start()
	defer source.Close()
	p := New(t.TempDir())
	defer p.Shutdown(context.Background())
	transport := p.transport
	if transport.DialContext == nil || transport.TLSHandshakeTimeout <= 0 || transport.ResponseHeaderTimeout <= 0 || transport.IdleConnTimeout <= 0 {
		t.Fatal("unbounded transport")
	}
	for _, query := range []string{"?a", "?b"} {
		p.handle(httptest.NewRecorder(), httptest.NewRequest("GET", "/img?u="+url.QueryEscape(source.URL+query), nil))
	}
	if connections.Load() != 1 || p.transport != transport {
		t.Fatal("upstream pool was not reused")
	}
	p.SetProxy(source.URL)
	if p.transport == transport {
		t.Fatal("proxy change reused old pool")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("old idle connection leaked")
	}
}

func TestImageFetchCancelledWithBrowserRequest(t *testing.T) {
	started, finished := make(chan struct{}), make(chan struct{})
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(finished) }))
	defer source.Close()
	p := New(t.TempDir())
	defer p.Shutdown(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		p.handle(httptest.NewRecorder(), httptest.NewRequest("GET", "/img?u="+url.QueryEscape(source.URL), nil).WithContext(ctx))
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("fetch did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler leaked")
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("upstream request leaked")
	}
	files, _ := os.ReadDir(p.cacheDir)
	if len(files) != 0 {
		t.Fatal("cancelled response cached")
	}
}

func TestImageCacheReadersSeeOnlyCompleteBodies(t *testing.T) {
	body := strings.Repeat("image-data", 100000)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) }))
	defer source.Close()
	p := New(t.TempDir())
	defer p.Shutdown(context.Background())
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			response := httptest.NewRecorder()
			p.handle(response, httptest.NewRequest("GET", "/img?u="+url.QueryEscape(source.URL), nil))
			if response.Body.String() != body {
				t.Error("partial image returned")
			}
		}()
	}
	group.Wait()
	files, err := os.ReadDir(p.cacheDir)
	if err != nil || len(files) != 1 {
		t.Fatalf("cache files: %v %v", files, err)
	}
	data, err := os.ReadFile(filepath.Join(p.cacheDir, files[0].Name()))
	if err != nil || string(data) != body {
		t.Fatal("partial cache file", err)
	}
}
