//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/maksym-t-dev/port-kill/frontend"
	"github.com/maksym-t-dev/port-kill/internal/bridge"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

const (
	popoverWindowClass = "webview"
	popoverWindowTitle = "PortKill"

	popoverBaseWidth       = 520
	popoverBaseHeight      = 580
	popoverCollapsedHeight = 50
	popoverMarginPx        = 12
	popoverHotkeyID        = 1
	deactivateGuardMs      = 150 * time.Millisecond
	trayToggleGuardMs      = 220 * time.Millisecond

	gwlStyle    = -16
	gwlExStyle  = -20
	gwlpWndProc = -4

	wsPopup        uint32 = 0x80000000
	wsClipChildren uint32 = 0x02000000
	wsExTopmost    uint32 = 0x00000008
	wsExToolWindow uint32 = 0x00000080

	swHide = 0
	swShow = 5

	swpNoActivate   uintptr = 0x0010
	swpFrameChanged uintptr = 0x0020

	hwndTopmost = ^uintptr(0) // (HWND)-1

	wmDestroy       uintptr = 0x0002
	wmActivate      uintptr = 0x0006
	wmClose         uintptr = 0x0010
	wmNCLButtonDown uintptr = 0x00A1
	wmHotkey        uintptr = 0x0312
	wmApp           uintptr = 0x8000

	htCaption uintptr = 2

	showPopoverMessageName = "PortKillTray_ShowPopover_v1"

	waInactive uint16 = 0

	spiGetWorkArea          uintptr = 0x0030
	smCxScreen              uintptr = 0
	smCyScreen              uintptr = 1
	monitorDefaultToNearest uintptr = 2
	mdtEffectiveDPI         uintptr = 0

	dwmwaUseImmersiveDarkMode   uintptr = 20
	dwmwaWindowCornerPreference uintptr = 33
	dwmwcpRound                 uint32  = 2

	whCBT         = 5
	hcbtCreateWnd = 3

	dpiAwarenessPerMonitorV2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")
	shcore = windows.NewLazySystemDLL("shcore.dll")

	procShowWindow                = user32.NewProc("ShowWindow")
	procSetWindowPos              = user32.NewProc("SetWindowPos")
	procSetForegroundWindow       = user32.NewProc("SetForegroundWindow")
	procSetFocus                  = user32.NewProc("SetFocus")
	procDestroyWindow             = user32.NewProc("DestroyWindow")
	procDefWindowProcW            = user32.NewProc("DefWindowProcW")
	procCallWindowProcW           = user32.NewProc("CallWindowProcW")
	procSetWindowLongPtrW         = user32.NewProc("SetWindowLongPtrW")
	procSetWindowLongW            = user32.NewProc("SetWindowLongW")
	procGetDpiForWindow           = user32.NewProc("GetDpiForWindow")
	procSystemParametersInfoW     = user32.NewProc("SystemParametersInfoW")
	procGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	procGetCursorPos              = user32.NewProc("GetCursorPos")
	procGetWindowRect             = user32.NewProc("GetWindowRect")
	procReleaseCapture            = user32.NewProc("ReleaseCapture")
	procMonitorFromPoint          = user32.NewProc("MonitorFromPoint")
	procMonitorFromRect           = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW           = user32.NewProc("GetMonitorInfoW")
	procFindWindowW               = user32.NewProc("FindWindowW")
	procPostMessageW              = user32.NewProc("PostMessageW")
	procGetWindowThreadProcessId  = user32.NewProc("GetWindowThreadProcessId")
	procAllowSetForegroundWindow  = user32.NewProc("AllowSetForegroundWindow")
	procSetWindowsHookExW         = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx       = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx            = user32.NewProc("CallNextHookEx")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procRegisterWindowMessageW    = user32.NewProc("RegisterWindowMessageW")
	procDwmSetWindowAttribute     = dwmapi.NewProc("DwmSetWindowAttribute")
	procGetDpiForMonitor          = shcore.NewProc("GetDpiForMonitor")
)

type point struct {
	X int32
	Y int32
}

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

