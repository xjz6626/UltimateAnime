package pikpak

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type contextTestKey struct{}

func TestCancellationReachesEveryControlRequest(t *testing.T) {
	for _, name := range []string{"captcha", "signin", "auth recovery", "captcha recovery", "create", "file page", "task page", "file info", "download link", "quota", "clear"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), contextTestKey{}, true))
			defer cancel()
			started := make(chan struct{})
			client := NewPikPakClient("test", "pass", "")
			client.Client.SetTransport(mockTransport(func(r *http.Request) (*http.Response, error) {
				switch name {
				case "signin", "download link":
					if r.URL.Path == "/v1/shield/captcha/init" {
						return jsonResponse(r, 200, `{"captcha_token":"ok"}`), nil
					}
				case "auth recovery":
					if r.URL.Path != "/v1/shield/captcha/init" {
						return jsonResponse(r, 401, `{"error_code":16,"error":"expired"}`), nil
					}
				case "captcha recovery":
					if r.URL.Path != "/v1/shield/captcha/init" {
						return jsonResponse(r, 400, `{"error_code":9,"error":"captcha"}`), nil
					}
				case "file page", "task page":
					if r.URL.Query().Get("page_token") == "" {
						return jsonResponse(r, 200, `{"next_page_token":"next"}`), nil
					}
				}
				if r.Context().Value(contextTestKey{}) != true {
					t.Error("request lost caller context")
				}
				close(started)
				<-r.Context().Done()
				return nil, r.Context().Err()
			}))
			done := make(chan error, 1)
			go func() {
				var err error
				switch name {
				case "captcha", "signin":
					err = client.LoginContext(ctx)
				case "auth recovery", "captcha recovery", "file info":
					_, err = client.GetFileContext(ctx, "file")
				case "create":
					_, err = client.OfflineDownloadContext(ctx, "magnet", "", "")
				case "file page":
					_, err = client.FileListContext(ctx, "")
				case "task page":
					_, err = client.OfflineListContext(ctx, true)
				case "download link":
					_, err = client.GetDownloadUrlContext(ctx, "file")
				case "quota":
					_, err = client.IsStorageFullContext(ctx)
				case "clear":
					err = client.ClearStorageContext(ctx)
				}
				done <- err
			}()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("request not reached")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel error = %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("request ignored cancellation")
			}
		})
	}
}

func TestAuthenticationWaitCanBeCancelled(t *testing.T) {
	client := NewPikPakClient("test", "pass", "")
	if err := client.authMu.LockContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer client.authMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := client.GetFileContext(ctx, "file"); done <- err }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter stuck behind auth lock")
	}
}

func TestClearStorageRecoverySleepIsCancellable(t *testing.T) {
	client := NewPikPakClient("test", "pass", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.Client.SetTransport(mockTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return jsonResponse(r, 200, `{"files":[{"id":"file","kind":"drive#file"}]}`), nil
		}
		cancel()
		return jsonResponse(r, 200, `{}`), nil
	}))
	started := time.Now()
	if err := client.ClearStorageContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatal("recovery sleep blocked cancellation")
	}
}

func TestDownloadURLRefreshUsesTransferContext(t *testing.T) {
	client := NewPikPakClient("test", "pass", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var links atomic.Int32
	refresh := make(chan struct{})
	client.Client.SetTransport(mockTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/shield/captcha/init" {
			return jsonResponse(r, 200, `{"captcha_token":"ok"}`), nil
		}
		if links.Add(1) == 1 {
			return jsonResponse(r, 200, `{"web_content_link":"https://cdn.example/video"}`), nil
		}
		close(refresh)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	done := make(chan error, 1)
	destination := filepath.Join(t.TempDir(), "video.mkv")
	go func() {
		done <- client.downloadFileConcurrent("file", destination, 5, 1, nil, downloadOptions{context: ctx, rangeTransport: mockTransport(func(r *http.Request) (*http.Response, error) { return jsonResponse(r, 403, `denied`), nil })})
	}()
	select {
	case <-refresh:
	case <-time.After(time.Second):
		t.Fatal("refresh not reached")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("refresh did not cancel")
	}
}

func TestStreamTransportIsOwnedAndReused(t *testing.T) {
	client := NewPikPakClient("test", "pass", "")
	first := client.streamHTTPClient().Transport.(*http.Transport)
	if next := client.streamHTTPClient().Transport; next != first {
		t.Fatal("stream pool recreated")
	}
	if first.DialContext == nil || first.TLSHandshakeTimeout <= 0 || first.ResponseHeaderTimeout <= 0 || first.IdleConnTimeout <= 0 {
		t.Fatal("stream transport lacks timeout bounds")
	}
	client.ProxyAddr = "http://127.0.0.1:7890"
	second := client.streamHTTPClient().Transport.(*http.Transport)
	if second == first {
		t.Fatal("proxy change retained stream pool")
	}
	request, _ := http.NewRequest("GET", "https://cdn.example/video", nil)
	proxy, err := second.Proxy(request)
	if err != nil || proxy.String() != client.ProxyAddr {
		t.Fatal("proxy not updated", err)
	}
	if err := client.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestStreamLinkLookupUsesIncomingRequestContext(t *testing.T) {
	client := NewPikPakClient("test", "pass", "")
	started := make(chan struct{})
	client.Client.SetTransport(mockTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		client.ServeStream(httptest.NewRecorder(), httptest.NewRequest("GET", "/stream?id=file", nil).WithContext(ctx))
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("lookup not reached")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stream lookup outlived browser request")
	}
}
