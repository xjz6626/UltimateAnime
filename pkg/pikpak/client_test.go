package pikpak

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (f mockTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func jsonResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func TestRequestRejectsAPIErrorOnHTTP200(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(req, 200, `{"error_code":8,"error":"file_space_not_enough"}`), nil
	}))
	_, err := client.request("https://api-drive.mypikpak.com/drive/v1/files", http.MethodGet, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "api error 8") {
		t.Fatalf("expected space error, got %v", err)
	}
}

func TestGetQuotaContextAndStorageFull(t *testing.T) {
	for _, tc := range []struct {
		body         string
		limit, usage int64
		full         bool
	}{
		{`{"quota":{"limit":"100","usage":"100"}}`, 100, 100, true},
		{`{"quota":{"limit":100,"usage":20}}`, 100, 20, false},
	} {
		client := NewPikPakClient("test", "pass", "")
		client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) { return jsonResponse(req, 200, tc.body), nil }))
		limit, usage, err := client.GetQuotaContext(context.Background())
		if err != nil || limit != tc.limit || usage != tc.usage {
			t.Fatalf("quota=(%d,%d), err=%v", limit, usage, err)
		}
		full, err := client.IsStorageFullContext(context.Background())
		if err != nil || full != tc.full {
			t.Fatalf("full=%v, err=%v", full, err)
		}
	}
	client := NewPikPakClient("test", "pass", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(req, 200, `{"quota":{"limit":100}}`), nil
	}))
	if _, _, err := client.GetQuotaContext(context.Background()); err == nil {
		t.Fatal("missing usage was accepted")
	}
}

func TestRequestLimitsAuthenticationRetry(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	driveCalls := 0
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/v1/shield/captcha/init":
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		case "/v1/auth/signin":
			return jsonResponse(req, 200, `{"access_token":"token","refresh_token":"refresh"}`), nil
		default:
			driveCalls++
			return jsonResponse(req, 401, `{"error_code":16,"error":"expired"}`), nil
		}
	}))
	_, err := client.request("https://api-drive.mypikpak.com/drive/v1/files", http.MethodGet, nil, nil)
	if err == nil || driveCalls != 2 {
		t.Fatalf("expected one authentication retry, calls=%d error=%v", driveCalls, err)
	}
}

func TestLoginRejectsMissingAccessToken(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "captcha") {
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		}
		return jsonResponse(req, 200, `{}`), nil
	}))
	if err := client.Login(); err == nil || !strings.Contains(err.Error(), "access_token") {
		t.Fatalf("expected missing token error, got %v", err)
	}
}

func TestOfflineDownloadRejectsEmptyTask(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(req, 200, `{}`), nil
	}))
	task, err := client.OfflineDownload("magnet:?xt=urn:btih:example", "", "")
	if task != nil || err == nil {
		t.Fatalf("expected task creation error, task=%+v error=%v", task, err)
	}
}

func TestDeleteTaskIncludesFileChoice(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	var calls int
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodDelete || req.URL.Path != "/drive/v1/tasks" || req.URL.Query().Get("task_ids") != "task-1" {
			t.Errorf("unexpected task deletion request: %s %s", req.Method, req.URL.Path)
		}
		want := "false"
		if calls == 2 {
			want = "true"
		}
		if got := req.URL.Query().Get("delete_files"); got != want {
			t.Errorf("delete_files = %q, want %q", got, want)
		}
		return jsonResponse(req, 200, `{}`), nil
	}))
	if err := client.DeleteTask("task-1", false); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteTask("task-1", true); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("got %d calls, want 2", calls)
	}
}