type createStructW struct {
	lpCreateParams uintptr
	hInstance      uintptr
	hMenu          uintptr
	hwndParent     uintptr
	cy             int32
	cx             int32
	y              int32
	x              int32
	style          uint32
	lpszName       uintptr
	lpszClass      uintptr
	dwExStyle      uint32
}

type cbtCreateWnd struct {
	lpcs            uintptr
	hwndInsertAfter uintptr
}

var (
	popoverMapMu sync.RWMutex
	popoverMap   = make(map[windows.HWND]*Popover)

	subclassCallbackOnce sync.Once
	subclassCallbackAddr uintptr

	cbtCallbackOnce sync.Once
	cbtCallbackAddr uintptr

	showPopoverMsgOnce sync.Once
	showPopoverMsgID   uintptr
)

func showPopoverMsg() uintptr {
	showPopoverMsgOnce.Do(func() {
		showPopoverMsgID = wmApp + 1
		if procRegisterWindowMessageW.Find() == nil {
			if namePtr, err := windows.UTF16PtrFromString(showPopoverMessageName); err == nil {
				if id, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(namePtr))); id != 0 {
					showPopoverMsgID = id
				}
			}
		}
	})
	return showPopoverMsgID
}

const webView2SecurityInitScript = `(function() {
  var bindings = [
    "pkListPorts",
    "pkKillPort",
    "pkGetSettings",
    "pkSaveSettings",
    "pkGetAppInfo",
    "pkOpenTUI",
    "pkHideWindow",
    "pkSetPinned",
    "pkSetCollapsed",
    "pkStartDrag",
    "pkOpenURL",
    "pkOpenFolder"
  ];
  if (window !== window.top || location.href !== "about:blank") {
    for (var i = 0; i < bindings.length; i++) {
      try { delete window[bindings[i]]; } catch (_) {}
    }
    try { delete window._rpc; } catch (_) {}
    try { delete window.external; } catch (_) {}
    try { window.stop(); } catch (_) {}
    return;
  }
  try {
    Object.defineProperty(window, "open", {
      value: function() { return null; },
      writable: false,
      configurable: false
    });
  } catch (_) {}
  var blockEvent = function(e) {
    e.preventDefault();
    e.stopPropagation();
  };
  document.addEventListener("dragover", blockEvent, true);
  document.addEventListener("drop", blockEvent, true);
  document.addEventListener("click", function(e) {
    var target = e.target;
    while (target && target !== document) {
      if (target.tagName && target.tagName.toLowerCase() === "a" && target.hasAttribute("href")) {
        e.preventDefault();
        e.stopPropagation();
        return;
      }
      target = target.parentNode;
    }
  }, true);
  for (var j = 0; j < bindings.length; j++) {
    var name = bindings[j];
    if (Object.prototype.hasOwnProperty.call(window, name)) {
      try {
        Object.defineProperty(window, name, {
          value: window[name],
          writable: false,
          configurable: false
        });
      } catch (_) {}
    }
  }
})();`

// Popover hosts the frameless WebView2 UI positioned near the Windows system tray.
type Popover struct {
	w            webview2.WebView
	hwnd         windows.HWND
	uiThreadID   uint32
	origWndProc  uintptr
	tempCacheDir string

	closed      atomic.Bool
	closedOnce  sync.Once
	closedCh    chan struct{}
	destroyOnce sync.Once
	dispatchFn  func(func()) // optional test seam; defaults to p.w.Dispatch

	mu                    sync.Mutex
	visible               bool
	pinned                bool
	collapsed             bool
	userPositioned        bool
	lastShownAt           time.Time
	lastDeactivatedHideAt time.Time
	hotkeySpec            HotkeySpec
	hasHotkey             bool
}

// EnablePerMonitorDPIAwareness configures Per-Monitor V2 DPI awareness for the process.
func EnablePerMonitorDPIAwareness() {
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		_, _, _ = procSetProcessDpiAwarenessCtx.Call(dpiAwarenessPerMonitorV2)
	}
}

