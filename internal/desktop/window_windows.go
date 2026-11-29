//go:build windows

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

	"portkill/frontend"
	"portkill/internal/bridge"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

const (
	popoverBaseWidth  = 440
	popoverBaseHeight = 580
	popoverMarginPx   = 12
	popoverHotkeyID   = 1
	deactivateGuardMs = 150 * time.Millisecond
	trayToggleGuardMs = 220 * time.Millisecond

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

	wmDestroy  uintptr = 0x0002
	wmActivate uintptr = 0x0006
	wmClose    uintptr = 0x0010
	wmHotkey   uintptr = 0x0312

	waInactive uint16 = 0

	spiGetWorkArea uintptr = 0x0030
	smCxScreen     uintptr = 0
	smCyScreen     uintptr = 1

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

	procShowWindow                  = user32.NewProc("ShowWindow")
	procSetWindowPos                = user32.NewProc("SetWindowPos")
	procSetForegroundWindow         = user32.NewProc("SetForegroundWindow")
	procSetFocus                    = user32.NewProc("SetFocus")
	procDestroyWindow               = user32.NewProc("DestroyWindow")
	procDefWindowProcW              = user32.NewProc("DefWindowProcW")
	procCallWindowProcW             = user32.NewProc("CallWindowProcW")
	procSetWindowLongPtrW           = user32.NewProc("SetWindowLongPtrW")
	procSetWindowLongW              = user32.NewProc("SetWindowLongW")
	procGetDpiForWindow             = user32.NewProc("GetDpiForWindow")
	procSystemParametersInfoW       = user32.NewProc("SystemParametersInfoW")
	procGetSystemMetrics            = user32.NewProc("GetSystemMetrics")
	procSetWindowsHookExW           = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx         = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx              = user32.NewProc("CallNextHookEx")
	procSetProcessDpiAwarenessCtx   = user32.NewProc("SetProcessDpiAwarenessContext")
	procDwmSetWindowAttribute       = dwmapi.NewProc("DwmSetWindowAttribute")
)

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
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
)

// Popover hosts the frameless WebView2 UI positioned near the Windows system tray.
type Popover struct {
	w           webview2.WebView
	hwnd        windows.HWND
	uiThreadID  uint32
	origWndProc uintptr
	closed      atomic.Bool

	mu                    sync.Mutex
	visible               bool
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

	cacheBase, err := os.UserCacheDir()
	if err != nil {
		cacheBase = os.TempDir()
	}
	cacheDir := filepath.Join(cacheBase, "portkill", "webview2")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, fmt.Errorf("create webview2 cache directory: %w", err)
	}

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
			Title:  "PortKill",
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
		w:          w,
		hwnd:       hwnd,
		uiThreadID: uiThreadID,
	}

	registerPopover(hwnd, p)
	p.origWndProc = setWindowLongPtrW(hwnd, gwlpWndProc, getSubclassCallback())

	if err := bindBridge(w, b); err != nil {
		unregisterPopover(hwnd)
		if p.origWndProc != 0 {
			setWindowLongPtrW(hwnd, gwlpWndProc, p.origWndProc)
		}
		_, _, _ = procDestroyWindow.Call(uintptr(hwnd))
		return nil, err
	}

	w.SetHtml(frontend.IndexHTML)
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
		{"pkOpenTUI", b.OpenTUI},
		{"pkHideWindow", b.HideWindow},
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
	p.w.Run()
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
	if p.closed.Load() {
		return errors.New("popover window is closed")
	}

	if windows.GetCurrentThreadId() == p.uiThreadID {
		return p.applyHotkeyOnUIThread(spec, enabled)
	}

	done := make(chan error, 1)
	p.w.Dispatch(func() {
		done <- p.applyHotkeyOnUIThread(spec, enabled)
	})
	return <-done
}

// Quit unregisters any active hotkey and destroys the popover window to exit Run.
func (p *Popover) Quit() {
	if p.closed.Swap(true) {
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
		_, _, _ = procDestroyWindow.Call(uintptr(p.hwnd))
	})
}

func (p *Popover) runOnUI(fn func()) {
	if p.closed.Load() {
		return
	}
	p.runOnUIForce(fn)
}

func (p *Popover) runOnUIForce(fn func()) {
	if windows.GetCurrentThreadId() == p.uiThreadID {
		fn()
		return
	}
	p.w.Dispatch(fn)
}

func (p *Popover) showOnUIThread() {
	p.mu.Lock()
	p.lastShownAt = time.Now()
	p.visible = true
	p.mu.Unlock()

	PositionNearTray(p.hwnd)
	showWindow(p.hwnd, swShow)
	_, _, _ = procSetForegroundWindow.Call(uintptr(p.hwnd))
	_, _, _ = procSetFocus.Call(uintptr(p.hwnd))
	p.w.Eval("window.dispatchEvent(new CustomEvent('portkill:shown'))")
}

func (p *Popover) hideOnUIThread() {
	p.mu.Lock()
	p.visible = false
	p.mu.Unlock()

	showWindow(p.hwnd, swHide)
	p.w.Eval("window.dispatchEvent(new CustomEvent('portkill:hidden'))")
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

func (p *Popover) shouldHideOnDeactivate() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.visible {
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
			_ = RegisterWindowHotkey(p.hwnd, popoverHotkeyID, oldSpec)
		}
		return err
	}

	p.mu.Lock()
	p.hasHotkey = true
	p.hotkeySpec = spec
	p.mu.Unlock()
	return nil
}

// PositionNearTray sizes hwnd to DPI-scaled 440x580 and places it in the bottom-right
// corner of the primary work area with a 12px margin above the taskbar.
func PositionNearTray(hwnd windows.HWND) {
	if hwnd == 0 {
		return
	}

	dpi := getDpiForWindow(hwnd)
	width := int32(popoverBaseWidth * int(dpi) / 96)
	height := int32(popoverBaseHeight * int(dpi) / 96)
	margin := int32(popoverMarginPx * int(dpi) / 96)

	var work rect
	r1, _, _ := procSystemParametersInfoW.Call(
		spiGetWorkArea,
		0,
		uintptr(unsafe.Pointer(&work)),
		0,
	)
	if r1 == 0 {
		cx, _, _ := procGetSystemMetrics.Call(smCxScreen)
		cy, _, _ := procGetSystemMetrics.Call(smCyScreen)
		work = rect{Left: 0, Top: 0, Right: int32(cx), Bottom: int32(cy)}
	}

	maxW := (work.Right - work.Left) - 2*margin
	maxH := (work.Bottom - work.Top) - 2*margin
	if maxW > 0 && width > maxW {
		width = maxW
	}
	if maxH > 0 && height > maxH {
		height = maxH
	}

	x := work.Right - width - margin
	y := work.Bottom - height - margin
	if x < work.Left+margin {
		x = work.Left + margin
	}
	if y < work.Top+margin {
		y = work.Top + margin
	}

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
				); err == nil && windows.UTF16ToString(classBuf[:]) == "webview" {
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
		p.hideOnUIThread()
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
		p.closed.Store(true)
		p.mu.Lock()
		hadHotkey := p.hasHotkey
		p.hasHotkey = false
		p.mu.Unlock()
		if hadHotkey {
			_ = UnregisterWindowHotkey(whwnd, popoverHotkeyID)
		}
		orig := p.origWndProc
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
