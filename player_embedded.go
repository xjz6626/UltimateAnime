package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"UltimateAnime/pkg/config"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type playerSurface interface {
	windowID() uint32
	setFullscreen(bool)
	close()
}

type embeddedPlayback struct {
	surface     playerSurface
	title       string
	address     string
	process     *os.Process
	processDone chan struct{}
	stopping    atomic.Bool
	fullscreen  bool // protected by playerMu
}

func episodePlaybackTitle(item FollowedItem, episode float64) string {
	name := item.NameCN
	if name == "" {
		name = item.Name
	}
	return fmt.Sprintf("%s · 第 %g 集", name, episode)
}

func (a *App) GetEmbeddedPlayback() string {
	a.playerMu.Lock()
	defer a.playerMu.Unlock()
	if a.embeddedPlayer != nil {
		return a.embeddedPlayer.title
	}
	return ""
}

func (a *App) StopEmbeddedPlayback() {
	a.playerMu.Lock()
	player := a.embeddedPlayer
	a.playerMu.Unlock()
	if player == nil || player.stopping.Swap(true) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.taskContext(), 2*time.Second)
		defer cancel()
		if player.send(ctx, "quit") == nil {
			select {
			case <-player.processDone:
				return
			case <-ctx.Done():
			}
		}
		_ = player.process.Kill()
	}()
}

func (a *App) ToggleEmbeddedFullscreen() error {
	a.playerMu.Lock()
	player := a.embeddedPlayer
	a.playerMu.Unlock()
	if player == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(a.taskContext(), 2*time.Second)
	defer cancel()
	if err := player.send(ctx, "cycle", "fullscreen"); err != nil && !player.stopping.Load() {
		return fmt.Errorf("切换全屏失败: %w", err)
	}
	return nil
}

func (p *embeddedPlayback) send(ctx context.Context, args ...any) error {
	conn, err := connectPlayerIPC(ctx, p.processDone, p.address)
	if err != nil {
		return err
	}
	defer conn.Close()
	stopClose := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopClose()
	return json.NewEncoder(conn).Encode(map[string]any{"command": args})
}

func connectPlayerIPC(ctx context.Context, done <-chan struct{}, address string) (io.ReadWriteCloser, error) {
	for {
		conn, err := dialPlayerIPC(ctx, address)
		if err == nil {
			return conn, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("无法连接 MPV 接口: %w", err)
		case <-done:
			return nil, fmt.Errorf("MPV 在接口就绪前退出，请检查播放器路径与参数")
		case <-time.After(30 * time.Millisecond):
		}
	}
}

// The app owns the parent window and IPC. The mpv process keeps its native renderer.
func (a *App) playerCommand(settings config.PlayerSettings, title, address string, args []string, media string) (*exec.Cmd, *embeddedPlayback, error) {
	if a.embeddedPlayer != nil {
		return nil, nil, fmt.Errorf("请先关闭当前播放器")
	}
	executable, err := a.playerExecutable(settings.MPVPath)
	if err != nil {
		return nil, nil, fmt.Errorf("准备内置 MPV 失败: %w", err)
	}
	if logPath, err := prepareMPVLogFile(); err != nil {
		a.Log("WARN", "无法创建 MPV 调试日志: "+err.Error())
	} else {
		args = append(args, "--log-file="+logPath, "--msg-level=all=debug")
		a.Log("INFO", "MPV 调试日志: "+logPath)
	}
	noticeScript, err := prepareUpscalingNoticeScript()
	if err != nil {
		a.Log("WARN", "无法准备 AI 超分提示脚本: "+err.Error())
	} else {
		args = append(args, "--script="+noticeScript)
	}
	var player *embeddedPlayback
	if a.ctx != nil && supportsEmbeddedPlayer {
		surface, err := createPlayerSurface()
		if err != nil {
			return nil, nil, err
		}
		player = &embeddedPlayback{surface: surface, title: title, address: address, processDone: make(chan struct{})}
		args = append(args, fmt.Sprintf("--wid=%d", surface.windowID()))
	}
	if address != "" {
		args = append(args, "--input-ipc-server="+address)
	}
	args = append(args, "--", media)
	var cmd *exec.Cmd
	if player == nil {
		cmd = exec.Command(executable, args...)
	} else {
		cmd = exec.CommandContext(a.taskContext(), executable, args...)
	}
	cmd.Dir, cmd.Stdout, cmd.Stderr = a.dataDir(), os.Stdout, os.Stderr
	return cmd, player, nil
}

