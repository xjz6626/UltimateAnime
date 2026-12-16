package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"UltimateAnime/pkg/bangumi"
)

const webPort = "54322"

// webResyncMessage is queued in place of dropped events; the SSE handler turns
// it into "event: resync" so the browser reloads state it may have missed.
// JSON-encoded events never start with a NUL byte, so it cannot collide.
var webResyncMessage = []byte("\x00resync")

type webEventClient struct {
	needsResync bool
}

type webEventHub struct {
	mu      sync.Mutex
	clients map[chan []byte]*webEventClient
}

func newWebEventHub() *webEventHub {
	return &webEventHub{clients: make(map[chan []byte]*webEventClient)}
}

func (h *webEventHub) publish(name string, data any) {
	if h == nil {
		return
	}
	message, err := json.Marshal(struct {
		Name string `json:"name"`
		Data any    `json:"data"`
	}{name, data})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for client, state := range h.clients {
		if state.needsResync {
			select {
			case client <- webResyncMessage:
				state.needsResync = false
			default: // Still full; the pending resync also covers this message.
				continue
			}
		}
		select {
		case client <- message:
		default: // A slow browser must not block downloads or logging.
			state.needsResync = true
		}
	}
}

func (h *webEventHub) subscribe() (chan []byte, func()) {
	client := make(chan []byte, 32)
	h.mu.Lock()
	h.clients[client] = &webEventClient{}
	h.mu.Unlock()
	return client, func() {
		h.mu.Lock()
		delete(h.clients, client)
		h.mu.Unlock()
	}
}

func (a *App) startWebServer(ctx context.Context) {
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Printf("remote web assets unavailable: %v", err)
		return
	}
	// Detect Tailscale first so its address can be added to the Host allowlist.
	address, tailscaleErr := tailscaleIPv4()
	var extraHosts []string
	if tailscaleErr == nil {
		extraHosts = append(extraHosts, address)
	}
	handler := a.webHandler(dist, extraHosts...)
	a.listenWeb(ctx, handler, "127.0.0.1")
	if tailscaleErr == nil {
		a.listenWeb(ctx, handler, address)
	} else {
		log.Printf("Tailscale web listener unavailable: %v", tailscaleErr)
	}
}

func (a *App) listenWeb(ctx context.Context, handler http.Handler, host string) {
	address := net.JoinHostPort(host, webPort)
	listener, err := net.Listen("tcp", address)
	if err != nil {
		log.Printf("remote web server unavailable at %s: %v", address, err)
		return
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	a.webMu.Lock()
	a.webServers = append(a.webServers, server)
	a.webMu.Unlock()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		shutdownHTTPServer(shutdownCtx, server)
	}()
	go func() {
		log.Printf("remote web interface ready at http://%s", address)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("remote web server stopped: %v", err)
		}
	}()
}

func tailscaleIPv4() (string, error) {
	tailnetRange := netip.MustParsePrefix("100.64.0.0/10")
	check := func(candidate string) (string, bool) {
		address, err := netip.ParseAddr(candidate)
		if err != nil || !address.Is4() || !tailnetRange.Contains(address) {
			return "", false
		}
		return address.String(), true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "tailscale", "ip", "-4").Output(); err == nil {
		for _, candidate := range strings.Fields(string(output)) {
			if address, ok := check(candidate); ok {
				return address, nil
			}
		}
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	for _, iface := range interfaces {
		if !strings.Contains(strings.ToLower(iface.Name), "tailscale") {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, candidate := range addresses {
			if ipNet, ok := candidate.(*net.IPNet); ok {
				if address, valid := check(ipNet.IP.String()); valid {
					return address, nil
				}
			}
		}
	}
	return "", errors.New("Tailscale IPv4 address not found; connect Tailscale and restart the app")
}

func (a *App) webHandler(dist fs.FS, extraHosts ...string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/rpc", a.handleWebRPC)
	mux.HandleFunc("/api/events", a.handleWebEvents)
	mux.HandleFunc("/img", a.handleWebImage)
	static := http.FileServer(http.FS(dist))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			static.ServeHTTP(w, r)
			return
		}
		index, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			http.Error(w, "web interface unavailable", http.StatusInternalServerError)
			return
		}
		index = []byte(strings.Replace(string(index), "<head>", "<head><script>window.__ULTIMATEANIME_WEB__=true</script>", 1))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(index)
	})
	return webHeaders(mux, extraHosts...)
}

