//go:build linux

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package process

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sys/unix"
)

func isPidfdFallbackErr(err error) bool {
	return errors.Is(err, unix.ENOSYS) ||
		errors.Is(err, unix.EPERM) ||
		errors.Is(err, unix.EINVAL)
}

func killSingleUnixWithPidfd(ctx context.Context, pid int32, force bool, expectedCreateTime int64) (bool, error) {
	fd, err := unix.PidfdOpen(int(pid), 0)
	if err != nil {
		if isPidfdFallbackErr(err) {
			return false, nil
		}
		return true, err
	}
	defer func() {
		_ = unix.Close(fd)
	}()

	// Verify CreateTime AFTER opening pidfd so the pinned fd is guaranteed to refer
	// to the intended process instance for all subsequent signals.
	if expectedCreateTime > 0 {
		if err := verifyProcessCreateTime(ctx, pid, expectedCreateTime); err != nil {
			return true, err
		}
	}

	if force {
		if err := unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0); err != nil {
			if errors.Is(err, unix.ENOSYS) {
				return false, nil
			}
			return true, err
		}
		return true, nil
	}

	if err := unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0); err != nil {
		if errors.Is(err, unix.ENOSYS) {
			return false, nil
		}
		return true, err
	}

	deadline := time.Now().Add(600 * time.Millisecond)
	pollFds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		if err := ctx.Err(); err != nil {
			return true, err
		}
		slice := 60 * time.Millisecond
		if remaining < slice {
			slice = remaining
		}
		ms := int(slice / time.Millisecond)
		if ms <= 0 {
			ms = 1
		}
		n, pollErr := unix.Poll(pollFds, ms)
		if pollErr != nil && !errors.Is(pollErr, unix.EINTR) {
			break
		}
		if n > 0 && pollFds[0].Revents&(unix.POLLIN|unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return true, nil
		}
	}

	if err := unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
		return true, err
	}
	return true, nil
}

func terminateSignalUnixWithPidfd(ctx context.Context, pid int32, expectedCreateTime int64) (bool, error) {
	fd, err := unix.PidfdOpen(int(pid), 0)
	if err != nil {
		if isPidfdFallbackErr(err) {
			return false, nil
		}
		return true, err
	}
	defer func() {
		_ = unix.Close(fd)
	}()

	if expectedCreateTime > 0 {
		if err := verifyProcessCreateTime(ctx, pid, expectedCreateTime); err != nil {
			return true, err
		}
	}

	if err := unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0); err != nil {
		if errors.Is(err, unix.ENOSYS) {
			return false, nil
		}
		return true, err
	}
	return true, nil
}