// NewPopover initializes the WebView2 host window on the caller's locked OS thread,
// binds the bridge RPC functions, loads frontend.IndexHTML, and configures Win32
// popup/topmost/rounded-corner styling. The window starts hidden.
func NewPopover(b *bridge.Bridge) (*Popover, error) {
	if b == nil {
		return nil, errors.New("bridge cannot be nil")
	}

	var cacheDir string
	var tempCacheDir string
	cacheBase, err := os.UserCacheDir()
	if err != nil {
		tempDir, mkErr := os.MkdirTemp("", "portkill-webview2-*")
		if mkErr != nil {
			return nil, fmt.Errorf("create temp webview2 cache directory: %w", mkErr)
		}
		cacheDir = tempDir
		tempCacheDir = tempDir
	} else {
		cacheDir = filepath.Join(cacheBase, "portkill", "webview2")
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			return nil, fmt.Errorf("create webview2 cache directory: %w", err)
		}
	}
	cleanupTempCache := tempCacheDir != ""
	defer func() {
		if cleanupTempCache {
			_ = os.RemoveAll(tempCacheDir)
		}
	}()

	uiThreadID := windows.GetCurrentThreadId()

	// Hook window creation briefly on this thread so go-webview2's host window is
	// created as a hidden-from-taskbar popup off-screen and never flashes on startup.
	cbtHook, _, _ := procSetWindowsHookExW.Call(
		whCBT,
		getCBTCallback(),
		0,
		uintptr(uiThreadID),
	)

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  cacheDir,
		AutoFocus: true,
		Debug:     false,
		WindowOptions: webview2.WindowOptions{
			Title:  popoverWindowTitle,
			Width:  popoverBaseWidth,
			Height: popoverBaseHeight,
		},
	})

	if cbtHook != 0 {
		_, _, _ = procUnhookWindowsHookEx.Call(cbtHook)
	}

	if w == nil {
		return nil, errors.New("failed to initialize WebView2 runtime")
	}

	hwnd := windows.HWND(uintptr(w.Window()))
	if hwnd == 0 {
		w.Destroy()
		return nil, errors.New("WebView2 returned null window handle")
	}

	// Keep the popover hidden until explicitly opened by tray click or hotkey.
	showWindow(hwnd, swHide)

	// Enforce frameless topmost toolwindow styles and Windows 11 rounded corners.
	setWindowLongPtrW(hwnd, gwlStyle, uintptr(wsPopup|wsClipChildren))
	setWindowLongPtrW(hwnd, gwlExStyle, uintptr(wsExToolWindow|wsExTopmost))
	applyDWMStyling(hwnd)
	PositionNearTray(hwnd)

	p := &Popover{
		w:            w,
		hwnd:         hwnd,
		uiThreadID:   uiThreadID,
		tempCacheDir: tempCacheDir,
		closedCh:     make(chan struct{}),
	}

	registerPopover(hwnd, p)
	p.origWndProc = setWindowLongPtrW(hwnd, gwlpWndProc, getSubclassCallback())

	if err := bindBridge(w, b); err != nil {
		p.markClosed()
		if p.origWndProc != 0 {
			setWindowLongPtrW(hwnd, gwlpWndProc, p.origWndProc)
		}
		unregisterPopover(hwnd)
		w.Destroy()
		return nil, err
	}

	w.Init(webView2SecurityInitScript)
	w.SetHtml(frontend.IndexHTML)
	cleanupTempCache = false
	return p, nil
}

func bindBridge(w webview2.WebView, b *bridge.Bridge) error {
	bindings := []struct {
		name string
		fn   interface{}
	}{
		{"pkListPorts", b.ListPorts},
		{"pkKillPort", b.KillPort},
		{"pkGetSettings", b.GetSettings},
		{"pkSaveSettings", b.SaveSettings},
		{"pkGetAppInfo", b.GetAppInfo},
		{"pkOpenTUI", b.OpenTUI},
		{"pkHideWindow", b.HideWindow},
		{"pkSetPinned", b.SetPinned},
		{"pkSetCollapsed", b.SetCollapsed},
		{"pkStartDrag", b.StartDrag},
		{"pkOpenURL", b.OpenURL},
		{"pkOpenFolder", b.OpenFolder},
	}
	for _, entry := range bindings {
		if err := w.Bind(entry.name, entry.fn); err != nil {
			return fmt.Errorf("bind %s: %w", entry.name, err)
		}
	}
	return nil
}

