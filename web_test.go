package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"UltimateAnime/pkg/bangumi"
	"UltimateAnime/pkg/config"
)

func TestWebHandlerServesVueAndLimitsRPC(t *testing.T) {
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		t.Fatal(err)
	}
	a := &App{webEvents: newWebEventHub()}
	handler := a.webHandler(dist)

	pageRequest := httptest.NewRequest(http.MethodGet, "/", nil)
	pageRequest.Host = "localhost:54322"
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, pageRequest)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "UltimateAnime") || !strings.Contains(page.Body.String(), "window.__ULTIMATEANIME_WEB__=true") {
		t.Fatalf("Vue page: status %d, body %q", page.Code, page.Body.String())
	}

	call := func(origin, body string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/rpc", strings.NewReader(body))
		request.Host = "127.0.0.1:54322"
		request.Header.Set("Content-Type", "application/json")
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	status := call("http://127.0.0.1:54322", `{"method":"GetPikPakStatus","args":[]}`)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), "未登录") {
		t.Fatalf("status RPC: %d %q", status.Code, status.Body.String())
	}
	blocked := call("http://127.0.0.1:54322", `{"method":"GetAppConfig","args":[]}`)
	if blocked.Code != http.StatusBadRequest {
		t.Fatalf("settings RPC should be blocked: %d", blocked.Code)
	}
	foreign := call("https://attacker.example", `{"method":"GetPikPakStatus","args":[]}`)
	if foreign.Code != http.StatusForbidden {
		t.Fatalf("cross-origin RPC should be blocked: %d", foreign.Code)
	}
	noLogin := call("http://127.0.0.1:54322", `{"method":"DownloadEpisode","args":[42,1,"magnet:?xt=urn:btih:test"]}`)
	if noLogin.Code != http.StatusOK || !strings.Contains(noLogin.Body.String(), "配置未初始化") {
		t.Fatalf("download should reach lazy login path: %d %q", noLogin.Code, noLogin.Body.String())
	}
	forwarded := httptest.NewRequest(http.MethodPost, "/api/rpc", strings.NewReader(`{"method":"GetPikPakStatus","args":[]}`))
	forwarded.Host = "127.0.0.1:54322"
	forwarded.Header.Set("Content-Type", "application/json")
	forwarded.Header.Set("Origin", "https://home.example.ts.net")
	forwarded.Header.Set("X-Forwarded-Host", "home.example.ts.net")
	forwardedResponse := httptest.NewRecorder()
	handler.ServeHTTP(forwardedResponse, forwarded)
	if forwardedResponse.Code != http.StatusForbidden {
		t.Fatalf("forged X-Forwarded-Host must not satisfy the origin check: %d", forwardedResponse.Code)
	}

	imageRequest := httptest.NewRequest(http.MethodGet, "/img?u=https://127.0.0.1/secret", nil)
	imageRequest.Host = "127.0.0.1:54322"
	image := httptest.NewRecorder()
	handler.ServeHTTP(image, imageRequest)
	if image.Code != http.StatusBadRequest {
		t.Fatalf("private image URL should be blocked: %d", image.Code)
	}
}

func TestWebEventHub(t *testing.T) {
	hub := newWebEventHub()
	client, unsubscribe := hub.subscribe()
	hub.publish("download-complete", map[string]int{"subject_id": 42})
	select {
	case event := <-client:
		if !strings.Contains(string(event), `"subject_id":42`) {
			t.Fatalf("unexpected event: %s", event)
		}
	default:
		t.Fatal("event was not delivered")
	}
	unsubscribe()
}

func TestWebHostAllowlist(t *testing.T) {
	extra := []string{"100.101.102.103"}
	for _, test := range []struct {
		host    string
		allowed bool
	}{
		{"127.0.0.1", true},
		{"127.0.0.1:54322", true},
		{"localhost", true},
		{"LocalHost:54322", true},
		{"[::1]", true},
		{"[::1]:54322", true},
		{"100.101.102.103", true},
		{"100.101.102.103:54322", true},
		{"", false},
		{"example.com", false},
		{"attacker.example:54322", false},
		{"localhost.attacker.example", false},
		{"127.0.0.1.nip.io:54322", false},
		{"127.0.0.2:54322", false},
		{"100.101.102.104:54322", false},
		{"::1", false},
		{"[localhost]:54322", false},
		{"[::1%25eth0]:54322", false},
		{"127.0.0.1:", false},
		{"127.0.0.1:abc", false},
	} {
		if got := webHostAllowed(test.host, extra); got != test.allowed {
			t.Errorf("host %q: got %v, want %v", test.host, got, test.allowed)
		}
	}
	if webHostAllowed("100.101.102.103:54322", nil) {
		t.Error("Tailscale IP must be refused when it was not detected")
	}
}

