//go:build darwin

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework Carbon -framework QuartzCore
#include <stdlib.h>
#include "cocoa_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/maksym-t-dev/port-kill/frontend"
	"github.com/maksym-t-dev/port-kill/internal/bridge"
)

const (
	deactivateGuardMs = 150 * time.Millisecond
	trayToggleGuardMs = 220 * time.Millisecond
)

// PopoverCallbacks connects menu bar actions on macOS to the desktop host.
type PopoverCallbacks struct {
	OnOpenTUI    func()
	IsAutostart  func() (bool, error)
	OnToggleAuto func(enabled bool) error
	OnQuit       func()
}

// Popover hosts the frameless WKWebView UI and macOS menu bar status item.
type Popover struct {
	host   *C.PKHost
	bridge *bridge.Bridge
	cb     PopoverCallbacks

	hostMu      sync.RWMutex
	rpcSem      chan struct{}
	closed      atomic.Bool
	destroyOnce sync.Once
	quitOnce    sync.Once

	mu                    sync.Mutex
	visible               bool
	pinned                bool
	lastShownAt           time.Time
	lastDeactivatedHideAt time.Time
	hotkeySpec            HotkeySpec
	hasHotkey             bool
}

var (
	activePopoverMu sync.RWMutex
	activePopover   *Popover
)

func setActivePopover(p *Popover) {
	activePopoverMu.Lock()
	activePopover = p
	activePopoverMu.Unlock()
}

func getActivePopover() *Popover {
	activePopoverMu.RLock()
	p := activePopover
	activePopoverMu.RUnlock()
	return p
}

// NewPopover initializes the macOS AppKit status bar item and frameless WKWebView
// popover on the main OS thread. The window starts hidden.
func NewPopover(b *bridge.Bridge, iconPNG []byte, cb PopoverCallbacks) (*Popover, error) {
	if b == nil {
		return nil, errors.New("bridge cannot be nil")
	}

	initialAutostart := C.int(0)
	if cb.IsAutostart != nil {
		if enabled, err := cb.IsAutostart(); err == nil && enabled {
			initialAutostart = 1
		}
	}

	cHTML := C.CString(frontend.IndexHTML)
	defer C.free(unsafe.Pointer(cHTML))

	var iconPtr unsafe.Pointer
	var iconLen C.int
	if len(iconPNG) > 0 {
		iconPtr = unsafe.Pointer(&iconPNG[0])
		iconLen = C.int(len(iconPNG))
	}

	host := C.pk_host_create(cHTML, iconPtr, iconLen, initialAutostart)
	if host == nil {
		return nil, errors.New("failed to initialize macOS WebKit popover host")
	}

	p := &Popover{
		host:   host,
		bridge: b,
		cb:     cb,
		rpcSem: make(chan struct{}, 16),
	}
	setActivePopover(p)
	return p, nil
}

// Run starts the macOS NSApplication event loop on the main thread and blocks until Quit.
func (p *Popover) Run() {
	if p == nil {
		return
	}
	p.hostMu.RLock()
	h := p.host
	p.hostMu.RUnlock()
	if h == nil {
		return
	}
	defer p.Destroy()
	C.pk_host_run(h)
}

// Destroy releases the underlying Cocoa/WebKit resources. Safe to call multiple times.
func (p *Popover) Destroy() {
	if p == nil {
		return
	}
	p.closed.Store(true)
	p.destroyOnce.Do(func() {
		if getActivePopover() == p {
			setActivePopover(nil)
		}
		p.hostMu.Lock()
		h := p.host
		p.host = nil
		p.hostMu.Unlock()
		if h != nil {
			C.pk_host_destroy(h)
		}
	})
}

// Quit stops the NSApplication runloop and unregisters any active hotkey.
func (p *Popover) Quit() {
	if p == nil {
		return
	}
	p.quitOnce.Do(func() {
		p.closed.Store(true)
		p.mu.Lock()
		p.hasHotkey = false
		p.hotkeySpec = HotkeySpec{}
		p.visible = false
		p.mu.Unlock()
		p.hostMu.RLock()
		defer p.hostMu.RUnlock()
		if p.host != nil {
			C.pk_host_quit(p.host)
		}
	})
}

// Show displays and focuses the popover positioned below the macOS menu bar icon.
func (p *Popover) Show() {
	if p == nil || p.closed.Load() {
		return
	}
	p.mu.Lock()
	p.lastShownAt = time.Now()
	p.visible = true
	p.mu.Unlock()

	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if p.closed.Load() || p.host == nil {
		return
	}
	C.pk_host_show(p.host)
}

