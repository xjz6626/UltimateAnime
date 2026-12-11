package imgproxy

import (
	"UltimateAnime/pkg/netutil"
	"UltimateAnime/pkg/storage"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Proxy 图片代理服务，独立于 PikPak，应用启动时就跑
type Proxy struct {
	cacheDir  string
	proxyAddr string
	mux       *http.ServeMux
	mu        sync.RWMutex
	server    *http.Server
	transport *http.Transport
}

// New 创建一个图片代理
func New(cacheDir string) *Proxy {
	_ = os.MkdirAll(cacheDir, 0755)
	p := &Proxy{
		cacheDir:  cacheDir,
		mux:       http.NewServeMux(),
		transport: netutil.NewTransport(""),
	}
	p.mux.HandleFunc("/img", p.handle)
	p.mux.HandleFunc("/img/health", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	return p
}

// Mux 返回内部 ServeMux，允许其他服务（如 PikPak 流式代理）注册路径
func (p *Proxy) Mux() *http.ServeMux {
	return p.mux
}

// SetProxy 动态更新上游代理地址（用户在设置里改了代理后调用）
func (p *Proxy) SetProxy(addr string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.transport != nil && p.proxyAddr == addr {
		return
	}
	old := p.transport
	p.transport = netutil.NewTransport(addr)
	p.proxyAddr = addr
	if old != nil {
		old.CloseIdleConnections()
	}
	fmt.Printf("🖼️  [ImgProxy] 上游代理已更新: %s\n", addr)
}

// Start 在指定端口启动 HTTP 服务（用独立的 ServeMux，不污染全局）
func (p *Proxy) Start(port string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.server != nil {
		return nil
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return err
	}
	server := &http.Server{Handler: p.mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Minute}
	p.server = server
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Printf("ImgProxy: %v\n", err)
		}
	}()
	return nil
}

func (p *Proxy) Shutdown(ctx context.Context) error {
	p.mu.RLock()
	server, transport := p.server, p.transport
	p.mu.RUnlock()
	if transport != nil {
		defer transport.CloseIdleConnections()
	}
	if server == nil {
		return nil
	}
	err := server.Shutdown(ctx)
	if err != nil {
		_ = server.Close()
	}
	p.mu.Lock()
	if p.server == server {
		p.server = nil
	}
	p.mu.Unlock()
	return err
}

func (p *Proxy) handle(w http.ResponseWriter, r *http.Request) {
	p.serveImage(w, r, nil)
}

// ServeImage serves an image while checking every redirect against allowed.
// The web interface uses this to keep its image endpoint on trusted hosts.
func (p *Proxy) ServeImage(w http.ResponseWriter, r *http.Request, allowed func(*url.URL) bool) {
	p.serveImage(w, r, allowed)
}

func (p *Proxy) serveImage(w http.ResponseWriter, r *http.Request, allowed func(*url.URL) bool) {
	raw := r.URL.Query().Get("u")
	if raw == "" {
		http.Error(w, "missing u", http.StatusBadRequest)
		return
	}

	// 1. 本地缓存命中？
	sum := md5.Sum([]byte(raw))
	hash := hex.EncodeToString(sum[:])
	ext := ".jpg"
	if i := strings.LastIndex(raw, "."); i > 0 && len(raw)-i <= 5 {
		ext = raw[i:]
		// 去掉 query string
		if q := strings.Index(ext, "?"); q > 0 {
			ext = ext[:q]
		}
	}
	cachePath := filepath.Join(p.cacheDir, hash+ext)

	if allowed == nil {
		if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
			w.Header().Set("Cache-Control", "public, max-age=604800")
			w.Header().Set("Content-Type", guessContentType(ext))
			w.Write(data)
			return
		}
	}

	// Copy the client policy per request while sharing the owned pool.
	p.mu.RLock()
	transport := p.transport
	p.mu.RUnlock()
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	if allowed != nil {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 || !allowed(req.URL) {
				return errors.New("image redirect denied")
			}
			return nil
		}
	}

	// 3. 拉图
	req, err := http.NewRequestWithContext(r.Context(), "GET", raw, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if allowed != nil && !allowed(req.URL) {
		http.Error(w, "image URL denied", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://bgm.tv/")

	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("❌ [ImgProxy] 拉取失败 %s: %v\n", raw, err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		http.Error(w, resp.Status, resp.StatusCode)
		return
	}

	var body io.Reader = resp.Body
	if allowed != nil {
		body = io.LimitReader(resp.Body, 20<<20+1)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if allowed != nil {
		if len(data) > 20<<20 {
			http.Error(w, "image too large", http.StatusRequestEntityTooLarge)
			return
		}
		contentType := http.DetectContentType(data)
		if !strings.HasPrefix(contentType, "image/") {
			http.Error(w, "response is not an image", http.StatusUnsupportedMediaType)
			return
		}
		w.Header().Set("Content-Security-Policy", "sandbox")
		w.Header().Set("Content-Type", contentType)
	}

	// Publish only complete cache files; no detached writer can outlive shutdown.
	if allowed == nil {
		_ = storage.WriteAtomic(cachePath, data)
	}

	// 5. 返回给浏览器
	w.Header().Set("Cache-Control", "public, max-age=604800")
	if allowed == nil {
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		} else {
			w.Header().Set("Content-Type", guessContentType(ext))
		}
	}
	w.Write(data)
}

func guessContentType(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}
