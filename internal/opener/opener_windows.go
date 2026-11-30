//go:build windows

package opener

import (
	"fmt"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32           = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW = shell32.NewProc("ShellExecuteW")
)

const swShowNormal = 1

func openURLOS(validURL string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(validURL)
	if err != nil {
		return err
	}

	r1, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(target)),
		0,
		0,
		uintptr(swShowNormal),
	)
	if r1 <= 32 {
		if callErr != nil && callErr != windows.ERROR_SUCCESS {
			return fmt.Errorf("failed to open URL: %w (code %d)", callErr, r1)
		}
		return fmt.Errorf("failed to open URL (ShellExecuteW code %d)", r1)
	}
	return nil
}

func openFolderOS(cleanDir string) error {
	cmd := exec.Command("explorer.exe", cleanDir)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to open folder: %w", err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
