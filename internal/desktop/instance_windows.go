//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// SingleInstanceMutexName is the Win32 named mutex used to ensure only one
// PortKill tray instance runs per user session.
const SingleInstanceMutexName = `Local\PortKillTraySingleInstance`

// InstanceLock holds an acquired Win32 single-instance mutex handle.
type InstanceLock struct {
	handle windows.Handle
}

// AcquireSingleInstance attempts to create and own the single-instance mutex.
// If another instance already owns the mutex, acquired is false and err is nil.
func AcquireSingleInstance() (lock *InstanceLock, acquired bool, err error) {
	namePtr, err := windows.UTF16PtrFromString(SingleInstanceMutexName)
	if err != nil {
		return nil, false, err
	}

	handle, err := windows.CreateMutex(nil, false, namePtr)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		return nil, false, nil
	}
	if err != nil {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		return nil, false, err
	}

	return &InstanceLock{handle: handle}, true, nil
}

// NotifyExistingInstance locates an already-running PortKill popover window
// owned by the same executable and posts showPopoverMsg() to bring it to the foreground.
func NotifyExistingInstance() bool {
	classPtr, err := windows.UTF16PtrFromString(popoverWindowClass)
	if err != nil {
		return false
	}
	titlePtr, err := windows.UTF16PtrFromString(popoverWindowTitle)
	if err != nil {
		return false
	}

	hwnd, _, _ := procFindWindowW.Call(
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
	)
	if hwnd == 0 {
		return false
	}

	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || !isSameExecutableProcess(pid) {
		return false
	}

	// Grant the verified existing instance permission to take foreground focus when it handles showPopoverMsg().
	if procAllowSetForegroundWindow.Find() == nil {
		_, _, _ = procAllowSetForegroundWindow.Call(uintptr(pid))
	}

	r1, _, _ := procPostMessageW.Call(hwnd, showPopoverMsg(), 0, 0)
	return r1 != 0
}

func isSameExecutableProcess(pid uint32) bool {
	if pid == 0 {
		return false
	}
	selfPath, err := os.Executable()
	if err != nil {
		return false
	}
	targetPath, err := queryProcessImagePath(pid)
	if err != nil {
		return false
	}
	return sameExecutablePath(targetPath, selfPath)
}

func queryProcessImagePath(pid uint32) (string, error) {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(proc)

	size := uint32(1024)
	for size <= windows.MAX_LONG_PATH {
		buf := make([]uint16, size)
		n := size
		err := windows.QueryFullProcessImageName(proc, 0, &buf[0], &n)
		if err == nil {
			if n == 0 {
				return "", errors.New("empty process image name")
			}
			return windows.UTF16ToString(buf[:n]), nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
			return "", err
		}
		if size >= windows.MAX_LONG_PATH {
			return "", err
		}
		next := size * 2
		if next > windows.MAX_LONG_PATH {
			next = windows.MAX_LONG_PATH
		}
		size = next
	}
	return "", windows.ERROR_INSUFFICIENT_BUFFER
}

func sameExecutablePath(targetPath, selfPath string) bool {
	targetNorm := normalizeExecutablePath(targetPath)
	selfNorm := normalizeExecutablePath(selfPath)
	if targetNorm == "" || selfNorm == "" {
		return false
	}

	if infoTarget, err1 := os.Stat(targetNorm); err1 == nil && !infoTarget.IsDir() {
		if infoSelf, err2 := os.Stat(selfNorm); err2 == nil && !infoSelf.IsDir() {
			if os.SameFile(infoTarget, infoSelf) {
				return true
			}
		}
	}

	return strings.EqualFold(targetNorm, selfNorm)
}

func normalizeExecutablePath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil {
		trimmed = resolved
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		trimmed = abs
	}
	return filepath.Clean(trimmed)
}

// Release closes the underlying mutex handle.
func (l *InstanceLock) Release() {
	if l == nil || l.handle == 0 {
		return
	}
	_ = windows.CloseHandle(l.handle)
	l.handle = 0
}
