package main

import (
	"UltimateAnime/pkg/pikpak"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

func lockContext(ctx context.Context, mu *sync.Mutex) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if mu.TryLock() {
			return nil
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Leases cover creation, cloud polling, file resolution and local transfer.
func (a *App) usePikPakAccount(user string) (func(), error) {
	user = strings.TrimSpace(user)
	a.accountMu.Lock()
	defer a.accountMu.Unlock()
	if a.accountClearing[user] {
		return nil, fmt.Errorf("账号 %s 正在清空云盘，请稍后重试", user)
	}
	if a.accountUsage == nil {
		a.accountUsage = map[string]int{}
	}
	a.accountUsage[user]++
	var once sync.Once
	return func() {
		once.Do(func() {
			a.accountMu.Lock()
			defer a.accountMu.Unlock()
			a.accountUsage[user]--
			if a.accountUsage[user] == 0 {
				delete(a.accountUsage, user)
			}
		})
	}, nil
}

func (a *App) beginPikPakClear(user string, ownLease bool) (func(), error) {
	user = strings.TrimSpace(user)
	a.accountMu.Lock()
	defer a.accountMu.Unlock()
	allowed := 0
	if ownLease {
		allowed = 1
	}
	if a.accountClearing[user] {
		return nil, fmt.Errorf("账号 %s 正在清空云盘", user)
	}
	if a.accountUsage[user] > allowed {
		return nil, fmt.Errorf("账号 %s 有下载任务正在使用云端文件，无法清空云盘，请等待任务结束", user)
	}
	if a.accountClearing == nil {
		a.accountClearing = map[string]bool{}
	}
	a.accountClearing[user] = true
	var once sync.Once
	return func() {
		once.Do(func() { a.accountMu.Lock(); defer a.accountMu.Unlock(); delete(a.accountClearing, user) })
	}, nil
}

func (a *App) clearPikPakAccount(ctx context.Context, client *pikpak.PikPakClient, ownLease bool) error {
	release, err := a.beginPikPakClear(client.Username, ownLease)
	if err != nil {
		return err
	}
	defer release()
	return client.ClearStorageContext(ctx)
}