// Run starts the WebView2 Win32 message loop on the current thread and blocks until Quit.
func (p *Popover) Run() {
	defer p.Destroy()
	p.w.Run()
}

// Destroy releases the underlying WebView2 host window. Safe to call multiple times.
func (p *Popover) Destroy() {
	if p == nil {
		return
	}
	p.markClosed()
	p.destroyOnce.Do(func() {
		if p.w != nil {
			p.w.Destroy()
		}
		if p.tempCacheDir != "" {
			_ = os.RemoveAll(p.tempCacheDir)
		}
	})
}

// Show displays and focuses the popover positioned above the system tray.
func (p *Popover) Show() {
	p.runOnUI(func() {
		p.showOnUIThread()
	})
}

// Hide hides the popover window.
func (p *Popover) Hide() {
	p.runOnUI(func() {
		p.hideOnUIThread()
	})
}

// Toggle shows the popover if hidden, or hides it if visible.
func (p *Popover) Toggle() {
	p.runOnUI(func() {
		p.toggleOnUIThread()
	})
}

// ToggleFromTray toggles visibility while avoiding immediate reopen if clicking the
// tray icon just dismissed an active popover via WM_ACTIVATE(WA_INACTIVE).
func (p *Popover) ToggleFromTray() {
	p.runOnUI(func() {
		p.mu.Lock()
		vis := p.visible
		recentlyDeactivated := !vis && time.Since(p.lastDeactivatedHideAt) < trayToggleGuardMs
		p.mu.Unlock()

		if recentlyDeactivated {
			return
		}
		if vis {
			p.hideOnUIThread()
		} else {
			p.showOnUIThread()
		}
	})
}

// ApplyHotkey parses and registers (or clears) the global hotkey on the popover HWND.
func (p *Popover) ApplyHotkey(hotkey string) error {
	spec, enabled, err := ParseHotkey(hotkey)
	if err != nil {
		return err
	}
	if p == nil || p.closed.Load() {
		return errors.New("popover window is closed")
	}

	if windows.GetCurrentThreadId() == p.uiThreadID {
		return p.applyHotkeyOnUIThread(spec, enabled)
	}

	dispatch := p.dispatchFn
	if dispatch == nil {
		if p.w == nil {
			return errors.New("popover window is closed")
		}
		dispatch = p.w.Dispatch
	}

	done := make(chan error, 1)
	dispatch(func() {
		if p.closed.Load() {
			done <- errors.New("popover window is closed")
			return
		}
		done <- p.applyHotkeyOnUIThread(spec, enabled)
	})

	if p.closedCh == nil {
		return <-done
	}

	select {
	case err := <-done:
		return err
	case <-p.closedCh:
		return errors.New("popover window is closed")
	}
}

// Quit unregisters any active hotkey and destroys the popover window to exit Run.
func (p *Popover) Quit() {
	if p == nil || p.markClosed() {
		return
	}
	p.runOnUIForce(func() {
		p.mu.Lock()
		hadHotkey := p.hasHotkey
		p.hasHotkey = false
		p.hotkeySpec = HotkeySpec{}
		p.mu.Unlock()

		if hadHotkey {
			_ = UnregisterWindowHotkey(p.hwnd, popoverHotkeyID)
		}
		p.destroyOnce.Do(func() {
			if p.w != nil {
				p.w.Destroy()
			}
			if p.tempCacheDir != "" {
				_ = os.RemoveAll(p.tempCacheDir)
			}
		})
	})
}

func (p *Popover) markClosed() bool {
	already := p.closed.Swap(true)
	p.closedOnce.Do(func() {
		if p.closedCh != nil {
			close(p.closedCh)
		}
	})
	return already
}

func (p *Popover) runOnUI(fn func()) {
	if p == nil || p.closed.Load() {
		return
	}
	p.runOnUIForce(func() {
		if p.closed.Load() {
			return
		}
		fn()
	})
}

func (p *Popover) runOnUIForce(fn func()) {
	if windows.GetCurrentThreadId() == p.uiThreadID {
		fn()
		return
	}
	if p.dispatchFn != nil {
		p.dispatchFn(fn)
		return
	}
	if p.w != nil {
		p.w.Dispatch(fn)
	}
}

