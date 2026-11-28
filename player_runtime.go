package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

//go:embed player/config
var mpvConfig embed.FS

//go:embed player/upscaling-notice.lua
var upscalingNoticeScript []byte

var prepareBundledMPV = sync.OnceValues(unpackBundledMPV)

func unpackBundledMPV() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	hash.Write(bundledMPV)
	const configRoot = "player/config"
	if err := fs.WalkDir(mpvConfig, configRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		contents, err := mpvConfig.ReadFile(path)
		if err == nil {
			hash.Write([]byte(path))
			hash.Write(contents)
		}
		return err
	}); err != nil {
		return "", err
	}
	root := filepath.Join(cacheDir, "UltimateAnime", "mpv")
	destination := filepath.Join(root, fmt.Sprintf("%x", hash.Sum(nil)[:12]))
	executable := filepath.Join(destination, "mpv.exe")
	if info, err := os.Stat(executable); err == nil && info.Mode().IsRegular() {
		return executable, nil
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	config, err := fs.Sub(mpvConfig, configRoot)
	if err != nil {
		return "", err
	}
	configDir := filepath.Join(staging, "portable_config")
	if err := os.CopyFS(configDir, config); err != nil {
		return "", err
	}
	if err := os.Mkdir(filepath.Join(configDir, "screenshots"), 0700); err != nil {
		return "", err
	}
	compressed, err := gzip.NewReader(bytes.NewReader(bundledMPV))
	if err != nil {
		return "", err
	}
	defer compressed.Close()
	file, err := os.OpenFile(filepath.Join(staging, "mpv.exe"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(file, compressed)
	closeErr := file.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err := os.Rename(staging, destination); err != nil {
		// A second app instance can finish installing the same bundle first.
		if info, statErr := os.Stat(executable); statErr != nil || !info.Mode().IsRegular() {
			return "", err
		}
	}
	return executable, nil
}

func prepareUpscalingNoticeScript() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(cacheDir, "UltimateAnime", "scripts")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	hash := sha256.Sum256(upscalingNoticeScript)
	path := filepath.Join(root, fmt.Sprintf("upscaling-notice-%x.lua", hash[:8]))
	if contents, err := os.ReadFile(path); err == nil && bytes.Equal(contents, upscalingNoticeScript) {
		return path, nil
	}
	staging, err := os.CreateTemp(root, ".upscaling-notice-")
	if err != nil {
		return "", err
	}
	defer os.Remove(staging.Name())
	if _, err := staging.Write(upscalingNoticeScript); err != nil {
		staging.Close()
		return "", err
	}
	if err := staging.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(staging.Name(), path); err != nil {
		if contents, readErr := os.ReadFile(path); readErr == nil && bytes.Equal(contents, upscalingNoticeScript) {
			return path, nil
		}
		return "", err
	}
	return path, nil
}

func prepareMPVLogFile() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(cacheDir, "UltimateAnime", "logs")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(root, "mpv-playback-*.log")
	if err != nil {
		return "", err
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}
