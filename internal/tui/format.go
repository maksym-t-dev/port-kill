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

// FilterAndSort filters entries by query and sorts them according to field.
func FilterAndSort(entries []ports.PortEntry, query string, field SortField) []ports.PortEntry {
	out := make([]ports.PortEntry, 0, len(entries))
	for _, e := range entries {
		if e.MatchesQuery(query) {
			out = append(out, e)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch field {
		case SortCPU:
			if a.CPUPercent != b.CPUPercent {
				return a.CPUPercent > b.CPUPercent
			}
		case SortMemory:
			if a.MemoryRSS != b.MemoryRSS {
				return a.MemoryRSS > b.MemoryRSS
			}
		case SortPID:
			if a.PID != b.PID {
				return a.PID < b.PID
			}
		}
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}
		return a.PID < b.PID
	})

	return out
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
	for _, r := range trimmed {
		candidate := b.String() + string(r)
		if lipgloss.Width(candidate) > limit {
			break
		}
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