func webHeaders(next http.Handler, extraHosts ...string) http.Handler {
	allowedHosts := append([]string(nil), extraHosts...)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !webHostAllowed(r.Host, allowedHosts) {
			// Unknown Host headers are refused to defeat DNS rebinding.
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// webHostAllowed accepts loopback hosts and the detected Tailscale IPs, with or
// without a port. Any other name, including rebinding domains, is refused.
func webHostAllowed(host string, extraHosts []string) bool {
	name := host
	bracketed := strings.HasPrefix(host, "[")
	if h, port, err := net.SplitHostPort(host); err == nil {
		if port == "" || strings.Trim(port, "0123456789") != "" {
			return false
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return false
		}
		name = h
	} else if bracketed && strings.HasSuffix(host, "]") {
		name = host[1 : len(host)-1]
	} else if strings.ContainsAny(host, ":[]") {
		return false
	}
	if name == "" {
		return false
	}
	if strings.EqualFold(name, "localhost") {
		return !bracketed
	}
	addr, err := netip.ParseAddr(name)
	if err != nil || addr.Zone() != "" || addr.Is6() != bracketed {
		return false
	}
	if addr == netip.AddrFrom4([4]byte{127, 0, 0, 1}) || addr == netip.IPv6Loopback() {
		return true
	}
	for _, extra := range extraHosts {
		if allowed, err := netip.ParseAddr(extra); err == nil && allowed == addr {
			return true
		}
	}
	return false
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // Non-browser clients can access the loopback service.
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	// Only the allowlisted Host header counts; X-Forwarded-Host is client-controlled.
	return u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

type webRPCRequest struct {
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args"`
}

func webArgs(args []json.RawMessage, values ...any) error {
	if len(args) != len(values) {
		return fmt.Errorf("expected %d arguments", len(values))
	}
	for i, value := range values {
		if err := json.Unmarshal(args[i], value); err != nil {
			return fmt.Errorf("argument %d: %w", i+1, err)
		}
	}
	return nil
}

func (a *App) handleWebRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request denied", http.StatusForbidden)
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "JSON required", http.StatusUnsupportedMediaType)
		return
	}
	var request webRPCRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		http.Error(w, "one JSON object required", http.StatusBadRequest)
		return
	}
	result, err := a.webCallContext(r.Context(), request.Method, request.Args)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Result any `json:"result"`
	}{result})
}

// Only actions needed for remote discovery and downloading are exposed.
func (a *App) webCall(method string, args []json.RawMessage) (any, error) {
	return a.webCallContext(context.Background(), method, args)
}

