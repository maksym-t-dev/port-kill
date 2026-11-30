//go:build !windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package docker

import (
	"context"
	"net"
	"os"
)

func dialDocker(ctx context.Context) (net.Conn, error) {
	sockPath, err := resolveUnixSocketPath(os.Getenv("DOCKER_HOST"))
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: requestTimeout}
	return dialer.DialContext(ctx, "unix", sockPath)
}