func (p *Popover) showOnUIThread() {
	p.mu.Lock()
	p.lastShownAt = time.Now()
	p.visible = true
	userPos := p.userPositioned
	collapsed := p.collapsed
	p.mu.Unlock()

	if !userPos {
		positionNearTray(p.hwnd, collapsed)
	}
	if p.hwnd != 0 {
		showWindow(p.hwnd, swShow)
		_, _, _ = procSetForegroundWindow.Call(uintptr(p.hwnd))
		_, _, _ = procSetFocus.Call(uintptr(p.hwnd))
	}
	if p.w != nil {
		p.w.Eval("window.dispatchEvent(new CustomEvent('portkill:shown'))")
	}
}

func (p *Popover) hideOnUIThread() {
	p.mu.Lock()
	p.visible = false
	if !p.pinned {
		p.userPositioned = false
	}
	p.mu.Unlock()

	if p.hwnd != 0 {
		showWindow(p.hwnd, swHide)
	}
	if p.w != nil {
		p.w.Eval("window.dispatchEvent(new CustomEvent('portkill:hidden'))")
	}
}

func (p *Popover) toggleOnUIThread() {
	p.mu.Lock()
	vis := p.visible
	p.mu.Unlock()

	if vis {
		p.hideOnUIThread()
	} else {
		p.showOnUIThread()
	}
}

// SetPinned pins or unpins the popover window on top of all windows.
func (p *Popover) SetPinned(pinned bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.pinned = pinned
	if !pinned && !p.visible {
		p.userPositioned = false
	}
	p.mu.Unlock()
}

// StartDrag initiates a native Win32 caption drag move-loop from the current cursor position.
func (p *Popover) StartDrag() {
	if p == nil || p.closed.Load() {
		return
	}
	p.runOnUI(func() {
		if p.hwnd == 0 {
			return
		}
		p.mu.Lock()
		if !p.visible {
			p.mu.Unlock()
			return
		}
		p.userPositioned = true
		p.mu.Unlock()

		var pt point
		if r1, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r1 == 0 {
			return
		}
		lp := uintptr(uint32(uint16(pt.X)) | (uint32(uint16(pt.Y)) << 16))
		_, _, _ = procReleaseCapture.Call()
		_, _, _ = procPostMessageW.Call(uintptr(p.hwnd), wmNCLButtonDown, htCaption, lp)
	})
}

// SetCollapsed resizes the popover window to a compact header bar or full height.
func (p *Popover) SetCollapsed(collapsed bool) {
	if p == nil || p.closed.Load() {
		return
	}
	p.mu.Lock()
	p.collapsed = collapsed
	p.mu.Unlock()
	p.runOnUI(func() {
		p.mu.Lock()
		userPositioned := p.userPositioned
		currentCollapsed := p.collapsed
		p.mu.Unlock()
		if p.hwnd == 0 {
			return
		}

		var current rect
		hasCurrent := false
		if userPositioned && procGetWindowRect.Find() == nil {
			if r1, _, _ := procGetWindowRect.Call(uintptr(p.hwnd), uintptr(unsafe.Pointer(&current))); r1 != 0 {
				hasCurrent = true
			}
		}

		var work rect
		var hMon uintptr
		if hasCurrent {
			work, hMon = getWorkAreaForRect(current)
		} else {
			work, hMon = getWorkAreaForCursor()
		}
		dpi := getDpiForMonitorOrWindow(hMon, p.hwnd)
		x, y, width, height := computeWindowBoundsForCollapse(current, hasCurrent, userPositioned, work, dpi, currentCollapsed)
		_, _, _ = procSetWindowPos.Call(
			uintptr(p.hwnd),
			hwndTopmost,
			uintptr(x),
			uintptr(y),
			uintptr(width),
			uintptr(height),
			swpNoActivate|swpFrameChanged,
		)
	})
}

func (p *Popover) shouldHideOnDeactivate() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.visible || p.pinned {
		return false
	}
	return time.Since(p.lastShownAt) >= deactivateGuardMs
}

func (p *Popover) markDeactivatedHide() {
	p.mu.Lock()
	p.lastDeactivatedHideAt = time.Now()
	p.mu.Unlock()
}

