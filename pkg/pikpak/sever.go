package pikpak

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"UltimateAnime/pkg/netutil"
)

// RegisterStreamHandler 把 /stream 流式代理注册到指定 mux 上
// 与图片代理共用端口（54321），由 imgproxy 启动监听
func (d *PikPakClient) RegisterStreamHandler(mux *http.ServeMux) {
	mux.HandleFunc("/stream", d.handleStream)
	fmt.Println("🚀 [PikPak] /stream 流式代理已注册")
}

func (d *PikPakClient) ServeStream(w http.ResponseWriter, r *http.Request) {
	d.handleStream(w, r)
}

// StartServer 保留旧接口以兼容（独立启动，自带 mux）
// 注意：如果 imgproxy 已经在用 54321 端口，调用此函数会失败
// 推荐用 RegisterStreamHandler 把 handler 挂到 imgproxy 的 mux 上
func (d *PikPakClient) StartServer(port string) {
	d.streamMu.Lock()
	defer d.streamMu.Unlock()
	if d.streamServer != nil {
		return
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("", port))
	if err != nil {
		fmt.Printf("PikPak stream: %v\n", err)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/stream", d.handleStream)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Minute}
	d.streamServer = server
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Printf("PikPak stream: %v\n", err)
		}
	}()
}

func (d *PikPakClient) streamHTTPClient() *http.Client {
	d.streamMu.Lock()
	defer d.streamMu.Unlock()
	if d.streamTransport == nil || d.streamProxy != d.ProxyAddr {
		if d.streamTransport != nil {
			d.streamTransport.CloseIdleConnections()
		}
		d.streamTransport = netutil.NewTransport(d.ProxyAddr)
		d.streamProxy = d.ProxyAddr
	}
	return &http.Client{Transport: d.streamTransport}
}

func (d *PikPakClient) CloseIdleConnections() {
	d.Client.GetClient().CloseIdleConnections()
	d.streamMu.Lock()
	defer d.streamMu.Unlock()
	if d.streamTransport != nil {
		d.streamTransport.CloseIdleConnections()
	}
}

func (d *PikPakClient) Shutdown(ctx context.Context) error {
	defer d.CloseIdleConnections()
	d.streamMu.Lock()
	server := d.streamServer
	d.streamMu.Unlock()
	if server == nil {
		return nil
	}
	err := server.Shutdown(ctx)
	if err != nil {
		_ = server.Close()
	}
	d.streamMu.Lock()
	if d.streamServer == server {
		d.streamServer = nil
	}
	d.streamMu.Unlock()
	return err
}

func (d *PikPakClient) handleStream(w http.ResponseWriter, r *http.Request) {
	fmt.Printf("📥 [Proxy] 收到请求: %s\n", r.URL.String())

	// 1. 获取文件 ID
	fileID := r.URL.Query().Get("id")
	if fileID == "" {
		http.Error(w, "Missing file_id", http.StatusBadRequest)
		fmt.Println("❌ [Proxy] 缺少 file_id")
		return
	}

	// 2. 获取直链 (PikPak 链接有时效性，每次播放最好重新获取，或者做个简单的缓存)
	// 这里为了响应速度，如果能传入 link 最好，但为了架构解耦，我们现场获取
	// 注意：GetDownloadUrl 内部已经处理了验证码和签名
	downloadLink, err := d.GetDownloadUrlContext(r.Context(), fileID)
	if err != nil {
		errMsg := fmt.Sprintf("Failed to get link: %v", err)
		http.Error(w, errMsg, http.StatusInternalServerError)
		fmt.Printf("❌ [Proxy] 获取直链失败: %v\n", err)
		return
	}

	fmt.Println("🔗 [Proxy] 获取直链成功")

	// 3. 构造向 PikPak 的请求
	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, downloadLink, nil)
	if err != nil {
		http.Error(w, "Failed to create request", http.StatusInternalServerError)
		fmt.Printf("❌ [Proxy] 创建请求失败: %v\n", err)
		return
	}

	// 只传播放所需的条件请求头，避免把网页端的凭据转发到文件 CDN。
	for _, key := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
		if value := r.Header.Get(key); value != "" {
			outReq.Header.Set(key, value)
		}
	}

	// 5. 🔥 核心：注入特权 User-Agent 🔥
	outReq.Header.Set("User-Agent", d.UserAgent)

	// 6. 准备 HTTP Client (按需走代理)
	client := d.streamHTTPClient()

	// 7. 发起请求
	resp, err := client.Do(outReq)
	if err != nil {
		http.Error(w, fmt.Sprintf("Request failed: %v", err), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// 8. 复制响应 Header 给播放器
	for k, vv := range resp.Header {
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)

	// 9. 建立管道，传输数据流
	io.Copy(w, resp.Body)
}
