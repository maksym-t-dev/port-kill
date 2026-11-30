// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package ports

import "context"

// ContainerPortKey identifies a published container host socket binding.
type ContainerPortKey struct {
	Protocol Protocol
	Port     uint32
	HostIP   string // normalized IP or "" / "0.0.0.0" / "::"
}

// ContainerInfo describes a running container matched to a host port.
type ContainerInfo struct {
	ID    string
	Name  string
	Image string
}

// ContainerEnricher resolves running containers that publish host ports.
type ContainerEnricher interface {
	LookupPublishedPorts(ctx context.Context) (map[ContainerPortKey]ContainerInfo, error)
}