func (p *Popover) applyHotkeyOnUIThread(spec HotkeySpec, enabled bool) error {
	p.mu.Lock()
	oldSpec := p.hotkeySpec
	hadOld := p.hasHotkey
	p.mu.Unlock()

	if hadOld {
		_ = UnregisterWindowHotkey(p.hwnd, popoverHotkeyID)
	}

	if !enabled {
		p.mu.Lock()
		p.hasHotkey = false
		p.hotkeySpec = HotkeySpec{}
		p.mu.Unlock()
		return nil
	}

	if err := RegisterWindowHotkey(p.hwnd, popoverHotkeyID, spec); err != nil {
		if hadOld {
			if restoreErr := RegisterWindowHotkey(p.hwnd, popoverHotkeyID, oldSpec); restoreErr != nil {
				p.mu.Lock()
				p.hasHotkey = false
				p.hotkeySpec = HotkeySpec{}
				p.mu.Unlock()
			}
		}
		return err
	}

	p.mu.Lock()
	p.hasHotkey = true
	p.hotkeySpec = spec
	p.mu.Unlock()
	return nil
}

// PositionNearTray sizes hwnd to DPI-scaled 520x580 and places it in the bottom-right
// corner of the work area on the monitor containing the cursor/tray (falling back to
// SPI_GETWORKAREA), with a 12px margin above the taskbar.
func PositionNearTray(hwnd windows.HWND) {
	positionNearTray(hwnd, false)
}

func positionNearTray(hwnd windows.HWND, collapsed bool) {
	if hwnd == 0 {
		return
	}

	work, hMon := getWorkAreaForCursor()
	dpi := getDpiForMonitorOrWindow(hMon, hwnd)
	x, y, width, height := computeWindowBoundsForCollapse(rect{}, false, false, work, dpi, collapsed)

	_, _, _ = procSetWindowPos.Call(
		uintptr(hwnd),
		hwndTopmost,
		uintptr(x),
		uintptr(y),
		uintptr(width),
		uintptr(height),
		swpNoActivate|swpFrameChanged,
	)
}

func getWorkAreaForCursor() (rect, uintptr) {
	if procGetCursorPos.Find() == nil && procGetMonitorInfoW.Find() == nil {
		var pt point
		if r1, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r1 != 0 {
			if hMon := monitorFromPoint(pt, monitorDefaultToNearest); hMon != 0 {
				var mi monitorInfo
				mi.CbSize = uint32(unsafe.Sizeof(mi))
				if ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
					if mi.RcWork.Right > mi.RcWork.Left && mi.RcWork.Bottom > mi.RcWork.Top {
						return mi.RcWork, hMon
					}
				}
			}
		}
	}

	var work rect
	r1, _, _ := procSystemParametersInfoW.Call(
		spiGetWorkArea,
		0,
		uintptr(unsafe.Pointer(&work)),
		0,
	)
	if r1 != 0 && work.Right > work.Left && work.Bottom > work.Top {
		return work, 0
	}

	cx, _, _ := procGetSystemMetrics.Call(smCxScreen)
	cy, _, _ := procGetSystemMetrics.Call(smCyScreen)
	return rect{Left: 0, Top: 0, Right: int32(cx), Bottom: int32(cy)}, 0
}

func getWorkAreaForRect(rc rect) (rect, uintptr) {
	if procMonitorFromRect.Find() == nil && procGetMonitorInfoW.Find() == nil {
		hMon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&rc)), monitorDefaultToNearest)
		if hMon != 0 {
			var mi monitorInfo
			mi.CbSize = uint32(unsafe.Sizeof(mi))
			if ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
				if mi.RcWork.Right > mi.RcWork.Left && mi.RcWork.Bottom > mi.RcWork.Top {
					return mi.RcWork, hMon
				}
			}
		}
	}
	return getWorkAreaForCursor()
}