// Hide hides the popover window.
func (p *Popover) Hide() {
	if p == nil || p.closed.Load() {
		return
	}
	p.mu.Lock()
	p.visible = false
	p.mu.Unlock()

	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if p.closed.Load() || p.host == nil {
		return
	}
	C.pk_host_hide(p.host)
}

// SetPinned pins or unpins the popover window on top of all windows.
// While pinned, clicking outside the popover will not auto-hide it.
func (p *Popover) SetPinned(pinned bool) {
	if p == nil || p.closed.Load() {
		return
	}
	p.mu.Lock()
	p.pinned = pinned
	p.mu.Unlock()

	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if p.closed.Load() || p.host == nil {
		return
	}
	val := C.int(0)
	if pinned {
		val = 1
	}
	C.pk_host_set_pinned(p.host, val)
}

// SetCollapsed collapses or expands the popover window to its compact header bar.
func (p *Popover) SetCollapsed(collapsed bool) {
	if p == nil || p.closed.Load() {
		return
	}
	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if p.closed.Load() || p.host == nil {
		return
	}
	val := C.int(0)
	if collapsed {
		val = 1
	}
	C.pk_host_set_collapsed(p.host, val)
}

// StartDrag begins an interactive native window drag from the current mouse-down event.
func (p *Popover) StartDrag() {
	if p == nil || p.closed.Load() {
		return
	}
	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if p.closed.Load() || p.host == nil {
		return
	}
	C.pk_host_start_drag(p.host)
}

// Toggle shows the popover if hidden, or hides it if visible.
func (p *Popover) Toggle() {
	if p == nil || p.closed.Load() {
		return
	}
	p.mu.Lock()
	vis := p.visible
	p.mu.Unlock()

	if vis {
		p.Hide()
	} else {
		p.Show()
	}
}

// ToggleFromTray toggles visibility while avoiding immediate reopen if clicking
// the menu bar icon just dismissed an active popover via windowDidResignKey.
func (p *Popover) ToggleFromTray() {
	if p == nil || p.closed.Load() {
		return
	}
	p.mu.Lock()
	vis := p.visible
	recentlyDeactivated := !vis && time.Since(p.lastDeactivatedHideAt) < trayToggleGuardMs
	p.mu.Unlock()

	if recentlyDeactivated {
		return
	}
	if vis {
		p.Hide()
	} else {
		p.Show()
	}
}

// UpdateDevCount updates the menu bar icon tooltip with the current active dev port count.
func (p *Popover) UpdateDevCount(count int) {
	if p == nil || p.closed.Load() {
		return
	}
	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if p.closed.Load() || p.host == nil {
		return
	}
	var tip string
	switch count {
	case 0:
		tip = "PortKill — 0 active dev ports"
	case 1:
		tip = "PortKill — 1 active dev port"
	default:
		tip = fmt.Sprintf("PortKill — %d active dev ports", count)
	}
	cTip := C.CString(tip)
	defer C.free(unsafe.Pointer(cTip))
	C.pk_host_set_tooltip(p.host, cTip)
}

// SetAutostartChecked synchronizes the menu bar context menu checkbox with settings changes.
func (p *Popover) SetAutostartChecked(checked bool) {
	if p == nil || p.closed.Load() {
		return
	}
	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if p.closed.Load() || p.host == nil {
		return
	}
	val := C.int(0)
	if checked {
		val = 1
	}
	C.pk_host_set_autostart_checked(p.host, val)
}

// ApplyHotkey parses and registers (or clears) the macOS Carbon global hotkey.
func (p *Popover) ApplyHotkey(hotkey string) error {
	spec, enabled, err := ParseHotkey(hotkey)
	if err != nil {
		return err
	}
	if p == nil || p.closed.Load() {
		return errors.New("popover window is closed")
	}

	p.mu.Lock()
	oldSpec := p.hotkeySpec
	hadOld := p.hasHotkey
	p.mu.Unlock()

	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if p.closed.Load() || p.host == nil {
		return errors.New("popover window is closed")
	}

	if !enabled {
		if hadOld {
			C.pk_host_unregister_hotkey(p.host)
		}
		p.mu.Lock()
		p.hasHotkey = false
		p.hotkeySpec = HotkeySpec{}
		p.mu.Unlock()
		return nil
	}

	status := C.pk_host_register_hotkey(p.host, C.uint32_t(spec.KeyCode), C.uint32_t(spec.Modifiers))
	if status != 0 {
		if hadOld {
			restoreStatus := C.pk_host_register_hotkey(p.host, C.uint32_t(oldSpec.KeyCode), C.uint32_t(oldSpec.Modifiers))
			if restoreStatus != 0 {
				p.mu.Lock()
				p.hasHotkey = false
				p.hotkeySpec = HotkeySpec{}
				p.mu.Unlock()
			}
		}
		return fmt.Errorf("failed to register hotkey %s (OSStatus %d)", spec.Normalized, int(status))
	}

	p.mu.Lock()
	p.hasHotkey = true
	p.hotkeySpec = spec
	p.mu.Unlock()
	return nil
}