func TestWebHandlerHostCheck(t *testing.T) {
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		t.Fatal(err)
	}
	a := &App{webEvents: newWebEventHub()}
	tailscale := "100.101.102.103"
	handler := a.webHandler(dist, tailscale)
	get := func(host string) int {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Host = host
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	for _, host := range []string{"127.0.0.1:54322", "localhost", "[::1]:54322", tailscale, tailscale + ":54322"} {
		if code := get(host); code != http.StatusOK {
			t.Errorf("legal host %q: status %d", host, code)
		}
	}
	for _, host := range []string{"attacker.example", "rebind.attacker.example:54322", "100.64.0.1:54322"} {
		if code := get(host); code != http.StatusForbidden {
			t.Errorf("illegal host %q: status %d", host, code)
		}
	}
	rpc := func(host, origin string) int {
		request := httptest.NewRequest(http.MethodPost, "/api/rpc", strings.NewReader(`{"method":"GetPikPakStatus","args":[]}`))
		request.Host = host
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", origin)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	if code := rpc(tailscale+":54322", "http://"+tailscale+":54322"); code != http.StatusOK {
		t.Errorf("Tailscale RPC: status %d", code)
	}
	if code := rpc("attacker.example:54322", "http://attacker.example:54322"); code != http.StatusForbidden {
		t.Errorf("rebinding RPC: status %d", code)
	}
}

func TestWebEventHubResyncAfterDrop(t *testing.T) {
	hub := newWebEventHub()
	client, unsubscribe := hub.subscribe()
	defer unsubscribe()
	next := func() []byte {
		t.Helper()
		select {
		case event := <-client:
			return event
		default:
			t.Fatal("expected a queued event")
			return nil
		}
	}
	for i := 0; i < cap(client); i++ {
		hub.publish("fill", i)
	}
	hub.publish("dropped", "lost")
	hub.publish("dropped-again", "lost")
	hub.mu.Lock()
	flagged := hub.clients[client].needsResync
	hub.mu.Unlock()
	if !flagged {
		t.Fatal("slow client should be marked for resync")
	}
	for i := 0; i < cap(client); i++ {
		if event := next(); !strings.Contains(string(event), `"fill"`) {
			t.Fatalf("unexpected queued event: %s", event)
		}
	}
	hub.publish("after", "x")
	if event := next(); !bytes.Equal(event, webResyncMessage) {
		t.Fatalf("resync must precede new events, got %s", event)
	}
	if event := next(); !strings.Contains(string(event), `"after"`) {
		t.Fatalf("unexpected event after resync: %s", event)
	}
	hub.mu.Lock()
	flagged = hub.clients[client].needsResync
	hub.mu.Unlock()
	if flagged || len(client) != 0 {
		t.Fatalf("resync should be sent once: flagged=%v queued=%d", flagged, len(client))
	}
}

func TestWebEventsStreamResyncEvent(t *testing.T) {
	a := &App{webEvents: newWebEventHub()}
	server := httptest.NewServer(webHeaders(http.HandlerFunc(a.handleWebEvents)))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("events status %d", response.StatusCode)
	}
	reader := bufio.NewReader(response.Body)
	readLine := func() string {
		t.Helper()
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read event stream: %v", err)
		}
		return strings.TrimRight(line, "\r\n")
	}
	for readLine() != ": connected" {
	}
	a.webEvents.mu.Lock()
	for _, state := range a.webEvents.clients {
		state.needsResync = true // Simulate an earlier dropped message.
	}
	a.webEvents.mu.Unlock()
	a.webEvents.publish("ping", 1)
	for _, want := range []string{"", "event: resync", "data: {}", "", `data: {"name":"ping","data":1}`} {
		if got := readLine(); got != want {
			t.Fatalf("event stream line: got %q, want %q", got, want)
		}
	}
}

