//go:build windows

package desktop

import (
	"errors"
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
// and posts wmShowPopover to bring it to the foreground.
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

	// Grant the existing instance permission to take foreground focus when it handles wmShowPopover.
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != 0 && procAllowSetForegroundWindow.Find() == nil {
		_, _, _ = procAllowSetForegroundWindow.Call(uintptr(pid))
	}

	r1, _, _ := procPostMessageW.Call(hwnd, wmShowPopover, 0, 0)
	return r1 != 0
}

// Release closes the underlying mutex handle.
func (l *InstanceLock) Release() {
	if l == nil || l.handle == 0 {
		return
	}
	_ = windows.CloseHandle(l.handle)
	l.handle = 0
}
