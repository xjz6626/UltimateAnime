//go:build windows

package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func freeDiskBytes(path string) int64 {
	for current := filepath.Clean(path); ; current = filepath.Dir(current) {
		var available, total, free uint64
		wide, err := windows.UTF16PtrFromString(current)
		if err == nil && windows.GetDiskFreeSpaceEx(wide, &available, &total, &free) == nil {
			return int64(available)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return -1
		}
		if _, err := os.Stat(parent); err != nil {
			continue
		}
	}
}