func monitorFromPoint(pt point, flags uintptr) uintptr {
	if procMonitorFromPoint.Find() != nil {
		return 0
	}
	if unsafe.Sizeof(uintptr(0)) == 8 {
		// On 64-bit Windows, POINT (8 bytes) is passed by value in a single register.
		packed := uint64(uint32(pt.X)) | (uint64(uint32(pt.Y)) << 32)
		hMon, _, _ := procMonitorFromPoint.Call(uintptr(packed), flags)
		return hMon
	}
	hMon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(pt.X)), uintptr(uint32(pt.Y)), flags)
	return hMon
}

func computePopoverBounds(work rect, dpi uint32) (x, y, width, height int32) {
	return computeWindowBoundsForCollapse(rect{}, false, false, work, dpi, false)
}

func computeWindowBoundsForCollapse(current rect, hasCurrent bool, userPositioned bool, work rect, dpi uint32, collapsed bool) (x, y, width, height int32) {
	if dpi == 0 {
		dpi = 96
	}
	baseHeight := popoverBaseHeight
	if collapsed {
		baseHeight = popoverCollapsedHeight
	}
	width = int32(popoverBaseWidth * int(dpi) / 96)
	height = int32(baseHeight * int(dpi) / 96)
	margin := int32(popoverMarginPx * int(dpi) / 96)

	maxW := (work.Right - work.Left) - 2*margin
	maxH := (work.Bottom - work.Top) - 2*margin
	if maxW > 0 && width > maxW {
		width = maxW
	}
	if maxH > 0 && height > maxH {
		height = maxH
	}

	if userPositioned && hasCurrent {
		x = current.Left
		y = current.Top
		minX := work.Left
		maxX := work.Right - width
		if maxX < minX {
			x = minX
		} else if x < minX {
			x = minX
		} else if x > maxX {
			x = maxX
		}

		minY := work.Top
		maxY := work.Bottom - height
		if maxY < minY {
			y = minY
		} else if y < minY {
			y = minY
		} else if y > maxY {
			y = maxY
		}
		return x, y, width, height
	}

	x = work.Right - width - margin
	y = work.Bottom - height - margin
	if x < work.Left+margin {
		x = work.Left + margin
	}
	if y < work.Top+margin {
		y = work.Top + margin
	}
	return x, y, width, height
}

func getDpiForMonitorOrWindow(hMon uintptr, hwnd windows.HWND) uint32 {
	if hMon != 0 && procGetDpiForMonitor.Find() == nil {
		var dpiX, dpiY uint32
		hr, _, _ := procGetDpiForMonitor.Call(
			hMon,
			mdtEffectiveDPI,
			uintptr(unsafe.Pointer(&dpiX)),
			uintptr(unsafe.Pointer(&dpiY)),
		)
		if hr == 0 && dpiX != 0 {
			return dpiX
		}
	}
	return getDpiForWindow(hwnd)
}

func getDpiForWindow(hwnd windows.HWND) uint32 {
	if procGetDpiForWindow.Find() == nil {
		dpi, _, _ := procGetDpiForWindow.Call(uintptr(hwnd))
		if dpi != 0 {
			return uint32(dpi)
		}
	}
	return 96
}

func applyDWMStyling(hwnd windows.HWND) {
	if procDwmSetWindowAttribute.Find() != nil {
		return
	}
	darkMode := uint32(1)
	_, _, _ = procDwmSetWindowAttribute.Call(
		uintptr(hwnd),
		dwmwaUseImmersiveDarkMode,
		uintptr(unsafe.Pointer(&darkMode)),
		unsafe.Sizeof(darkMode),
	)
	cornerPref := dwmwcpRound
	_, _, _ = procDwmSetWindowAttribute.Call(
		uintptr(hwnd),
		dwmwaWindowCornerPreference,
		uintptr(unsafe.Pointer(&cornerPref)),
		unsafe.Sizeof(cornerPref),
	)
}

func showWindow(hwnd windows.HWND, cmd int) {
	_, _, _ = procShowWindow.Call(uintptr(hwnd), uintptr(cmd))
}

func setWindowLongPtrW(hwnd windows.HWND, index int, value uintptr) uintptr {
	if procSetWindowLongPtrW.Find() == nil {
		r1, _, _ := procSetWindowLongPtrW.Call(uintptr(hwnd), uintptr(index), value)
		return r1
	}
	r1, _, _ := procSetWindowLongW.Call(uintptr(hwnd), uintptr(index), value)
	return r1
}