func TestWebRPCExposesAutoSelectModeWithoutFullConfig(t *testing.T) {
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		t.Fatal(err)
	}
	settings := config.NewDefaultConfig()
	settings.TorrentSearcher.AutoSelectMagnet = true
	settings.Danmaku.BilibiliCookie = "SESSDATA=private-cookie"
	a := &App{configMgr: &config.Manager{ConfigPath: filepath.Join(t.TempDir(), "config.json"), Data: settings}}
	handler := a.webHandler(dist)
	call := func(method string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/api/rpc", strings.NewReader(`{"method":"`+method+`","args":[]}`))
		request.Host = "127.0.0.1:54322"
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	mode := call("GetAutoSelectMagnet")
	if mode.Code != http.StatusOK || !strings.Contains(mode.Body.String(), `"result":true`) {
		t.Fatalf("selection mode RPC: %d %q", mode.Code, mode.Body.String())
	}
	if response := call("GetAppConfig"); response.Code != http.StatusBadRequest {
		t.Fatalf("full config should stay unavailable: %d", response.Code)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/rpc", strings.NewReader(`{"method":"CleanPastSeasonVideos","args":[""]}`))
	request.Host = "127.0.0.1:54322"
	request.Header.Set("Content-Type", "application/json")
	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, request)
	if denied.Code != http.StatusBadRequest {
		t.Fatalf("remote cleanup exposed: %d", denied.Code)
	}
	preferences := call("GetDanmakuPreferences")
	if preferences.Code != http.StatusOK || !strings.Contains(preferences.Body.String(), `"auto_select":false`) || strings.Contains(preferences.Body.String(), "private-cookie") {
		t.Fatalf("public danmaku preferences: %d %q", preferences.Code, preferences.Body.String())
	}
	for _, method := range []string{"StartBilibiliLogin", "PollBilibiliLogin", "GetBilibiliLoginStatus", "ClearBilibiliLogin", "PlayLocalEpisode", "RestartLocalEpisode", "GetNextPlayback", "CancelNextPlayback"} {
		if response := call(method); response.Code != http.StatusBadRequest {
			t.Fatalf("login RPC must stay desktop-only: %s", method)
		}
	}
}

func TestWebImageURLAllowlist(t *testing.T) {
	for _, test := range []struct {
		address string
		allowed bool
	}{
		{"https://lain.bgm.tv/pic.jpg", true},
		{"https://bangumi.tv/pic.jpg", true},
		{"http://lain.bgm.tv/pic.jpg", false},
		{"https://bgm.tv:444/pic.jpg", false},
		{"https://bgm.tv.attacker.example/pic.jpg", false},
		{"https://user@bgm.tv/pic.jpg", false},
	} {
		u, err := url.Parse(test.address)
		if err != nil || webImageURLAllowed(u) != test.allowed {
			t.Errorf("allowlist for %s: got %v, parse error %v", test.address, webImageURLAllowed(u), err)
		}
	}
}

func TestWebRPCSearchBangumiValidation(t *testing.T) {
	a := &App{webEvents: newWebEventHub()}
	// Blank keywords return an empty list without touching the Bangumi client (nil here).
	for _, keyword := range []string{"", "   ", " \t "} {
		raw, err := json.Marshal(keyword)
		if err != nil {
			t.Fatal(err)
		}
		result, err := a.webCall("SearchBangumi", []json.RawMessage{raw})
		if err != nil {
			t.Fatalf("keyword %q: %v", keyword, err)
		}
		list, ok := result.([]bangumi.Subject)
		if !ok || list == nil || len(list) != 0 {
			t.Fatalf("keyword %q: want empty non-nil list, got %#v", keyword, result)
		}
	}
	for i, args := range [][]json.RawMessage{
		nil,
		{json.RawMessage(`"a"`), json.RawMessage(`"b"`)},
		{json.RawMessage(`123`)},
	} {
		if _, err := a.webCall("SearchBangumi", args); err == nil {
			t.Fatalf("case %d: expected an argument error", i)
		}
	}
}
