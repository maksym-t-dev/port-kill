// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package ports

import (
	"fmt"
	"regexp"
	"strconv"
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
	Port           uint32        `json:"port"`
	Protocol       Protocol      `json:"protocol"`
	Family         string        `json:"family"`
	LocalAddr      string        `json:"local_addr"`
	RemoteAddr     string        `json:"remote_addr,omitempty"`
	Status         string        `json:"status"`
	PID            int32         `json:"pid"`
	PPID           int32         `json:"ppid"`
	ParentName     string        `json:"parent_name,omitempty"`
	ProcessName    string        `json:"process_name"`
	Cmdline        string        `json:"cmdline,omitempty"`
	Exe            string        `json:"exe,omitempty"`
	Cwd            string        `json:"cwd,omitempty"`
	Username       string        `json:"username,omitempty"`
	CPUPercent     float64       `json:"cpu_percent"`
	MemoryRSS      uint64        `json:"memory_rss"`
	CreateTime     int64         `json:"create_time"`
	Uptime         time.Duration `json:"uptime"`
	ChildrenCount  int           `json:"children_count"`
	ChildPIDs      []int32       `json:"child_pids,omitempty"`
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

// MatchField identifies which field of a PortEntry produced a search match.
type MatchField string

const (
	MatchNone      MatchField = ""
	MatchPortExact MatchField = "port_exact"
	MatchPortPref  MatchField = "port_prefix"
	MatchPortSub   MatchField = "port_sub"
	MatchTag       MatchField = "tag"
	MatchProcess   MatchField = "process"
	MatchContainer MatchField = "container"
	MatchPID       MatchField = "pid"
	MatchAddr      MatchField = "addr"
	MatchCmdline   MatchField = "cmdline"
)

// MatchResult describes the outcome of matching a search query against an entry.
type MatchResult struct {
	Matched bool
	// Tier ranks relevance (lower is better): 0 = empty/match-all, 1 = exact port,
	// 2 = port prefix, 3 = tag/process/container name|image, 4 = PID,
	// 5 = addr/cmdline/container id/port substring.
	Tier int
	// Field is the best (lowest-tier) reason for the match.
	Field MatchField
}

var (
	hostPortRe   = regexp.MustCompile(`^(\d{1,3}(?:\.\d{1,3}){3}|localhost|\*|\[[0-9a-f:.]+\]):(\d{1,5})$`)
	allDigitsRe  = regexp.MustCompile(`^\d+$`)
	searchPortRe = regexp.MustCompile(`^(?:port:|:)?\d+$`)
)

// matchBest tracks the lowest-tier match; ties keep the first one recorded.
type matchBest struct{ res MatchResult }

func (b *matchBest) add(tier int, f MatchField) {
	if !b.res.Matched || tier < b.res.Tier {
		b.res = MatchResult{Matched: true, Tier: tier, Field: f}
	}
}

func trimLeadingZeros(s string) string {
	return strings.TrimLeft(s, "0")
}

// ParseSearchPort returns the port a query is looking for when the query has the
// form "3000", ":3000" or "port:3000" and the value is within 1..65535.
func ParseSearchPort(query string) (uint32, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if !searchPortRe.MatchString(q) {
		return 0, false
	}
	q = strings.TrimPrefix(strings.TrimPrefix(q, "port:"), ":")
	n, err := strconv.ParseUint(q, 10, 32)
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return uint32(n), true
}

// MatchesQuery reports whether the entry matches the query. See MatchQuery.
func (e PortEntry) MatchesQuery(query string) bool {
	return e.MatchQuery(query).Matched
}

// MatchQuery performs a ranked, field-aware search match. Queries such as ":3000"
// or "port:3000" only look at the port; "pid:", "proc:", "tag:", "container:",
// "cmd:" and "addr:" restrict matching to one field; bare digits rank an exact
// port match first, followed by weaker PID/cmdline/etc. matches.
func (e PortEntry) MatchQuery(query string) MatchResult {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || q == ":" || q == "port:" {
		return MatchResult{Matched: true, Tier: 0, Field: MatchNone}
	}

	portStr := strconv.FormatUint(uint64(e.Port), 10)
	pidStr := strconv.FormatInt(int64(e.PID), 10)

	// Strict port query: ":3000" or "port:3000".
	if rest, ok := strictPortDigits(q); ok {
		digits := trimLeadingZeros(rest)
		if digits == "" {
			return MatchResult{}
		}
		if portStr == digits {
			return MatchResult{Matched: true, Tier: 1, Field: MatchPortExact}
		}
		if strings.HasPrefix(portStr, digits) {
			return MatchResult{Matched: true, Tier: 2, Field: MatchPortPref}
		}
		return MatchResult{}
	}

	// host:port form.
	if m := hostPortRe.FindStringSubmatch(q); m != nil {
		if n, err := strconv.ParseUint(m[2], 10, 32); err == nil && uint32(n) == e.Port && hostMatchesLocal(m[1], e.LocalAddr) {
			return MatchResult{Matched: true, Tier: 1, Field: MatchPortExact}
		}
		return MatchResult{}
	}

	lower := func(s string) string { return strings.ToLower(s) }
	proc := lower(e.ProcessName)
	tag := lower(e.Tag)
	cname := lower(e.ContainerName)
	cimage := lower(e.ContainerImage)
	cid := lower(e.ContainerID)
	cmdline := lower(e.Cmdline)
	laddr := lower(e.LocalAddr)
	raddr := lower(e.RemoteAddr)

	// Whitelisted field prefixes.
	if res, ok := e.matchFieldPrefix(q, pidStr, proc, tag, cname, cimage, cid, cmdline, laddr, raddr); ok {
		return res
	}

	var best matchBest

	if allDigitsRe.MatchString(q) {
		switch {
		case portStr == q:
			best.add(1, MatchPortExact)
		case strings.HasPrefix(portStr, q):
			best.add(2, MatchPortPref)
		}
		if strings.Contains(tag, q) {
			best.add(3, MatchTag)
		}
		if strings.Contains(proc, q) {
			best.add(3, MatchProcess)
		}
		if strings.Contains(cname, q) || strings.Contains(cimage, q) {
			best.add(3, MatchContainer)
		}
		if strings.Contains(pidStr, q) {
			best.add(4, MatchPID)
		}
		if strings.Contains(cmdline, q) {
			best.add(5, MatchCmdline)
		}
		if strings.Contains(laddr, q) || strings.Contains(raddr, q) {
			best.add(5, MatchAddr)
		}
		if strings.Contains(cid, q) {
			best.add(5, MatchContainer)
		}
		if strings.Contains(portStr, q) {
			best.add(5, MatchPortSub)
		}
		return best.res
	}

	// Generic text search.
	if strings.Contains(tag, q) {
		best.add(3, MatchTag)
	}
	if strings.Contains(proc, q) {
		best.add(3, MatchProcess)
	}
	if strings.Contains(cname, q) || strings.Contains(cimage, q) {
		best.add(3, MatchContainer)
	}
	if strings.Contains(pidStr, q) {
		best.add(4, MatchPID)
	}
	if strings.Contains(laddr, q) || strings.Contains(raddr, q) {
		best.add(5, MatchAddr)
	}
	if strings.Contains(cmdline, q) {
		best.add(5, MatchCmdline)
	}
	if strings.Contains(cid, q) {
		best.add(5, MatchContainer)
	}
	return best.res
}

// strictPortDigits extracts the digits from ":<digits>" or "port:<digits>".
func strictPortDigits(q string) (string, bool) {
	rest := ""
	switch {
	case strings.HasPrefix(q, "port:"):
		rest = q[len("port:"):]
	case strings.HasPrefix(q, ":"):
		rest = q[1:]
	default:
		return "", false
	}
	if !allDigitsRe.MatchString(rest) {
		return "", false
	}
	return rest, true
}

// hostMatchesLocal reports whether a host from a host:port query matches the entry's local address.
func hostMatchesLocal(host, localAddr string) bool {
	if host == "*" {
		return true
	}
	local := strings.ToLower(strings.Trim(localAddr, "[]"))
	if host == "localhost" {
		switch local {
		case "127.0.0.1", "::1", "localhost", "0.0.0.0", "::", "":
			return true
		}
		return false
	}
	return strings.Trim(host, "[]") == local
}

// matchFieldPrefix handles "pid:", "proc:", "tag:", "container:", "cmd:" and "addr:" queries.
func (e PortEntry) matchFieldPrefix(q, pidStr, proc, tag, cname, cimage, cid, cmdline, laddr, raddr string) (MatchResult, bool) {
	prefixes := [...]string{"pid:", "proc:", "tag:", "container:", "cmd:", "addr:"}
	for _, p := range prefixes {
		if !strings.HasPrefix(q, p) {
			continue
		}
		val := strings.TrimSpace(q[len(p):])
		if val == "" {
			return MatchResult{Matched: true, Tier: 0, Field: MatchNone}, true
		}
		var best matchBest
		switch p {
		case "pid:":
			if allDigitsRe.MatchString(val) && strings.HasPrefix(pidStr, val) {
				best.add(4, MatchPID)
			}
		case "proc:":
			if strings.Contains(proc, val) {
				best.add(3, MatchProcess)
			}
		case "tag:":
			if strings.Contains(tag, val) {
				best.add(3, MatchTag)
			}
		case "container:":
			if strings.Contains(cname, val) || strings.Contains(cimage, val) {
				best.add(3, MatchContainer)
			}
			if strings.Contains(cid, val) {
				best.add(5, MatchContainer)
			}
		case "cmd:":
			if strings.Contains(cmdline, val) {
				best.add(5, MatchCmdline)
			}
		case "addr:":
			if strings.Contains(laddr, val) || strings.Contains(raddr, val) {
				best.add(5, MatchAddr)
			}
		}
		return best.res, true
	}
	return MatchResult{}, false
}