func (p *Popover) handleWindowResignKey() {
	p.mu.Lock()
	shouldHide := p.visible && !p.pinned && time.Since(p.lastShownAt) >= deactivateGuardMs
	if shouldHide {
		p.lastDeactivatedHideAt = time.Now()
		p.visible = false
	}
	p.mu.Unlock()

	if !shouldHide {
		return
	}
	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if !p.closed.Load() && p.host != nil {
		C.pk_host_hide(p.host)
	}
}

func (p *Popover) evalJS(script string) {
	if p == nil || p.closed.Load() {
		return
	}
	p.hostMu.RLock()
	defer p.hostMu.RUnlock()
	if p.closed.Load() || p.host == nil {
		return
	}
	cScript := C.CString(script)
	defer C.free(unsafe.Pointer(cScript))
	C.pk_host_eval_js(p.host, cScript)
}

func (p *Popover) resolveJS(reqID int64, val any) {
	payload, err := json.Marshal(val)
	if err != nil {
		p.rejectJS(reqID, err.Error())
		return
	}
	p.evalJS(fmt.Sprintf("window.__pkResolve(%d, %s)", reqID, string(payload)))
}

func (p *Popover) rejectJS(reqID int64, msg string) {
	quoted, _ := json.Marshal(msg)
	p.evalJS(fmt.Sprintf("window.__pkReject(%d, %s)", reqID, string(quoted)))
}

func (p *Popover) handleJSMessage(reqID int64, method, argsJSON string) {
	if p == nil || p.closed.Load() || p.bridge == nil {
		return
	}
	// Perform native window drag synchronously on the AppKit main thread so
	// [NSApp currentEvent] still holds the originating NSEventTypeLeftMouseDown.
	if method == "pkStartDrag" {
		p.bridge.StartDrag()
		p.resolveJS(reqID, nil)
		return
	}
	if p.rpcSem != nil {
		select {
		case p.rpcSem <- struct{}{}:
		default:
			p.rejectJS(reqID, "too many concurrent bridge requests")
			return
		}
	}
	go func() {
		if p.rpcSem != nil {
			defer func() { <-p.rpcSem }()
		}
		var rawArgs []json.RawMessage
		if err := json.Unmarshal([]byte(argsJSON), &rawArgs); err != nil {
			p.rejectJS(reqID, fmt.Sprintf("decode arguments: %v", err))
			return
		}

		switch method {
		case "pkListPorts":
			var tab string
			if len(rawArgs) > 0 {
				if err := json.Unmarshal(rawArgs[0], &tab); err != nil {
					p.rejectJS(reqID, fmt.Sprintf("invalid tab argument: %v", err))
					return
				}
			}
			res, err := p.bridge.ListPorts(tab)
			if err != nil {
				p.rejectJS(reqID, err.Error())
				return
			}
			p.resolveJS(reqID, res)

		case "pkKillPort":
			var pid int32
			var tree bool
			var confirmSensitive bool
			if len(rawArgs) > 0 {
				if err := json.Unmarshal(rawArgs[0], &pid); err != nil {
					p.rejectJS(reqID, fmt.Sprintf("invalid pid argument: %v", err))
					return
				}
			}
			if len(rawArgs) > 1 {
				if err := json.Unmarshal(rawArgs[1], &tree); err != nil {
					p.rejectJS(reqID, fmt.Sprintf("invalid tree argument: %v", err))
					return
				}
			}
			if len(rawArgs) > 2 {
				if err := json.Unmarshal(rawArgs[2], &confirmSensitive); err != nil {
					p.rejectJS(reqID, fmt.Sprintf("invalid confirmSensitive argument: %v", err))
					return
				}
			}
			res, err := p.bridge.KillPort(pid, tree, confirmSensitive)
			if err != nil {
				p.rejectJS(reqID, err.Error())
				return
			}
			p.resolveJS(reqID, res)

		case "pkGetSettings":
			res, err := p.bridge.GetSettings()
			if err != nil {
				p.rejectJS(reqID, err.Error())
				return
			}
			p.resolveJS(reqID, res)

		case "pkSaveSettings":
			var req bridge.SettingsDTO
			if len(rawArgs) > 0 {
				if err := json.Unmarshal(rawArgs[0], &req); err != nil {
					p.rejectJS(reqID, fmt.Sprintf("invalid settings payload: %v", err))
					return
				}
			}
			res, err := p.bridge.SaveSettings(req)
			if err != nil {
				p.rejectJS(reqID, err.Error())
				return
			}
			p.resolveJS(reqID, res)

		case "pkGetAppInfo":
			p.resolveJS(reqID, p.bridge.GetAppInfo())

		case "pkOpenTUI":
			ok, err := p.bridge.OpenTUI()
			if err != nil {
				p.rejectJS(reqID, err.Error())
				return
			}
			p.resolveJS(reqID, ok)

		case "pkHideWindow":
			p.bridge.HideWindow()
			p.resolveJS(reqID, nil)

		case "pkSetPinned":
			var pinned bool
			if len(rawArgs) > 0 {
				if err := json.Unmarshal(rawArgs[0], &pinned); err != nil {
					p.rejectJS(reqID, fmt.Sprintf("invalid pinned argument: %v", err))
					return
				}
			}
			p.resolveJS(reqID, p.bridge.SetPinned(pinned))

		case "pkSetCollapsed":
			var collapsed bool
			if len(rawArgs) > 0 {
				if err := json.Unmarshal(rawArgs[0], &collapsed); err != nil {
					p.rejectJS(reqID, fmt.Sprintf("invalid collapsed argument: %v", err))
					return
				}
			}
			p.resolveJS(reqID, p.bridge.SetCollapsed(collapsed))

		case "pkOpenURL":
			var rawURL string
			if len(rawArgs) > 0 {
				if err := json.Unmarshal(rawArgs[0], &rawURL); err != nil {
					p.rejectJS(reqID, fmt.Sprintf("invalid url argument: %v", err))
					return
				}
			}
			res, err := p.bridge.OpenURL(rawURL)
			if err != nil {
				p.rejectJS(reqID, err.Error())
				return
			}
			p.resolveJS(reqID, res)

		case "pkOpenFolder":
			var dir string
			if len(rawArgs) > 0 {
				if err := json.Unmarshal(rawArgs[0], &dir); err != nil {
					p.rejectJS(reqID, fmt.Sprintf("invalid folder argument: %v", err))
					return
				}
			}
			res, err := p.bridge.OpenFolder(dir)
			if err != nil {
				p.rejectJS(reqID, err.Error())
				return
			}
			p.resolveJS(reqID, res)

		default:
			p.rejectJS(reqID, fmt.Sprintf("unknown bridge method: %s", method))
		}
	}()
}

