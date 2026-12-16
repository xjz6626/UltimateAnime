package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"UltimateAnime/pkg/storage"
)

const pikpakDailyOfflineLimit = 3

var offlineUsageNow = time.Now

var offlineUsageMu sync.Mutex

type offlineUsageData struct {
	Date   string         `json:"date"`
	Counts map[string]int `json:"counts"`
}

func (a *App) readOfflineUsage() offlineUsageData {
	today := offlineUsageNow().Format("2006-01-02")
	data := offlineUsageData{Date: today, Counts: map[string]int{}}
	if a.configMgr == nil || a.configMgr.ConfigPath == "" {
		if a.offlineUsageMemory.Date == today && a.offlineUsageMemory.Counts != nil {
			return a.offlineUsageMemory
		}
		return data
	}
	contents, err := os.ReadFile(filepath.Join(a.dataDir(), "pikpak_offline_usage.json"))
	if os.IsNotExist(err) {
		return data
	}
	if err != nil {
		a.Log("WARN", "读取 PikPak 离线次数失败: "+err.Error())
		return data
	}
	var saved offlineUsageData
	if err := json.Unmarshal(contents, &saved); err != nil {
		a.Log("WARN", "读取 PikPak 离线次数失败: "+err.Error())
		return data
	}
	if saved.Date == today && saved.Counts != nil {
		return saved
	}
	return data
}

func (a *App) recordOfflineSubmit(account string) {
	offlineUsageMu.Lock()
	defer offlineUsageMu.Unlock()
	data := a.readOfflineUsage()
	data.Counts[account]++
	if a.configMgr == nil || a.configMgr.ConfigPath == "" {
		a.offlineUsageMemory = data
		return
	}
	path := filepath.Join(a.dataDir(), "pikpak_offline_usage.json")
	err := storage.WriteJSON(path, data)
	if err != nil {
		if _, statErr := os.Stat(path); statErr == nil {
			if contents, readErr := os.ReadFile(path); readErr == nil && !json.Valid(contents) {
				if removeErr := os.Remove(path); removeErr == nil {
					err = storage.WriteJSON(path, data)
				}
			}
		}
	}
	if err != nil {
		a.Log("WARN", "保存 PikPak 离线次数失败: "+err.Error())
	}
}

func (a *App) offlineUsageToday(account string) int {
	offlineUsageMu.Lock()
	defer offlineUsageMu.Unlock()
	return a.readOfflineUsage().Counts[account]
}

func (a *App) offlineRemaining(account string) int {
	if a.isAccountBlocked(account) {
		return 0
	}
	remaining := pikpakDailyOfflineLimit - a.offlineUsageToday(account)
	if remaining < 0 {
		return 0
	}
	return remaining
}
