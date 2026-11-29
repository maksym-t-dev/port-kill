//go:build windows

package desktop

import (
	"errors"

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

// Release closes the underlying mutex handle.
func (l *InstanceLock) Release() {
	if l == nil || l.handle == 0 {
		return
	}
	_ = windows.CloseHandle(l.handle)
	l.handle = 0
}