//export pkGoOnJSMessage
func pkGoOnJSMessage(reqID C.int64_t, method *C.char, argsJSON *C.char) {
	p := getActivePopover()
	if p == nil {
		return
	}
	p.handleJSMessage(int64(reqID), C.GoString(method), C.GoString(argsJSON))
}

//export pkGoOnTrayLeftClick
func pkGoOnTrayLeftClick() {
	if p := getActivePopover(); p != nil {
		p.ToggleFromTray()
	}
}

//export pkGoOnMenuOpen
func pkGoOnMenuOpen() {
	if p := getActivePopover(); p != nil {
		p.ToggleFromTray()
	}
}

//export pkGoOnMenuOpenTUI
func pkGoOnMenuOpenTUI() {
	if p := getActivePopover(); p != nil && p.cb.OnOpenTUI != nil {
		go p.cb.OnOpenTUI()
	}
}

//export pkGoOnMenuToggleAutostart
func pkGoOnMenuToggleAutostart(nextEnabled C.int) {
	p := getActivePopover()
	if p == nil {
		return
	}
	next := nextEnabled != 0
	go func() {
		if p.cb.OnToggleAuto != nil {
			if err := p.cb.OnToggleAuto(next); err != nil {
				return
			}
		}
		p.SetAutostartChecked(next)
	}()
}

//export pkGoOnMenuQuit
func pkGoOnMenuQuit() {
	if p := getActivePopover(); p != nil {
		if p.cb.OnQuit != nil {
			p.cb.OnQuit()
		} else {
			p.Quit()
		}
	}
}

//export pkGoOnWindowResignKey
func pkGoOnWindowResignKey() {
	if p := getActivePopover(); p != nil {
		p.handleWindowResignKey()
	}
}

//export pkGoOnHotkeyPressed
func pkGoOnHotkeyPressed() {
	if p := getActivePopover(); p != nil {
		p.Toggle()
	}
}
