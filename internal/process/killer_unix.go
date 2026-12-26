//go:build !windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package process

import (
	"context"
	"errors"
	"syscall"
	"time"

	goprocess "github.com/shirou/gopsutil/v4/process"
)

func isOSPermissionErr(err error) bool {
	return errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)
}

func isOSNotFoundErr(err error) bool {
	return errors.Is(err, syscall.ESRCH)
}

func killSinglePlatform(ctx context.Context, pid int32, force bool, expectedCreateTime int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if handled, err := killSingleUnixWithPidfd(ctx, pid, force, expectedCreateTime); handled {
		return err
	}

	if expectedCreateTime > 0 {
		if err := verifyProcessCreateTime(ctx, pid, expectedCreateTime); err != nil {
			return err
		}
	}

	p, err := goprocess.NewProcessWithContext(ctx, pid)
	if err != nil {
		return err
	}

	if force {
		return p.KillWithContext(ctx)
	}

	pinnedCT := expectedCreateTime
	if pinnedCT <= 0 {
		if ct, ctErr := queryFreshCreateTime(ctx, pid); ctErr == nil && ct > 0 {
			pinnedCT = ct
		}
	}

	if err := p.TerminateWithContext(ctx); err != nil {
		return err
	}

	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		if pinnedCT > 0 {
			ct, ctErr := queryFreshCreateTime(ctx, pid)
			if isProcessNotFoundErr(ctErr) {
				return nil
			}
			if ctErr == nil && ct > 0 && ct != pinnedCT {
				// PID was reused during grace window; do not kill the new process.
				return nil
			}
		}
		running, runErr := p.IsRunningWithContext(ctx)
		if runErr != nil || !running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}

	if pinnedCT > 0 {
		if err := verifyProcessCreateTime(ctx, pid, pinnedCT); err != nil {
			// Process exited, was reused, or identity could not be re-verified; do not escalate.
			return nil
		}
	}

	if err := p.KillWithContext(ctx); err != nil && !isProcessNotFoundErr(err) {
		return err
	}
	return nil
}

func terminateSignalPlatform(ctx context.Context, pid int32, expectedCreateTime int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if handled, err := terminateSignalUnixWithPidfd(ctx, pid, expectedCreateTime); handled {
		return err
	}
	if expectedCreateTime > 0 {
		if err := verifyProcessCreateTime(ctx, pid, expectedCreateTime); err != nil {
			return err
		}
	}
	p, err := goprocess.NewProcessWithContext(ctx, pid)
	if err != nil {
		return err
	}
	return p.TerminateWithContext(ctx)
}
