package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"UltimateAnime/pkg/bilibili"
)

type danmakuSource interface {
	MatchVideoEpisode(context.Context, []string, float64) (int64, error)
	Comments(context.Context, int64) ([]bilibili.Comment, error)
}

func danmakuPath(video string) string {
	return strings.TrimSuffix(video, filepath.Ext(video)) + ".danmaku.ass"
}

func (a *App) prepareDanmaku(parent context.Context, subjectID int, epSort float64, video string, refresh bool) (string, int) {
	if a.configMgr == nil {
		return "unavailable", 0
	}
	cfg := a.configMgr.Snapshot()
	if !cfg.Danmaku.Enabled {
		return "unavailable", 0
	}
	choice, err := a.loadDanmakuChoice(subjectID, epSort)
	if err != nil {
		a.Log("WARN", "读取弹幕选择失败: "+err.Error())
		return "unavailable", 0
	}
	if choice.Kind == "skip" {
		if err := os.Remove(danmakuPath(video)); err != nil && !os.IsNotExist(err) {
			a.Log("WARN", "清理已禁用的弹幕失败: "+err.Error())
		}
		return "unavailable", 0
	}
	if !refresh && choice.Kind == "" {
		if file, err := os.Open(danmakuPath(video)); err == nil {
			count := 0
			scanner := bufio.NewScanner(file)
			for scanner.Scan() {
				if strings.HasPrefix(scanner.Text(), "Dialogue:") {
					count++
				}
			}
			file.Close()
			if scanner.Err() == nil && count > 0 {
				return "ready", count
			}
		}
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	source, err := bilibili.NewClient(cfg.GlobalSettings.Proxy, cfg.Danmaku.BilibiliCookie)
	var count int
	if err == nil {
		count, err = a.downloadEpisodeDanmaku(ctx, source, subjectID, epSort, video, refresh)
	}
	if errors.Is(err, bilibili.ErrNoComments) {
		a.Log("INFO", fmt.Sprintf("第 %g 集可保存的弹幕为 0 条", epSort))
		return "empty", 0
	}
	if err != nil {
		a.Log("WARN", fmt.Sprintf("第 %g 集弹幕未下载，视频可正常下载和播放: %v", epSort, err))
	}
	if count == 0 {
		return "unavailable", 0
	}
	return "ready", count
}

func (a *App) downloadEpisodeDanmaku(ctx context.Context, source danmakuSource, subjectID int, epSort float64, video string, refresh bool) (int, error) {
	var names []string
	for _, follow := range a.librarySnapshot() {
		if follow.SubjectID != subjectID {
			continue
		}
		for _, name := range []string{follow.NameCN, follow.Name} {
			if name = strings.TrimSpace(name); name != "" {
				names = append(names, name)
			}
		}
		break
	}
	if len(names) == 0 {
		return 0, fmt.Errorf("缺少追番名称，无法搜索 B 站番剧")
	}
	a.Log("INFO", fmt.Sprintf("搜索 B 站弹幕: %s 第 %g 集", names[0], epSort))
	choice, err := a.loadDanmakuChoice(subjectID, epSort)
	if err != nil {
		return 0, err
	}
	if choice.Kind == "skip" {
		a.Log("INFO", fmt.Sprintf("第 %g 集已选择不下载弹幕", epSort))
		return 0, nil
	}
	cid := choice.CID
	if choice.Kind == "season" || choice.Kind == "video" {
		if cid <= 0 {
			return 0, fmt.Errorf("已保存的弹幕来源无效，请重新选择")
		}
		a.Log("INFO", fmt.Sprintf("使用手选 B 站弹幕: %s / %s (cid=%d)", choice.Title, choice.PartTitle, cid))
	} else {
		cid, err = source.MatchVideoEpisode(ctx, names, epSort)
		if err != nil {
			return 0, err
		}
	}
	comments, err := source.Comments(ctx, cid)
	if err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	output := danmakuPath(video)
	file, err := os.CreateTemp(filepath.Dir(output), ".danmaku-*.ass")
	if err != nil {
		return 0, err
	}
	defer os.Remove(file.Name())
	count, err := bilibili.WriteASS(file, comments)
	closeErr := file.Close()
	empty := errors.Is(err, bilibili.ErrNoComments)
	if err != nil && !empty {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	// A source can be changed while its previous comments are in flight. Only
	// publish an ASS if it still belongs to the current selection.
	a.danmakuMu.Lock()
	defer a.danmakuMu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	choicePath, err := a.danmakuChoicePath(subjectID, epSort)
	if err != nil {
		return 0, err
	}
	var latest DanmakuChoice
	if _, err := a.loadJSONCache(choicePath, &latest); err != nil {
		return 0, err
	}
	if latest != choice {
		return 0, fmt.Errorf("弹幕来源已更换，已取消旧来源的写入")
	}
	if refresh {
		if _, err := os.Stat(video); err != nil {
			return 0, err
		}
	}
	if empty {
		if err := os.Remove(output); err != nil && !os.IsNotExist(err) {
			return 0, err
		}
		return 0, bilibili.ErrNoComments
	}
	if err := os.Rename(file.Name(), output); err != nil {
		return 0, err
	}
	a.Log("SUCCESS", fmt.Sprintf("已保存 %d 条 B 站弹幕: %s", count, output))
	return count, nil
}

func (a *App) localDanmakuArgs(video string) []string {
	if a.configMgr == nil || !a.configMgr.Snapshot().Danmaku.Enabled {
		return nil
	}
	path := danmakuPath(video)
	if info, err := os.Stat(path); err != nil || info.IsDir() || info.Size() == 0 {
		return nil
	}
	a.Log("INFO", "加载 B 站弹幕: "+path)
	// Keep the video's normal subtitle track available alongside the danmaku.
	return []string{"--sub-file=" + path, "--sub-ass-override=no", "--secondary-sid=auto", "--secondary-sub-pos=100"}
}
