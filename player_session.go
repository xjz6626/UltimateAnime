package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"
)

type playerSession struct {
	cancel context.CancelFunc
	done   chan struct{}
	id     string
}

type mpvEvent struct {
	Event     string          `json:"event"`
	Name      string          `json:"name"`
	Data      json.RawMessage `json:"data"`
	Reason    string          `json:"reason"`
	Error     string          `json:"error"`
	RequestID int             `json:"request_id"`
	FileError string          `json:"file_error"`
}

type playbackTracker struct {
	progress      PlaybackProgress
	lastPosition  float64
	lastSample    time.Time
	paused        bool
	seeking       bool
	speed         float64
	path          string
	pathConfirmed bool
}

// Positive movement is counted only when compatible with elapsed playback time.
// Seeking and replaying the same span do not inflate viewed coverage.
func (t *playbackTracker) consume(event mpvEvent, now time.Time) (flush, ended, normalEnd bool) {
	if event.Event == "end-file" {
		return true, true, event.Reason == "eof"
	}
	if event.Event == "shutdown" {
		return true, true, false
	}
	if event.Event == "seek" {
		t.lastSample = time.Time{}
		return false, false, false
	}
	if event.Event != "property-change" || string(event.Data) == "null" {
		return false, false, false
	}
	switch event.Name {
	case "path":
		var path string
		if json.Unmarshal(event.Data, &path) != nil {
			return
		}
		if filepath.Clean(path) != filepath.Clean(t.path) {
			return true, true, false
		}
		t.pathConfirmed = true
	case "pause":
		var value bool
		if json.Unmarshal(event.Data, &value) != nil {
			return
		}
		t.paused = value
		t.lastSample = time.Time{}
		flush = value
	case "seeking":
		if json.Unmarshal(event.Data, &t.seeking) == nil && t.seeking {
			t.lastSample = time.Time{}
		}
	case "speed":
		var value float64
		if json.Unmarshal(event.Data, &value) == nil && value > 0 && validSeconds(value) {
			t.speed = value
			t.lastSample = time.Time{}
		}
	case "duration":
		var value float64
		if json.Unmarshal(event.Data, &value) == nil && value > 0 && validSeconds(value) {
			t.progress.Duration = value
		}
	case "time-pos":
		var value float64
		if !t.pathConfirmed || json.Unmarshal(event.Data, &value) != nil || !validSeconds(value) {
			return
		}
		if !t.lastSample.IsZero() && !t.paused && !t.seeking {
			delta := value - t.lastPosition
			elapsed := now.Sub(t.lastSample).Seconds()
			if delta > 0 && delta <= elapsed*max(t.speed, 1)+0.75 && elapsed <= 15 {
				t.progress.Ranges = mergeViewed(t.progress.Ranges, t.lastPosition, value)
			}
		}
		t.progress.Position = value
		t.progress.UpdatedAt = now
		t.lastPosition = value
		t.lastSample = now
	}
	return
}

func (a *App) launchLocalPlayer(subjectID int, episode float64, path, title string, restart bool) string {
	a.playerMu.Lock()
	defer a.playerMu.Unlock()
	return a.launchLocalPlayerLocked(subjectID, episode, path, title, restart)
}

func (a *App) launchLocalPlayerLocked(subjectID int, episode float64, path, title string, restart bool) string {
	if a.taskContext().Err() != nil {
		return "Error: 应用正在退出"
	}
	if a.playerSessions == nil {
		a.playerSessions = map[string]*playerSession{}
	}
	key := downloadKey(subjectID, episode)
	if a.playerSessions[key] != nil {
		if restart {
			return "Error: 请先关闭这一集的播放器，再从头播放"
		}
		return "Success"
	}
	a.cancelNextLocked()
	settings := a.configMgr.Snapshot().Player
	userArgs, err := managedPlayerArgs(settings.MPVArgs)
	if err != nil {
		return "Error: " + err.Error()
	}
	version, err := mediaVersion(path)
	if err != nil {
		return "Error: " + err.Error()
	}
	list, err := a.readLibrary()
	if err != nil {
		return "Error: " + err.Error()
	}
	progress := PlaybackProgress{MediaVersion: version}
	for _, item := range list {
		if item.SubjectID == subjectID {
			old := item.Playback[fmt.Sprint(episode)]
			if !restart && old.MediaVersion == version && !old.Completed {
				progress = old
			}
			break
		}
	}
	progress.Completed = false
	progress.Hidden = false
	directory, err := os.MkdirTemp("", "ua-mpv-")
	if err != nil {
		return "Error: " + err.Error()
	}
	address := playerIPCAddress(directory)
	progress.SessionID = filepath.Base(directory)
	position := progress.Position
	if progress.Duration > 0 {
		position = min(position, max(0, progress.Duration-0.1))
	}
	args := append([]string{"--force-window", "--fullscreen=yes"}, userArgs...)
	args = append(args, a.localDanmakuArgs(path)...)
	args = append(args, "--pause=yes", "--start="+fmt.Sprintf("%.3f", position))
	if settings.AutoNext {
		args = append(args, "--keep-open=no")
	}
	cmd, player, err := a.playerCommand(settings, title, address, args, path)
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		if player != nil {
			player.surface.close()
		}
		os.Remove(directory)
		return fmt.Sprintf("Error: 启动 MPV 失败: %v", err)
	}
	// Install the new session before accepting progress from it.
	result := a.updateLibraryItem(subjectID, func(item *FollowedItem) error {
		if a.absoluteMediaPath(item.LocalFiles[fmt.Sprint(episode)]) != path {
			return fmt.Errorf("视频记录已更新，请重新播放")
		}
		if item.Playback == nil {
			item.Playback = map[string]PlaybackProgress{}
		}
		item.Playback[fmt.Sprint(episode)] = progress
		return nil
	})
	if result != "Success" {
		cmd.Process.Kill()
		cmd.Wait()
		if player != nil {
			player.surface.close()
		}
		os.Remove(directory)
		return result
	}
	ctx, cancel := context.WithCancel(a.taskContext())
	session := &playerSession{cancel: cancel, done: make(chan struct{}), id: progress.SessionID}
	a.playerSessions[key] = session
	processDone := make(chan struct{})
	if player != nil {
		processDone = player.processDone
		a.registerEmbeddedPlayerLocked(cmd, player, false)
	}
	go func() { _ = cmd.Wait(); close(processDone) }()
	go func() {
		defer close(session.done)
		defer cancel()
		defer os.RemoveAll(directory)
		normal, completed, err := a.trackLocalPlayer(ctx, processDone, address, path, subjectID, episode, progress)
		if err != nil && ctx.Err() == nil && (player == nil || !player.stopping.Load()) {
			// This process was started paused; don't leave a stalled player behind.
			_ = cmd.Process.Kill()
			a.Log("ERROR", err.Error())
			a.emit("playback-error", err.Error())
		}
		if player != nil {
			select {
			case <-processDone:
			case <-time.After(500 * time.Millisecond):
				_ = cmd.Process.Kill()
			}
		}
		a.playerMu.Lock()
		a.releaseEmbeddedPlayerLocked(player)
		if a.playerSessions[key] == session {
			delete(a.playerSessions, key)
		}
		if normal && completed && ctx.Err() == nil && len(a.playerSessions) == 0 {
			a.scheduleNextLocked(subjectID, episode)
		}
		a.playerMu.Unlock()
	}()
	return "Success"
}

