//go:build windows

package main

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	supportsEmbeddedPlayer = true
	playerToolbarHeight    = 56 // CSS pixels, matched by EmbeddedPlayer.vue.
	wmClose                = 0x0010
	wmTimer                = 0x0113
	gwChild                = 5
)

var (
	playerUser32             = windows.NewLazySystemDLL("user32.dll")
	playerFindWindowEx       = playerUser32.NewProc("FindWindowExW")
	playerGetWindowProcessID = playerUser32.NewProc("GetWindowThreadProcessId")
	playerCreateWindowEx     = playerUser32.NewProc("CreateWindowExW")
	playerDestroyWindow      = playerUser32.NewProc("DestroyWindow")
	playerIsWindow           = playerUser32.NewProc("IsWindow")
	playerGetClientRect      = playerUser32.NewProc("GetClientRect")
	playerSetWindowPos       = playerUser32.NewProc("SetWindowPos")
	playerGetDPI             = playerUser32.NewProc("GetDpiForWindow")
	playerSetThreadDPI       = playerUser32.NewProc("SetThreadDpiAwarenessContext")
	playerSetTimer           = playerUser32.NewProc("SetTimer")
	playerPostMessage        = playerUser32.NewProc("PostMessageW")
	playerGetMessage         = playerUser32.NewProc("GetMessageW")
	playerDispatchMessage    = playerUser32.NewProc("DispatchMessageW")
	playerGetWindow          = playerUser32.NewProc("GetWindow")
	playerIsWindowEnabled    = playerUser32.NewProc("IsWindowEnabled")
	playerEnableWindow       = playerUser32.NewProc("EnableWindow")
)

type windowsPlayerSurface struct {
	hwnd       uintptr
	fullscreen atomic.Bool
}

type surfaceMessage struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
	private uint32
}

func mainPlayerWindow() uintptr {
	class := windows.StringToUTF16Ptr(mainWindowClass)
	var window uintptr
	for {
		window, _, _ = playerFindWindowEx.Call(0, window, uintptr(unsafe.Pointer(class)), 0)
		if window == 0 {
			return 0
		}
		var pid uint32
		playerGetWindowProcessID.Call(window, uintptr(unsafe.Pointer(&pid)))
		if pid == windows.GetCurrentProcessId() {
			return window
		}
	}
}

func createPlayerSurface() (playerSurface, error) {
	parent := mainPlayerWindow()
	if parent == 0 {
		return nil, fmt.Errorf("找不到 UltimateAnime 播放窗口")
	}
	surface := &windowsPlayerSurface{}
	ready := make(chan error, 1)
	go surface.run(parent, ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return surface, nil
}

func (s *windowsPlayerSurface) windowID() uint32 { return uint32(s.hwnd) }

func (s *windowsPlayerSurface) setFullscreen(value bool) { s.fullscreen.Store(value) }

func (s *windowsPlayerSurface) close() { playerPostMessage.Call(s.hwnd, wmClose, 0, 0) }

func (s *windowsPlayerSurface) run(parent uintptr, ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Match the WebView's physical client pixels on mixed-DPI displays.
	previousDPI, _, _ := playerSetThreadDPI.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
	if previousDPI != 0 {
		defer playerSetThreadDPI.Call(previousDPI)
	}
	class := windows.StringToUTF16Ptr("STATIC")
	const windowStyle = 0x40000000 | 0x04000000 | 0x02000000 | 0x00000004 // WS_CHILD | WS_CLIPSIBLINGS | WS_CLIPCHILDREN | SS_BLACKRECT
	hwnd, _, err := playerCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), 0, windowStyle, 0, 0, 1, 1, parent, 0, 0, 0)
	if hwnd == 0 {
		ready <- fmt.Errorf("创建内嵌播放器窗口失败: %w", err)
		return
	}
	s.hwnd = hwnd
	defer playerDestroyWindow.Call(hwnd)
	timer, _, err := playerSetTimer.Call(hwnd, 1, 75, 0)
	if timer == 0 {
		ready <- fmt.Errorf("初始化播放器窗口尺寸更新失败: %w", err)
		return
	}
	var last [3]uintptr
	s.resize(parent, &last)
	ready <- nil
	var message surfaceMessage
	for {
		result, _, _ := playerGetMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) <= 0 || message.hwnd == hwnd && message.message == wmClose {
			return
		}
		if message.hwnd == hwnd && message.message == wmTimer {
			if valid, _, _ := playerIsWindow.Call(parent); valid == 0 {
				return
			}
			s.resize(parent, &last)
			// mpv disables its child in --wid mode. Enable it for the app's
			// playback surface so OSC and input.conf receive mouse and keyboard.
			if child, _, _ := playerGetWindow.Call(hwnd, gwChild); child != 0 {
				if enabled, _, _ := playerIsWindowEnabled.Call(child); enabled == 0 {
					playerEnableWindow.Call(child, 1)
				}
			}
			continue
		}
		playerDispatchMessage.Call(uintptr(unsafe.Pointer(&message)))
	}
}

func (s *windowsPlayerSurface) resize(parent uintptr, last *[3]uintptr) {
	var rect struct{ left, top, right, bottom int32 }
	if ok, _, _ := playerGetClientRect.Call(parent, uintptr(unsafe.Pointer(&rect))); ok == 0 || rect.right <= 0 || rect.bottom <= 0 {
		return
	}
	var top uintptr
	if !s.fullscreen.Load() {
		dpi, _, _ := playerGetDPI.Call(parent)
		top = min((playerToolbarHeight*max(dpi, 96)+48)/96, uintptr(rect.bottom))
	}
	bounds := [3]uintptr{top, uintptr(rect.right), uintptr(rect.bottom) - top}
	if bounds != *last {
		const showWithoutActivating = 0x0010 | 0x0040 // SWP_NOACTIVATE | SWP_SHOWWINDOW
		playerSetWindowPos.Call(s.hwnd, 0, 0, bounds[0], bounds[1], bounds[2], showWithoutActivating)
		*last = bounds
	}
}