func getSubclassCallback() uintptr {
	subclassCallbackOnce.Do(func() {
		subclassCallbackAddr = windows.NewCallback(subclassWndProc)
	})
	return subclassCallbackAddr
}

func getCBTCallback() uintptr {
	cbtCallbackOnce.Do(func() {
		cbtCallbackAddr = windows.NewCallback(cbtHookProc)
	})
	return cbtCallbackAddr
}

func cbtHookProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(nCode) == hcbtCreateWnd && lParam != 0 {
		proc := windows.CurrentProcess()
		var cbt cbtCreateWnd
		if err := windows.ReadProcessMemory(
			proc,
			lParam,
			(*byte)(unsafe.Pointer(&cbt)),
			unsafe.Sizeof(cbt),
			nil,
		); err == nil && cbt.lpcs != 0 {
			var cs createStructW
			if err := windows.ReadProcessMemory(
				proc,
				cbt.lpcs,
				(*byte)(unsafe.Pointer(&cs)),
				unsafe.Sizeof(cs),
				nil,
			); err == nil && cs.hwndParent == 0 && cs.lpszClass > 0xFFFF {
				var classBuf [8]uint16
				if err := windows.ReadProcessMemory(
					proc,
					cs.lpszClass,
					(*byte)(unsafe.Pointer(&classBuf[0])),
					unsafe.Sizeof(classBuf),
					nil,
				); err == nil && windows.UTF16ToString(classBuf[:]) == popoverWindowClass {
					cs.style = wsPopup | wsClipChildren
					cs.dwExStyle = wsExToolWindow | wsExTopmost
					cs.x = -32000
					cs.y = -32000
					_ = windows.WriteProcessMemory(
						proc,
						cbt.lpcs,
						(*byte)(unsafe.Pointer(&cs)),
						unsafe.Sizeof(cs),
						nil,
					)
				}
			}
		}
	}
	r1, _, _ := procCallNextHookEx.Call(0, nCode, wParam, lParam)
	return r1
}

func subclassWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	whwnd := windows.HWND(hwnd)
	p := lookupPopover(whwnd)
	if p == nil {
		r1, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r1
	}

	switch msg {
	case wmClose:
		if !p.closed.Load() {
			p.hideOnUIThread()
			return 0
		}

	case showPopoverMsg():
		if !p.closed.Load() {
			p.showOnUIThread()
		}
		return 0

	case wmActivate:
		if uint16(wp&0xFFFF) == waInactive && p.shouldHideOnDeactivate() {
			p.markDeactivatedHide()
			p.hideOnUIThread()
		}

	case wmHotkey:
		if int(wp) == popoverHotkeyID {
			p.toggleOnUIThread()
			return 0
		}

	case wmDestroy:
		p.markClosed()
		p.mu.Lock()
		hadHotkey := p.hasHotkey
		p.hasHotkey = false
		p.hotkeySpec = HotkeySpec{}
		p.mu.Unlock()
		if hadHotkey {
			_ = UnregisterWindowHotkey(whwnd, popoverHotkeyID)
		}
		orig := p.origWndProc
		if orig != 0 {
			setWindowLongPtrW(whwnd, gwlpWndProc, orig)
		}
		unregisterPopover(whwnd)
		if orig != 0 {
			r1, _, _ := procCallWindowProcW.Call(orig, hwnd, msg, wp, lp)
			return r1
		}
		r1, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r1
	}

	if p.origWndProc != 0 {
		r1, _, _ := procCallWindowProcW.Call(p.origWndProc, hwnd, msg, wp, lp)
		return r1
	}
	r1, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r1
}

func registerPopover(hwnd windows.HWND, p *Popover) {
	popoverMapMu.Lock()
	popoverMap[hwnd] = p
	popoverMapMu.Unlock()
}

func unregisterPopover(hwnd windows.HWND) {
	popoverMapMu.Lock()
	delete(popoverMap, hwnd)
	popoverMapMu.Unlock()
}

func lookupPopover(hwnd windows.HWND) *Popover {
	popoverMapMu.RLock()
	p := popoverMap[hwnd]
	popoverMapMu.RUnlock()
	return p
}
