// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package ports

import (
	"fmt"
	"strings"
	"time"
)

// Protocol represents a transport protocol for a bound socket.
type Protocol string

const (
	ProtoTCP Protocol = "TCP"
	ProtoUDP Protocol = "UDP"
)

// Category groups processes visually in the TUI.
type Category string

const (
	CategoryWeb       Category = "web"
	CategoryDB        Category = "db"
	CategoryRuntime   Category = "runtime"
	CategoryContainer Category = "container"
	CategorySystem    Category = "system"
	CategoryOther     Category = "other"
)

// PortEntry holds socket and process metadata for an active local port.
type PortEntry struct {
	Port          uint32        `json:"port"`
	Protocol      Protocol      `json:"protocol"`
	Family        string        `json:"family"`
	LocalAddr     string        `json:"local_addr"`
	RemoteAddr    string        `json:"remote_addr,omitempty"`
	Status        string        `json:"status"`
	PID           int32         `json:"pid"`
	PPID          int32         `json:"ppid"`
	ParentName    string        `json:"parent_name,omitempty"`
	ProcessName   string        `json:"process_name"`
	Cmdline       string        `json:"cmdline,omitempty"`
	Exe           string        `json:"exe,omitempty"`
	Cwd           string        `json:"cwd,omitempty"`
	Username      string        `json:"username,omitempty"`
	CPUPercent    float64       `json:"cpu_percent"`
	MemoryRSS     uint64        `json:"memory_rss"`
	CreateTime    int64         `json:"create_time"`
	Uptime        time.Duration `json:"uptime"`
	ChildrenCount int           `json:"children_count"`
	ChildPIDs     []int32       `json:"child_pids,omitempty"`
	Tag            string        `json:"tag,omitempty"`
	Category       Category      `json:"category"`
	IsSystem       bool          `json:"is_system"`
	SystemReason   string        `json:"system_reason,omitempty"`
	AccessDenied   bool          `json:"access_denied,omitempty"`
	ContainerID    string        `json:"container_id,omitempty"`
	ContainerName  string        `json:"container_name,omitempty"`
	ContainerImage string        `json:"container_image,omitempty"`
	ContainerHost  bool          `json:"container_host,omitempty"`
}

// Key uniquely identifies a port/protocol/PID combination for selection tracking.
func (e PortEntry) Key() string {
	return fmt.Sprintf("%s:%s:%d:%d", e.Protocol, e.LocalAddr, e.Port, e.PID)
}

// IsListening reports whether the socket is actively listening for connections.
func (e PortEntry) IsListening() bool {
	if e.Status == "LISTEN" {
		return true
	}
	// UDP sockets are connectionless and typically have no status or NONE when bound.
	return e.Protocol == ProtoUDP && (e.Status == "" || e.Status == "NONE")
}

// MatchesQuery performs a case-insensitive substring check across port, process, tag, and cmdline.
func (e PortEntry) MatchesQuery(query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	// Strip leading colon so searching ":3000" matches port 3000.
	qPort := strings.TrimPrefix(q, ":")
	portStr := fmt.Sprintf("%d", e.Port)
	pidStr := fmt.Sprintf("%d", e.PID)

	if strings.Contains(portStr, qPort) || strings.Contains(pidStr, q) {
		return true
	}
	if strings.Contains(strings.ToLower(e.ProcessName), q) {
		return true
	}
	if strings.Contains(strings.ToLower(e.Tag), q) {
		return true
	}
	if strings.Contains(strings.ToLower(e.Cmdline), q) {
		return true
	}
	if strings.Contains(strings.ToLower(e.LocalAddr), q) {
		return true
	}
	if strings.Contains(strings.ToLower(e.ContainerName), q) {
		return true
	}
	if strings.Contains(strings.ToLower(e.ContainerImage), q) {
		return true
	}
	return false
}
