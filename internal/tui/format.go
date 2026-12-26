// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/ports"

	"github.com/charmbracelet/lipgloss"
)

// SortField determines how rows are ordered.
type SortField int

const (
	SortPort SortField = iota
	SortCPU
	SortMemory
	SortPID
)

func (s SortField) Label() string {
	switch s {
	case SortPort:
		return "PORT ↑"
	case SortCPU:
		return "CPU ↓"
	case SortMemory:
		return "MEM ↓"
	case SortPID:
		return "PID ↑"
	default:
		return "PORT ↑"
	}
}

func (s SortField) Next() SortField {
	return (s + 1) % 4
}

// RankedEntry pairs a PortEntry with its search MatchResult.
type RankedEntry struct {
	Entry ports.PortEntry
	Match ports.MatchResult
}

// FilterAndRank filters entries by query and sorts them by relevance tier when
// a search query is active, breaking ties using field, then Port, Protocol, PID.
func FilterAndRank(entries []ports.PortEntry, query string, field SortField) []RankedEntry {
	out := make([]RankedEntry, 0, len(entries))
	for _, e := range entries {
		if m := e.MatchQuery(query); m.Matched {
			out = append(out, RankedEntry{Entry: e, Match: m})
		}
	}

	activeSearch := strings.TrimSpace(query) != ""
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if activeSearch && a.Match.Tier != b.Match.Tier {
			return a.Match.Tier < b.Match.Tier
		}
		switch field {
		case SortCPU:
			if a.Entry.CPUPercent != b.Entry.CPUPercent {
				return a.Entry.CPUPercent > b.Entry.CPUPercent
			}
		case SortMemory:
			if a.Entry.MemoryRSS != b.Entry.MemoryRSS {
				return a.Entry.MemoryRSS > b.Entry.MemoryRSS
			}
		case SortPID:
			if a.Entry.PID != b.Entry.PID {
				return a.Entry.PID < b.Entry.PID
			}
		}
		if a.Entry.Port != b.Entry.Port {
			return a.Entry.Port < b.Entry.Port
		}
		if a.Entry.Protocol != b.Entry.Protocol {
			return a.Entry.Protocol < b.Entry.Protocol
		}
		return a.Entry.PID < b.Entry.PID
	})

	return out
}

// FilterAndSort filters entries by query and sorts them according to field.
func FilterAndSort(entries []ports.PortEntry, query string, field SortField) []ports.PortEntry {
	ranked := FilterAndRank(entries, query, field)
	out := make([]ports.PortEntry, len(ranked))
	for i, r := range ranked {
		out[i] = r.Entry
	}
	return out
}

// MatchFieldBadge returns a compact badge indicating why a row matched during
// search, or "" for exact/prefix port matches and empty fields.
func MatchFieldBadge(field ports.MatchField) string {
	switch field {
	case ports.MatchPID:
		return "[PID]"
	case ports.MatchCmdline:
		return "[Cmd]"
	case ports.MatchAddr:
		return "[Addr]"
	case ports.MatchTag:
		return "[Tag]"
	case ports.MatchProcess:
		return "[Proc]"
	case ports.MatchContainer:
		return "[Ctr]"
	case ports.MatchPortSub:
		return "[Port]"
	default:
		return ""
	}
}

// MatchFieldLabel returns a human-readable label for a search MatchField
// suitable for the inspector panel, or "" when no field matched.
func MatchFieldLabel(field ports.MatchField) string {
	switch field {
	case ports.MatchPortExact:
		return "port (exact)"
	case ports.MatchPortPref:
		return "port (prefix)"
	case ports.MatchPortSub:
		return "port (substring)"
	case ports.MatchTag:
		return "tag"
	case ports.MatchProcess:
		return "process"
	case ports.MatchContainer:
		return "container"
	case ports.MatchPID:
		return "PID"
	case ports.MatchAddr:
		return "address"
	case ports.MatchCmdline:
		return "cmdline"
	default:
		return ""
	}
}

func FormatBytes(b uint64) string {
	if b == 0 {
		return "—"
	}
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.1f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.0f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.0f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func FormatUptime(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh %dm", h, m)
	}
	days := int(d.Hours()) / 24
	return fmt.Sprintf("%dd", days)
}

func Truncate(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	trimmed := strings.TrimSpace(s)
	if lipgloss.Width(trimmed) <= maxWidth {
		return trimmed
	}
	const ellipsis = "…"
	ellipsisW := lipgloss.Width(ellipsis)
	if maxWidth <= ellipsisW {
		return ellipsis
	}
	limit := maxWidth - ellipsisW
	var b strings.Builder
	width := 0
	for _, r := range trimmed {
		rw := lipgloss.Width(string(r))
		if width+rw > limit {
			break
		}
		width += rw
		b.WriteRune(r)
	}
	return b.String() + ellipsis
}

func PadRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	t := Truncate(s, width)
	w := lipgloss.Width(t)
	if w >= width {
		return t
	}
	return t + strings.Repeat(" ", width-w)
}