func TestDeleteTaskRetriesCaptchaWithPathAction(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	deleteCalls, captchaCalls := 0, 0
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/drive/v1/tasks":
			deleteCalls++
			if req.URL.Query().Get("delete_files") != "false" {
				t.Error("task deletion changed delete_files on retry")
			}
			if deleteCalls == 1 {
				return jsonResponse(req, 200, `{"error_code":9,"error":"captcha_required"}`), nil
			}
			if req.Header.Get("X-Captcha-Token") != "captcha" {
				t.Error("captcha token missing from retry")
			}
			return jsonResponse(req, 200, `{}`), nil
		case "/v1/shield/captcha/init":
			captchaCalls++
			var body struct {
				Action string `json:"action"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Action != "DELETE:/drive/v1/tasks" {
				t.Errorf("captcha action = %q", body.Action)
			}
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
			return jsonResponse(req, 404, `{}`), nil
		}
	}))
	if err := client.DeleteTask("task-1", false); err != nil {
		t.Fatal(err)
	}
	if deleteCalls != 2 || captchaCalls != 1 {
		t.Fatalf("delete calls=%d, captcha calls=%d", deleteCalls, captchaCalls)
	}
}

func TestClearStorageReportsUnremovedFile(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	var deleteCalls, emptyTrashCalls int
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == http.MethodGet && req.URL.Path == "/drive/v1/files":
			if strings.Contains(req.URL.Query().Get("filters"), "phase") {
				t.Error("storage cleanup must include incomplete files")
			}
			return jsonResponse(req, 200, `{"files":[{"id":"file-1","kind":"drive#file"}]}`), nil
		case req.Method == http.MethodPost && req.URL.Path == "/drive/v1/files:batchDelete":
			deleteCalls++
			return jsonResponse(req, 200, `{"error_code":8,"error":"delete_failed"}`), nil
		case req.Method == http.MethodPatch && req.URL.Path == "/drive/v1/files/trash:empty":
			emptyTrashCalls++
			return jsonResponse(req, 200, `{}`), nil
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
			return jsonResponse(req, 404, `{}`), nil
		}
	}))
	if err := client.ClearStorage(); err == nil {
		t.Fatal("expected failure when file remains")
	}
	if deleteCalls != 3 || emptyTrashCalls != 0 {
		t.Fatalf("delete calls=%d, trash empty calls=%d", deleteCalls, emptyTrashCalls)
	}
}

func TestClearStorageEmptiesTrashAfterProtectedFolderContents(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	childDeleted := false
	var emptyTrashCalls int
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == http.MethodGet && req.URL.Path == "/drive/v1/files":
			if req.URL.Query().Get("parent_id") == "system-folder" {
				if childDeleted {
					return jsonResponse(req, 200, `{"files":[]}`), nil
				}
				return jsonResponse(req, 200, `{"files":[{"id":"child-file","kind":"drive#file"}]}`), nil
			}
			return jsonResponse(req, 200, `{"files":[{"id":"system-folder","kind":"drive#folder"}]}`), nil
		case req.Method == http.MethodPost && req.URL.Path == "/drive/v1/files:batchDelete":
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "child-file") {
				childDeleted = true
				return jsonResponse(req, 200, `{}`), nil
			}
			return jsonResponse(req, 200, `{"error_code":8,"error":"protected_folder"}`), nil
		case req.Method == http.MethodPatch && req.URL.Path == "/drive/v1/files/trash:empty":
			emptyTrashCalls++
			return jsonResponse(req, 200, `{}`), nil
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
			return jsonResponse(req, 404, `{}`), nil
		}
	}))
	if err := client.ClearStorage(); err != nil {
		t.Fatal(err)
	}
	if !childDeleted || emptyTrashCalls != 1 {
		t.Fatalf("child deleted=%t, trash empty calls=%d", childDeleted, emptyTrashCalls)
	}
}

func TestDownloadFileConcurrentStopsAfterFailedChunks(t *testing.T) {
	requests := 0
	client := NewPikPakClient("test@example.com", "password", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "captcha") {
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		}
		return jsonResponse(req, 200, `{"web_content_link":"https://cdn.example.test/file"}`), nil
	}))
	path := filepath.Join(t.TempDir(), "episode.mkv")
	rangeTransport := mockTransport(func(req *http.Request) (*http.Response, error) {
		requests++
		return jsonResponse(req, http.StatusServiceUnavailable, `{"error":"unavailable"}`), nil
	})
	err := client.downloadFileConcurrent("file-id", path, 5, 1, nil, downloadOptions{rangeTransport: rangeTransport, retryWait: func(time.Duration) {}})
	if err == nil || requests != 10 {
		t.Fatalf("expected ten attempts and an error, requests=%d error=%v", requests, err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("failed download left a destination file: %v", statErr)
	}
}

func TestDownloadFileConcurrentWritesCompleteFile(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "captcha") {
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		}
		return jsonResponse(req, 200, `{"web_content_link":"https://cdn.example.test/file"}`), nil
	}))
	path := filepath.Join(t.TempDir(), "episode.mkv")
	rangeTransport := mockTransport(func(req *http.Request) (*http.Response, error) {
		if got := req.Header.Get("Range"); got != "bytes=0-4" {
			t.Errorf("range = %q", got)
		}
		return &http.Response{StatusCode: http.StatusPartialContent, Header: http.Header{"Content-Range": {"bytes 0-4/5"}}, Body: io.NopCloser(strings.NewReader("hello")), Request: req}, nil
	})
	if err := client.downloadFileConcurrent("file-id", path, 5, 1, nil, downloadOptions{rangeTransport: rangeTransport}); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != "hello" {
		t.Fatalf("file contents=%q, err=%v", contents, err)
	}
}

func TestDownloadFileConcurrentRefreshesLinkAfterServiceUnavailable(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	linkRequests := 0
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "captcha") {
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		}
		linkRequests++
		token := "old"
		if linkRequests > 1 {
			token = "new"
		}
		return jsonResponse(req, 200, fmt.Sprintf(`{"web_content_link":"https://cdn.example.test/file?token=%s"}`, token)), nil
	}))
	oldRequests, newRequests := 0, 0
	rangeTransport := mockTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("token") == "old" {
			oldRequests++
			return jsonResponse(req, http.StatusServiceUnavailable, "unavailable"), nil
		}
		newRequests++
		return &http.Response{StatusCode: http.StatusPartialContent, Header: http.Header{"Content-Range": {"bytes 0-4/5"}}, Body: io.NopCloser(strings.NewReader("hello")), Request: req}, nil
	})
	path := filepath.Join(t.TempDir(), "episode.mkv")
	err := client.downloadFileConcurrent("file-id", path, 5, 1, nil, downloadOptions{rangeTransport: rangeTransport, retryWait: func(time.Duration) {}})
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != "hello" || oldRequests != 3 || newRequests != 1 || linkRequests != 2 {
		t.Fatalf("contents=%q err=%v old=%d new=%d links=%d", contents, err, oldRequests, newRequests, linkRequests)
	}
}

func TestDownloadFileConcurrentStopsOtherChunksAfterPermanentFailure(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "captcha") {
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		}
		return jsonResponse(req, 200, `{"web_content_link":"https://cdn.example.test/file"}`), nil
	}))
	rangeRequests := 0
	rangeTransport := mockTransport(func(req *http.Request) (*http.Response, error) {
		rangeRequests++
		return jsonResponse(req, http.StatusBadRequest, "bad request"), nil
	})
	path := filepath.Join(t.TempDir(), "episode.mkv")
	err := client.downloadFileConcurrent("file-id", path, 4*1024*1024+1, 1, nil, downloadOptions{rangeTransport: rangeTransport})
	if err == nil || rangeRequests != 1 {
		t.Fatalf("error=%v requests=%d, want one request", err, rangeRequests)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("failed download left a destination file: %v", statErr)
	}
}

func TestServeStreamForwardsRangeWithoutBrowserCredentials(t *testing.T) {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if got := req.Header.Get("Range"); got != "bytes=0-0" {
			t.Errorf("range = %q", got)
		}
		if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Error("browser credentials were forwarded to file host")
		}
		w.Header().Set("Content-Range", "bytes 0-0/5")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("h"))
	}))
	defer cdn.Close()

	client := NewPikPakClient("test@example.com", "password", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1/shield/captcha/init" {
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		}
		return jsonResponse(req, 200, fmt.Sprintf(`{"web_content_link":%q}`, cdn.URL)), nil
	}))
	request := httptest.NewRequest(http.MethodGet, "/stream?id=file-1", nil)
	request.Header.Set("Range", "bytes=0-0")
	request.Header.Set("Authorization", "Bearer browser-secret")
	request.Header.Set("Cookie", "session=browser-secret")
	response := httptest.NewRecorder()
	client.ServeStream(response, request)
	if response.Code != http.StatusPartialContent || response.Body.String() != "h" || response.Header().Get("Content-Range") != "bytes 0-0/5" {
		t.Fatalf("status=%d body=%q content-range=%q", response.Code, response.Body.String(), response.Header().Get("Content-Range"))
	}
}

func TestConcurrentRequestsKeepCaptchaActionLocal(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/v1/shield/captcha/init" {
			var body CaptchaTokenRequest
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				return nil, err
			}
			encoded, _ := json.Marshal(map[string]string{"captcha_token": body.Action})
			return jsonResponse(req, 200, string(encoded)), nil
		}
		token := req.Header.Get("X-Captcha-Token")
		if token == "" {
			return jsonResponse(req, 200, `{"error_code":9,"error":"captcha_required"}`), nil
		}
		if want := GetAction(req.Method, req.URL.String()); token != want {
			t.Errorf("captcha %q used for %q", token, want)
		}
		return jsonResponse(req, 200, `{"files":[],"tasks":[],"web_content_link":"https://example.test/video"}`), nil
	}))
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			var err error
			switch i % 3 {
			case 0:
				_, err = client.FileList("")
			case 1:
				_, err = client.GetDownloadUrl(fmt.Sprint(i))
			case 2:
				_, err = client.OfflineList(true)
			}
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	group.Wait()
}

func TestDownloadCancellationStopsMediaRequest(t *testing.T) {
	client := NewPikPakClient("test", "password", "")
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "captcha") {
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		}
		return jsonResponse(req, 200, `{"web_content_link":"https://media.test/video"}`), nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	output := filepath.Join(t.TempDir(), "video.mkv")
	done := make(chan error, 1)
	go func() {
		done <- client.downloadFileConcurrent("video", output, 5, 1, nil, downloadOptions{context: ctx, rangeTransport: mockTransport(func(req *http.Request) (*http.Response, error) {
			close(started)
			<-req.Context().Done()
			return nil, req.Context().Err()
		})})
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled download succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not stop media transfer")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("partial download published")
	}
}

func TestOfflineListContextCancelledSkipsRequest(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	taskCalls := 0
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/drive/v1/tasks" {
			taskCalls++
		}
		return jsonResponse(req, 200, `{"tasks":[]}`), nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tasks, err := client.OfflineListContext(ctx, true)
	if err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if tasks != nil {
		t.Fatalf("expected nil tasks, got %v", tasks)
	}
	if taskCalls != 0 {
		t.Fatalf("expected no /drive/v1/tasks request, got %d", taskCalls)
	}
}

func TestOfflineListContextPaginationMergesPages(t *testing.T) {
	client := NewPikPakClient("test@example.com", "password", "")
	var tokens []string
	client.Client.SetTransport(mockTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/drive/v1/tasks" {
			return jsonResponse(req, 200, `{"captcha_token":"captcha"}`), nil
		}
		token := req.URL.Query().Get("page_token")
		tokens = append(tokens, token)
		if token == "" {
			return jsonResponse(req, 200, `{"tasks":[{"id":"task-1"}],"next_page_token":"page-2"}`), nil
		}
		return jsonResponse(req, 200, `{"tasks":[{"id":"task-2"}]}`), nil
	}))
	tasks, err := client.OfflineListContext(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 || tasks[0].ID != "task-1" || tasks[1].ID != "task-2" {
		t.Fatalf("unexpected tasks: %+v", tasks)
	}
	if len(tokens) != 2 || tokens[0] != "" || tokens[1] != "page-2" {
		t.Fatalf("unexpected page tokens: %q", tokens)
	}
}
