//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package tray

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32Tray      = windows.NewLazySystemDLL("user32.dll")
	procFindWindowW = user32Tray.NewProc("FindWindowW")
)

// waitForTaskbar waits briefly at early Windows logon until Explorer creates Shell_TrayWnd.
// When the taskbar already exists, it returns immediately without waiting.
func waitForTaskbar(stopCh <-chan struct{}, timeout time.Duration) {
	className, err := windows.UTF16PtrFromString("Shell_TrayWnd")
	if err != nil {
		return
	}
	if hasTaskbar(className) {
		return
	}

	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()

	for time.Now().Before(deadline) {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			if hasTaskbar(className) {
				return
			}
		}
	}
}

func hasTaskbar(className *uint16) bool {
	if procFindWindowW.Find() != nil {
		return true
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(className)), 0)
	return hwnd != 0
}