func (a *App) webCallContext(ctx context.Context, method string, args []json.RawMessage) (any, error) {
	switch method {
	case "GetPikPakStatus":
		if err := webArgs(args); err != nil {
			return nil, err
		}
		return a.GetPikPakStatus(), nil
	case "GetAutoSelectMagnet":
		if err := webArgs(args); err != nil {
			return nil, err
		}
		return a.GetAutoSelectMagnet(), nil
	case "GetBangumiCalendar":
		if err := webArgs(args); err != nil {
			return nil, err
		}
		return a.GetBangumiCalendar()
	case "GetLocalFollows", "GetLocalFollowsChecked":
		if err := webArgs(args); err != nil {
			return nil, err
		}
		return a.GetLocalFollowsChecked()
	case "GetFollowAirings":
		if err := webArgs(args); err != nil {
			return nil, err
		}
		return a.GetFollowAirings(), nil
	case "GetLogs":
		if err := webArgs(args); err != nil {
			return nil, err
		}
		return a.GetLogs(), nil
	case "GetAnimeDetail":
		var id int
		if err := webArgs(args, &id); err != nil {
			return nil, err
		}
		return a.GetAnimeDetail(id)
	case "SearchBangumi":
		var keyword string
		if err := webArgs(args, &keyword); err != nil {
			return nil, err
		}
		return a.SearchBangumi(keyword)
	case "FollowLocal":
		var item bangumi.Subject
		if err := webArgs(args, &item); err != nil {
			return nil, err
		}
		return a.FollowLocal(item), nil
	case "UnfollowLocal":
		var id int
		if err := webArgs(args, &id); err != nil {
			return nil, err
		}
		return a.UnfollowLocal(id), nil
	case "ToggleEpisodeWatched":
		var id int
		var episode float64
		if err := webArgs(args, &id, &episode); err != nil {
			return nil, err
		}
		return a.ToggleEpisodeWatched(id, episode), nil
	case "SearchEpisodeMagnet":
		var id int
		var episode float64
		if err := webArgs(args, &id, &episode); err != nil {
			return nil, err
		}
		return a.SearchEpisodeMagnet(id, episode), nil
	case "SearchEpisodeMagnetList":
		var id int
		var episode float64
		var keywords string
		if err := webArgs(args, &id, &episode, &keywords); err != nil {
			return nil, err
		}
		return a.SearchEpisodeMagnetList(id, episode, keywords)
	case "SearchEpisodeMagnetListStream":
		var id int
		var episode float64
		var keywords, requestID string
		if err := webArgs(args, &id, &episode, &keywords, &requestID); err != nil {
			return nil, err
		}
		return a.searchEpisodeMagnetListStream(ctx, id, episode, keywords, requestID)
	case "PrepareSeasonDownload":
		var id int
		var episodes []float64
		if err := webArgs(args, &id, &episodes); err != nil {
			return nil, err
		}
		return a.PrepareSeasonDownload(id, episodes)
	case "StartSeasonDownload":
		var id int
		var episodes []float64
		if err := webArgs(args, &id, &episodes); err != nil {
			return nil, err
		}
		return a.StartSeasonDownload(id, episodes), nil
	case "CancelEpisodeMagnetSearch":
		var requestID string
		if err := webArgs(args, &requestID); err != nil {
			return nil, err
		}
		a.CancelEpisodeMagnetSearch(requestID)
		return nil, nil
	case "SaveEpisodeMagnet":
		var id int
		var episode float64
		var magnet string
		if err := webArgs(args, &id, &episode, &magnet); err != nil {
			return nil, err
		}
		return a.SaveEpisodeMagnet(id, episode, magnet), nil
	case "GetDownloadTasks":
		if err := webArgs(args); err != nil {
			return nil, err
		}
		return a.GetDownloadTasks()
	case "RetryDownload", "PauseDownload", "CancelDownload":
		var id string
		if err := webArgs(args, &id); err != nil {
			return nil, err
		}
		switch method {
		case "PauseDownload":
			return a.PauseDownload(id), nil
		case "CancelDownload":
			return a.CancelDownload(id), nil
		default:
			return a.RetryDownload(id), nil
		}
	case "GetContinueWatching":
		if err := webArgs(args); err != nil {
			return nil, err
		}
		return a.GetContinueWatching()
	case "HideContinueWatching":
		var id int
		var episode float64
		if err := webArgs(args, &id, &episode); err != nil {
			return nil, err
		}
		return a.HideContinueWatching(id, episode), nil
	case "DownloadEpisode":
		var id int
		var episode float64
		var magnet string
		if err := webArgs(args, &id, &episode, &magnet); err != nil {
			return nil, err
		}
		return a.DownloadEpisode(id, episode, magnet), nil
	case "GetDanmakuPreferences":
		if err := webArgs(args); err != nil {
			return nil, err
		}
		return a.GetDanmakuPreferences(), nil
	case "GetEpisodeDanmakuSource":
		var id int
		var episode float64
		if err := webArgs(args, &id, &episode); err != nil {
			return nil, err
		}
		return a.GetEpisodeDanmakuSource(id, episode)
	case "SearchBilibiliDanmaku":
		var keyword, kind string
		var page int
		if err := webArgs(args, &keyword, &kind, &page); err != nil {
			return nil, err
		}
		return a.SearchBilibiliDanmaku(keyword, kind, page)
	case "GetBilibiliDanmakuParts":
		var kind, id string
		if err := webArgs(args, &kind, &id); err != nil {
			return nil, err
		}
		return a.GetBilibiliDanmakuParts(kind, id)
	case "SaveEpisodeDanmakuSource":
		var id int
		var episode float64
		var choice DanmakuChoice
		if err := webArgs(args, &id, &episode, &choice); err != nil {
			return nil, err
		}
		return a.SaveEpisodeDanmakuSource(id, episode, choice), nil
	case "RefreshEpisodeDanmaku":
		var id int
		var episode float64
		if err := webArgs(args, &id, &episode); err != nil {
			return nil, err
		}
		return a.RefreshEpisodeDanmaku(id, episode), nil
	default:
		return nil, fmt.Errorf("method %q is unavailable on the web", method)
	}
}