func (a *App) trackLocalPlayer(ctx context.Context, processDone <-chan struct{}, address, path string, subjectID int, episode float64, progress PlaybackProgress) (bool, bool, error) {
	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := connectPlayerIPC(connectCtx, processDone, address)
	if err != nil {
		return false, false, err
	}
	defer conn.Close()
	stopClose := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopClose()
	writer := json.NewEncoder(conn)
	for id, name := range []string{"path", "duration", "time-pos", "pause", "seeking", "speed", "eof-reached"} {
		if err := writer.Encode(map[string]any{"command": []any{"observe_property", id + 1, name}, "request_id": id + 1}); err != nil {
			a.Log("ERROR", "订阅播放进度失败: "+err.Error())
			return false, false, fmt.Errorf("订阅播放进度失败: %w", err)
		}
	}
	if err := writer.Encode(map[string]any{"command": []any{"set_property", "pause", false}}); err != nil {
		return false, false, fmt.Errorf("恢复播放失败: %w", err)
	}
	normal, completed := a.consumePlayerStream(ctx, conn, subjectID, episode, path, progress)
	return normal, completed, nil
}

func (a *App) consumePlayerStream(ctx context.Context, stream io.Reader, subjectID int, episode float64, path string, progress PlaybackProgress) (bool, bool) {
	tracker := playbackTracker{progress: progress, path: path, speed: 1}
	lastSave := time.Now()
	savedPosition := progress.Position
	normal, completed := false, false
	save := func(mark bool) bool {
		if !tracker.pathConfirmed || tracker.progress.UpdatedAt.IsZero() {
			return false
		}
		lastSave = time.Now()
		tracker.progress.Completed = mark
		if err := a.savePlayback(subjectID, episode, path, tracker.progress, mark); err != nil {
			a.Log("ERROR", "保存播放进度失败: "+err.Error())
			a.emit("playback-error", "保存播放进度失败: "+err.Error())
			return false
		}
		savedPosition = tracker.progress.Position
		return true
	}
	finish := func() {
		normal = true
		if !completed && tracker.pathConfirmed && tracker.progress.Duration > 0 && watchedDuration(tracker.progress) >= tracker.progress.Duration*0.9 && tracker.progress.Position >= tracker.progress.Duration*0.9 {
			completed = save(true)
		}
	}
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		var event mpvEvent
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			continue
		}
		if event.RequestID > 0 && event.Error != "" && event.Error != "success" {
			a.Log("WARN", "MPV 命令失败: "+event.Error)
		}
		if event.Event == "end-file" && event.Reason == "error" {
			a.emit("playback-error", "MPV 无法播放视频: "+event.FileError)
		}
		if event.Event == "property-change" && event.Name == "eof-reached" && string(event.Data) == "true" && tracker.pathConfirmed {
			// With keep-open mpv holds the last frame without emitting end-file.
			finish()
		}
		flush, ended, eof := tracker.consume(event, time.Now())
		if ended {
			if eof {
				finish()
			}
			if !completed {
				save(false)
			}
			return normal, completed
		}
		if !completed && (flush || time.Since(lastSave) >= 5*time.Second && math.Abs(tracker.progress.Position-savedPosition) >= 0.1) {
			save(false)
		}
		if ctx.Err() != nil {
			break
		}
	}
	if !completed {
		save(false)
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		a.Log("WARN", "MPV 进度连接已断开: "+err.Error())
	}
	return normal, completed
}
