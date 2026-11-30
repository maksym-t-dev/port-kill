//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package tray

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"fyne.io/systray"
)

// ErrUnsupportedPlatform is returned when system tray operations are invoked on non-Windows OSes.
var ErrUnsupportedPlatform = errors.New("system tray is only supported on Windows")

// Callbacks connects system tray interactions to the desktop popover host.
type Callbacks struct {
	OnOpen       func()
	OnOpenTUI    func()
	IsAutostart  func() (bool, error)
	OnToggleAuto func(enabled bool) error
	OnQuit       func()
}

// Tray manages the Windows notification area icon and menu on a dedicated OS thread.
type Tray struct {
	cb Callbacks

	mu       sync.Mutex
	ready    bool
	started  bool
	quitOnce sync.Once
	stopCh   chan struct{}

	autoItem   *systray.MenuItem
	pendingTip string
}

// New constructs a Tray controller with the provided callbacks.
func New(cb Callbacks) *Tray {
	return &Tray{
		cb:         cb,
		stopCh:     make(chan struct{}),
		pendingTip: "PortKill — Local Port Manager",
	}
}

// Start launches fyne.io/systray on a dedicated OS-locked goroutine.
func (t *Tray) Start() error {
	t.mu.Lock()
	if t.started {
		t.mu.Unlock()
		return nil
	}
	t.started = true
	t.mu.Unlock()

	go func() {
		waitForTaskbar(t.stopCh, 8*time.Second)
		select {
		case <-t.stopCh:
			return
		default:
		}
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		systray.Run(t.onReady, t.onExit)
	}()
	return nil
}

// Quit stops the system tray event loop. Safe to call multiple times.
func (t *Tray) Quit() {
	t.quitOnce.Do(func() {
		close(t.stopCh)
		systray.Quit()
	})
}

// UpdateDevCount updates the tray icon tooltip with the current active dev port count.
func (t *Tray) UpdateDevCount(count int) {
	var tip string
	switch count {
	case 0:
		tip = "PortKill — 0 active dev ports"
	case 1:
		tip = "PortKill — 1 active dev port"
	default:
		tip = fmt.Sprintf("PortKill — %d active dev ports", count)
	}

	t.mu.Lock()
	t.pendingTip = tip
	ready := t.ready
	t.mu.Unlock()

	if ready {
		systray.SetTooltip(tip)
	}
}

// SetAutostartChecked synchronizes the tray menu checkbox with external settings changes.
func (t *Tray) SetAutostartChecked(checked bool) {
	t.mu.Lock()
	item := t.autoItem
	ready := t.ready
	t.mu.Unlock()

	if !ready || item == nil {
		return
	}
	if checked {
		item.Check()
	} else {
		item.Uncheck()
	}
}

func (t *Tray) onReady() {
	systray.SetIcon(GenerateICO())
	systray.SetTitle("PortKill")

	t.mu.Lock()
	tip := t.pendingTip
	t.mu.Unlock()
	systray.SetTooltip(tip)

	systray.SetOnTapped(func() {
		if t.cb.OnOpen != nil {
			t.cb.OnOpen()
		}
	})

	openItem := systray.AddMenuItem("Open PortKill", "Show or hide PortKill popover")
	tuiItem := systray.AddMenuItem("Open Terminal TUI", "Launch PortKill terminal interface")

	autoChecked := false
	if t.cb.IsAutostart != nil {
		if enabled, err := t.cb.IsAutostart(); err == nil {
			autoChecked = enabled
		}
	}
	autoItem := systray.AddMenuItemCheckbox("Autostart with Windows", "Start PortKill automatically when signing in", autoChecked)

	systray.AddSeparator()
	quitItem := systray.AddMenuItem("Quit", "Exit PortKill")

	t.mu.Lock()
	t.autoItem = autoItem
	t.ready = true
	latestTip := t.pendingTip
	t.mu.Unlock()

	if latestTip != tip {
		systray.SetTooltip(latestTip)
	}

	go t.handleMenuEvents(openItem, tuiItem, autoItem, quitItem)
}

func (t *Tray) handleMenuEvents(openItem, tuiItem, autoItem, quitItem *systray.MenuItem) {
	for {
		select {
		case <-t.stopCh:
			return
		case <-openItem.ClickedCh:
			if t.cb.OnOpen != nil {
				t.cb.OnOpen()
			}
		case <-tuiItem.ClickedCh:
			if t.cb.OnOpenTUI != nil {
				t.cb.OnOpenTUI()
			}
		case <-autoItem.ClickedCh:
			next := !autoItem.Checked()
			if t.cb.OnToggleAuto != nil {
				if err := t.cb.OnToggleAuto(next); err != nil {
					continue
				}
			}
			if next {
				autoItem.Check()
			} else {
				autoItem.Uncheck()
			}
		case <-quitItem.ClickedCh:
			if t.cb.OnQuit != nil {
				t.cb.OnQuit()
			}
			t.Quit()
			return
		}
	}
}

func (t *Tray) onExit() {
	t.mu.Lock()
	t.ready = false
	t.mu.Unlock()
}
