// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package tui

import (
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/sanitize"

	"github.com/charmbracelet/lipgloss"
)

// Theme defines the color palette for PortKill.
type Theme struct {
	Name       string
	Bg         lipgloss.Color
	Surface    lipgloss.Color
	SurfaceAlt lipgloss.Color
	Border     lipgloss.Color
	BorderFocus lipgloss.Color
	Text       lipgloss.Color
	Muted      lipgloss.Color
	Subtle     lipgloss.Color
	Accent     lipgloss.Color
	AccentAlt  lipgloss.Color
	Green      lipgloss.Color
	Yellow     lipgloss.Color
	Red        lipgloss.Color
	Cyan       lipgloss.Color
	Magenta    lipgloss.Color
	Orange     lipgloss.Color
}

var themes = []Theme{
	{
		Name:        "tokyo-night",
		Bg:          lipgloss.Color("#1a1b26"),
		Surface:     lipgloss.Color("#24283b"),
		SurfaceAlt:  lipgloss.Color("#292e42"),
		Border:      lipgloss.Color("#3b4261"),
		BorderFocus: lipgloss.Color("#7aa2f7"),
		Text:        lipgloss.Color("#c0caf5"),
		Muted:       lipgloss.Color("#787c99"),
		Subtle:      lipgloss.Color("#565f89"),
		Accent:      lipgloss.Color("#7aa2f7"),
		AccentAlt:   lipgloss.Color("#bb9af7"),
		Green:       lipgloss.Color("#9ece6a"),
		Yellow:      lipgloss.Color("#e0af68"),
		Red:         lipgloss.Color("#f7768e"),
		Cyan:        lipgloss.Color("#7dcfff"),
		Magenta:     lipgloss.Color("#bb9af7"),
		Orange:      lipgloss.Color("#ff9e64"),
	},
	{
		Name:        "catppuccin",
		Bg:          lipgloss.Color("#1e1e2e"),
		Surface:     lipgloss.Color("#313244"),
		SurfaceAlt:  lipgloss.Color("#45475a"),
		Border:      lipgloss.Color("#45475a"),
		BorderFocus: lipgloss.Color("#89b4fa"),
		Text:        lipgloss.Color("#cdd6f4"),
		Muted:       lipgloss.Color("#a6adc8"),
		Subtle:      lipgloss.Color("#6c7086"),
		Accent:      lipgloss.Color("#89b4fa"),
		AccentAlt:   lipgloss.Color("#cba6f7"),
		Green:       lipgloss.Color("#a6e3a1"),
		Yellow:      lipgloss.Color("#f9e2af"),
		Red:         lipgloss.Color("#f38ba8"),
		Cyan:        lipgloss.Color("#89dceb"),
		Magenta:     lipgloss.Color("#cba6f7"),
		Orange:      lipgloss.Color("#fab387"),
	},
	{
		Name:        "nord",
		Bg:          lipgloss.Color("#2e3440"),
		Surface:     lipgloss.Color("#3b4252"),
		SurfaceAlt:  lipgloss.Color("#434c5e"),
		Border:      lipgloss.Color("#4c566a"),
		BorderFocus: lipgloss.Color("#88c0d0"),
		Text:        lipgloss.Color("#eceff4"),
		Muted:       lipgloss.Color("#d8dee9"),
		Subtle:      lipgloss.Color("#7b88a1"),
		Accent:      lipgloss.Color("#88c0d0"),
		AccentAlt:   lipgloss.Color("#b48ead"),
		Green:       lipgloss.Color("#a3be8c"),
		Yellow:      lipgloss.Color("#ebcb8b"),
		Red:         lipgloss.Color("#bf616a"),
		Cyan:        lipgloss.Color("#8fbcbb"),
		Magenta:     lipgloss.Color("#b48ead"),
		Orange:      lipgloss.Color("#d08770"),
	},
}

// ThemeByName returns a matching theme or falls back to the first theme.
func ThemeByName(name string) (Theme, int) {
	for i, t := range themes {
		if t.Name == name {
			return t, i
		}
	}
	return themes[0], 0
}

