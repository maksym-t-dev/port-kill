//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package process

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

func isOSPermissionErr(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD)
}

func isOSNotFoundErr(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_PARAMETER)
}

func killSinglePlatform(ctx context.Context, pid int32, force bool, expectedCreateTime int64) error {
	_ = force
	if err := ctx.Err(); err != nil {
		return err
	}

	handle, err := windows.OpenProcess(
		windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION,
		false,
		uint32(pid),
	)
	if err != nil {
		return err
	}
	defer func() {
		_ = windows.CloseHandle(handle)
	}()

	if expectedCreateTime > 0 {
		var creation, exit, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
			return fmt.Errorf("refusing to kill PID %d: failed to verify process identity: %w", pid, err)
		}
		ct := creation.Nanoseconds() / 1_000_000
		if ct <= 0 {
			return fmt.Errorf("refusing to kill PID %d: process start time unavailable", pid)
		}
		if ct != expectedCreateTime {
			return fmt.Errorf("refusing to kill PID %d: process identity mismatch (PID may have been reused)", pid)
		}
	}

	if err := windows.TerminateProcess(handle, 1); err != nil {
		return err
	}
	return nil
}

func terminateSignalPlatform(ctx context.Context, pid int32, expectedCreateTime int64) error {
	return killSinglePlatform(ctx, pid, true, expectedCreateTime)
}
