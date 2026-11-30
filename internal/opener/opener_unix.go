//go:build !windows

package opener

import (
	"fmt"
	"os/exec"
	"runtime"
)

func openURLOS(validURL string) error {
	return launchDetached(validURL)
}

func openFolderOS(cleanDir string) error {
	return launchDetached(cleanDir)
}

func launchDetached(target string) error {
	bin := "xdg-open"
	if runtime.GOOS == "darwin" {
		bin = "open"
	}
	cmd := exec.Command(bin, target)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to launch %s: %w", bin, err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
