//go:build !windows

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