func (a *App) registerEmbeddedPlayerLocked(cmd *exec.Cmd, player *embeddedPlayback, reportMediaError bool) {
	player.process = cmd.Process
	a.embeddedPlayer = player
	a.emit("embedded-playback", player.title)
	go func() {
		ctx, cancel := context.WithCancel(a.taskContext())
		defer cancel()
		connectCtx, cancelConnect := context.WithTimeout(ctx, 5*time.Second)
		conn, err := connectPlayerIPC(connectCtx, player.processDone, player.address)
		cancelConnect()
		if err != nil {
			if reportMediaError && !player.stopping.Load() && ctx.Err() == nil {
				a.emit("playback-error", err.Error())
				_ = player.process.Kill()
			}
			return
		}
		defer conn.Close()
		stopClose := context.AfterFunc(ctx, func() { conn.Close() })
		defer stopClose()
		if json.NewEncoder(conn).Encode(map[string]any{"command": []any{"observe_property", 1, "fullscreen"}}) != nil {
			return
		}
		decoder := json.NewDecoder(conn)
		var event mpvEvent
		for decoder.Decode(&event) == nil {
			if event.Event == "property-change" && event.Name == "fullscreen" {
				var fullscreen bool
				if json.Unmarshal(event.Data, &fullscreen) == nil {
					a.setEmbeddedFullscreen(player, fullscreen)
				}
			}
			if reportMediaError && event.Event == "end-file" && event.Reason == "error" {
				a.emit("playback-error", "MPV 无法播放视频: "+event.FileError)
			}
			event = mpvEvent{}
		}
	}()
}

func (a *App) setEmbeddedFullscreen(player *embeddedPlayback, fullscreen bool) {
	a.playerMu.Lock()
	defer a.playerMu.Unlock()
	if a.embeddedPlayer == player && player.fullscreen != fullscreen {
		player.fullscreen = fullscreen
		player.surface.setFullscreen(fullscreen)
		if fullscreen {
			runtime.WindowFullscreen(a.ctx)
		} else {
			runtime.WindowUnfullscreen(a.ctx)
		}
	}
}

func (a *App) releaseEmbeddedPlayerLocked(player *embeddedPlayback) {
	if player != nil {
		player.surface.close()
		a.embeddedPlayer = nil
		if player.fullscreen && a.taskContext().Err() == nil {
			runtime.WindowUnfullscreen(a.ctx)
		}
		a.emit("embedded-playback", "")
	}
}

func managedPlayerArgs(value string) ([]string, error) {
	args, err := parsePlayerArgs(value)
	if err != nil {
		return nil, err
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "--input-ipc-") || strings.HasPrefix(arg, "--playlist") || arg == "--wid" || strings.HasPrefix(arg, "--wid=") {
			return nil, fmt.Errorf("播放器不支持自定义窗口、IPC 或播放列表参数")
		}
	}
	return args, nil
}

func (a *App) launchStreamPlayer(url, title string) string {
	a.playerMu.Lock()
	defer a.playerMu.Unlock()
	if a.taskContext().Err() != nil {
		return "Error: 应用正在退出"
	}
	settings := a.configMgr.Snapshot().Player
	args, err := managedPlayerArgs(settings.MPVArgs)
	if err != nil {
		return "Error: " + err.Error()
	}
	args = append([]string{"--force-window", "--fullscreen=yes", "--http-header-fields=User-Agent: Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"}, args...)
	var directory, address string
	if a.ctx != nil && supportsEmbeddedPlayer {
		directory, err = os.MkdirTemp("", "ua-mpv-")
		if err != nil {
			return "Error: " + err.Error()
		}
		address = playerIPCAddress(directory)
	}
	cmd, player, err := a.playerCommand(settings, title, address, args, url)
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		if player != nil {
			player.surface.close()
		}
		if directory != "" {
			_ = os.Remove(directory)
		}
		return fmt.Sprintf("Error: 启动 MPV 失败: %v", err)
	}
	a.cancelNextLocked()
	if player != nil {
		a.registerEmbeddedPlayerLocked(cmd, player, true)
	}
	go func() {
		_ = cmd.Wait()
		if player != nil {
			close(player.processDone)
			_ = os.Remove(directory)
			a.playerMu.Lock()
			a.releaseEmbeddedPlayerLocked(player)
			a.playerMu.Unlock()
		}
	}()
	return "Success"
}