func (a *App) handleWebEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET required", http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request denied", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	_, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	client, unsubscribe := a.webEvents.subscribe()
	defer unsubscribe()
	controller := http.NewResponseController(w)
	appCtx := a.taskContext()
	var deadlineMu sync.Mutex
	write := func(message string) bool {
		// Serialize deadline changes with cancellation, without holding the mutex
		// during writes. A shutdown cannot be overwritten by a new future deadline.
		deadlineMu.Lock()
		if appCtx.Err() != nil || r.Context().Err() != nil {
			deadlineMu.Unlock()
			return false
		}
		err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
		deadlineMu.Unlock()
		if err != nil && !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		if _, err := io.WriteString(w, message); err != nil {
			return false
		}
		return controller.Flush() == nil
	}
	callbackDone := make(chan struct{})
	stop := context.AfterFunc(appCtx, func() {
		defer close(callbackDone)
		deadlineMu.Lock()
		defer deadlineMu.Unlock()
		_ = controller.SetWriteDeadline(time.Now())
	})
	defer func() {
		if !stop() {
			<-callbackDone
		}
		_ = controller.SetWriteDeadline(time.Time{})
	}()
	if !write(": connected\n\n") {
		return
	}
	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case message := <-client:
			event := "event: resync\ndata: {}\n\n"
			if !bytes.Equal(message, webResyncMessage) {
				event = fmt.Sprintf("data: %s\n\n", message)
			}
			if !write(event) {
				return
			}
		case <-keepalive.C:
			if !write(": keepalive\n\n") {
				return
			}
		case <-r.Context().Done():
			return
		case <-appCtx.Done():
			return
		}
	}
}

func (a *App) handleWebImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET required", http.StatusMethodNotAllowed)
		return
	}
	u, err := url.Parse(r.URL.Query().Get("u"))
	if err != nil || !webImageURLAllowed(u) {
		http.Error(w, "unsupported image URL", http.StatusBadRequest)
		return
	}
	if a.imgProxy == nil {
		http.Error(w, "image proxy unavailable", http.StatusServiceUnavailable)
		return
	}
	a.imgProxy.ServeImage(w, r, webImageURLAllowed)
}

func webImageURLAllowed(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "bgm.tv" || strings.HasSuffix(host, ".bgm.tv") || host == "bangumi.tv" || strings.HasSuffix(host, ".bangumi.tv")
}

// Shutdown does not close active connections on timeout; always force the
// remaining handlers to release their upstream sockets in that case.
func shutdownHTTPServer(ctx context.Context, server *http.Server) {
	if err := server.Shutdown(ctx); err != nil {
		_ = server.Close()
	}
}
