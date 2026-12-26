//go:build !windows && !linux

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package process

import "context"

func killSingleUnixWithPidfd(_ context.Context, _ int32, _ bool, _ int64) (bool, error) {
	return false, nil
}

func terminateSignalUnixWithPidfd(_ context.Context, _ int32, _ int64) (bool, error) {
	return false, nil
}
