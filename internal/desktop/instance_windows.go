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
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// SingleInstanceMutexName is the Win32 named mutex used to ensure only one
// PortKill tray instance runs per user session.
const SingleInstanceMutexName = `Local\PortKillTraySingleInstance`

var (
	procEnumWindows    = user32.NewProc("EnumWindows")
	procGetClassNameW  = user32.NewProc("GetClassNameW")
	procGetWindowTextW = user32.NewProc("GetWindowTextW")
)

type enumWindowState struct {
	mu       sync.Mutex
	selfPath string
	notified bool
}

var (
	enumState        enumWindowState
	enumCallbackPtr  uintptr
	enumCallbackOnce sync.Once
)

func getEnumWindowsCallback() uintptr {
	enumCallbackOnce.Do(func() {
		enumCallbackPtr = windows.NewCallback(enumPopoverWindowProc)
	})
	return enumCallbackPtr
}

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

// NotifyExistingInstance enumerates top-level windows to locate an already-running
// PortKill popover window owned by the same executable and posts showPopoverMsg()
// to bring it to the foreground.
func NotifyExistingInstance() bool {
	selfPath, err := os.Executable()
	if err != nil {
		return false
	}

	enumState.mu.Lock()
	defer enumState.mu.Unlock()
	enumState.selfPath = selfPath
	enumState.notified = false
	defer func() { enumState.selfPath = "" }()

	_, _, _ = procEnumWindows.Call(getEnumWindowsCallback(), 0)
	return enumState.notified
}

func enumPopoverWindowProc(hwnd uintptr, _ uintptr) uintptr {
	if !windowMatchesClassAndTitle(hwnd, popoverWindowClass, popoverWindowTitle) {
		return 1
	}

	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return 1
	}

	if notifyVerifiedWindow(hwnd, pid, enumState.selfPath) {
		enumState.notified = true
		return 0
	}
	return 1
}

func windowMatchesClassAndTitle(hwnd uintptr, wantClass, wantTitle string) bool {
	var classBuf [64]uint16
	classLen, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&classBuf[0])), uintptr(len(classBuf)))
	if classLen == 0 || windows.UTF16ToString(classBuf[:classLen]) != wantClass {
		return false
	}

	var titleBuf [64]uint16
	titleLen, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
	if titleLen == 0 || windows.UTF16ToString(titleBuf[:titleLen]) != wantTitle {
		return false
	}
	return true
}

func notifyVerifiedWindow(hwnd uintptr, pid uint32, selfPath string) bool {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(proc)

	targetPath, err := queryProcessImagePathByHandle(proc)
	if err != nil || !sameExecutablePath(targetPath, selfPath) {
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
	return queryProcessImagePathByHandle(proc)
}

func queryProcessImagePathByHandle(proc windows.Handle) (string, error) {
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