type Styles struct {
	Theme          Theme
	Frame          lipgloss.Style
	TitleBadge     lipgloss.Style
	Pill           lipgloss.Style
	PillActive     lipgloss.Style
	SearchBox      lipgloss.Style
	SearchBoxFocus lipgloss.Style
	TableHeader    lipgloss.Style
	Row            lipgloss.Style
	RowSelected    lipgloss.Style
	InspectorBox   lipgloss.Style
	InspectorTitle lipgloss.Style
	ConfirmBox     lipgloss.Style
	ToastSuccess   lipgloss.Style
	ToastWarning   lipgloss.Style
	ToastError     lipgloss.Style
	ToastInfo      lipgloss.Style
	HelpBar        lipgloss.Style
	HelpModal      lipgloss.Style
	Muted          lipgloss.Style
}

func NewStyles(theme Theme) Styles {
	return Styles{
		Theme: theme,
		Frame: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(theme.Border).
			Padding(0, 1),
		TitleBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(theme.Bg).
			Background(theme.Accent).
			Padding(0, 1),
		Pill: lipgloss.NewStyle().
			Foreground(theme.Muted).
			Background(theme.Surface).
			Padding(0, 1),
		PillActive: lipgloss.NewStyle().
			Bold(true).
			Foreground(theme.Bg).
			Background(theme.Green).
			Padding(0, 1),
		SearchBox: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(theme.Border).
			Padding(0, 1),
		SearchBoxFocus: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(theme.BorderFocus).
			Padding(0, 1),
		TableHeader: lipgloss.NewStyle().
			Bold(true).
			Foreground(theme.Subtle).
			Padding(0, 1),
		Row: lipgloss.NewStyle().
			Foreground(theme.Text).
			Padding(0, 1),
		RowSelected: lipgloss.NewStyle().
			Bold(true).
			Foreground(theme.Text).
			Background(theme.SurfaceAlt).
			Padding(0, 1),
		InspectorBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(theme.Border).
			Padding(0, 1),
		InspectorTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(theme.AccentAlt),
		ConfirmBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(theme.Red).
			Background(theme.Surface).
			Padding(0, 2),
		ToastSuccess: lipgloss.NewStyle().
			Bold(true).
			Foreground(theme.Green),
		ToastWarning: lipgloss.NewStyle().
			Bold(true).
			Foreground(theme.Yellow),
		ToastError: lipgloss.NewStyle().
			Bold(true).
			Foreground(theme.Red),
		ToastInfo: lipgloss.NewStyle().
			Foreground(theme.Cyan),
		HelpBar: lipgloss.NewStyle().
			Foreground(theme.Subtle),
		HelpModal: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(theme.Accent).
			Background(theme.Surface).
			Padding(1, 2),
		Muted: lipgloss.NewStyle().
			Foreground(theme.Muted),
	}
}

func (s Styles) categoryColor(cat ports.Category) lipgloss.Color {
	switch cat {
	case ports.CategoryWeb:
		return s.Theme.Cyan
	case ports.CategoryDB:
		return s.Theme.Magenta
	case ports.CategoryRuntime:
		return s.Theme.Green
	case ports.CategoryContainer:
		return s.Theme.Accent
	case ports.CategorySystem:
		return s.Theme.Red
	default:
		return s.Theme.Muted
	}
}

func (s Styles) CategoryBadge(cat ports.Category, tag string) string {
	tag = sanitize.Text(tag)
	if tag == "" {
		return ""
	}
	return lipgloss.NewStyle().Foreground(s.categoryColor(cat)).Bold(true).Render("[" + tag + "]")
}

func (s Styles) CategoryBadgeMax(cat ports.Category, tag string, maxWidth int) string {
	tag = sanitize.Text(tag)
	if tag == "" || maxWidth <= 0 {
		return ""
	}
	label := Truncate("["+tag+"]", maxWidth)
	return lipgloss.NewStyle().Foreground(s.categoryColor(cat)).Bold(true).Render(label)
}
