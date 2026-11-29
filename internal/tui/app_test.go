package tui

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type stubScanner struct {
	entries []ports.PortEntry
}

func (s *stubScanner) Scan(_ context.Context, _ ports.ScanOptions) ([]ports.PortEntry, error) {
	return s.entries, nil
}

type killCall struct {
	pid  int32
	mode process.KillMode
}

type stubKiller struct {
	calls []killCall
}

func (k *stubKiller) Kill(_ context.Context, pid int32, mode process.KillMode) process.KillResult {
	k.calls = append(k.calls, killCall{pid: pid, mode: mode})
	return process.KillResult{PID: pid, KilledCount: 1}
}

func sampleEntries() []ports.PortEntry {
	return []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "0.0.0.0",
			Status:      "LISTEN",
			PID:         1001,
			ProcessName: "node.exe",
			Tag:         "Next.js",
			Category:    ports.CategoryWeb,
			Cmdline:     "node next dev -p 3000",
		},
		{
			Port:         445,
			Protocol:     ports.ProtoTCP,
			Family:       "IPv4",
			LocalAddr:    "0.0.0.0",
			Status:       "LISTEN",
			PID:          4,
			ProcessName:  "System",
			Tag:          "System",
			Category:     ports.CategorySystem,
			IsSystem:     true,
			SystemReason: "Windows Kernel (PID 4)",
		},
		{
			Port:        5173,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         2002,
			ProcessName: "node.exe",
			Tag:         "Vite",
			Category:    ports.CategoryWeb,
			Cmdline:     "node vite",
		},
	}
}

func TestAppInstantKillNormalAndConfirmSystem(t *testing.T) {
	scanner := &stubScanner{entries: sampleEntries()}
	killer := &stubKiller{}
	app := NewApp(scanner, killer, config.Default(), "")

	// Load window size and initial entries
	app.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	app.Update(scanMsg{entries: sampleEntries()})

	if len(app.filtered) != 3 {
		t.Fatalf("expected 3 sorted entries, got %d", len(app.filtered))
	}
	// Sorted by port: 445 (System), 3000 (Next.js), 5173 (Vite)
	if app.filtered[0].Port != 445 {
		t.Fatalf("expected port 445 first, got %d", app.filtered[0].Port)
	}

	// Row 0 is system process -> pressing x should open confirmation modal, not kill immediately
	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if app.mode != modeConfirm {
		t.Fatalf("expected modeConfirm for system process, got %v", app.mode)
	}
	if len(killer.calls) != 0 || cmd != nil {
		t.Fatal("expected no kill call before confirmation")
	}

	// Cancel confirmation with n
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if app.mode != modeNormal {
		t.Fatalf("expected modeNormal after cancel, got %v", app.mode)
	}

	// Move down to :3000 (normal dev process) and press x -> instant kill!
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	_, killTeaCmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if app.mode != modeNormal {
		t.Fatalf("expected instant kill without confirmation for dev process, mode=%v", app.mode)
	}
	if killTeaCmd == nil {
		t.Fatal("expected killCmd to be returned for dev process")
	}
	msg := killTeaCmd()
	app.Update(msg)

	if len(killer.calls) != 1 || killer.calls[0].pid != 1001 || killer.calls[0].mode != process.ModeGraceful {
		t.Fatalf("unexpected killer calls: %+v", killer.calls)
	}
}

func TestAppSearchFilterAndRender(t *testing.T) {
	scanner := &stubScanner{entries: sampleEntries()}
	killer := &stubKiller{}
	app := NewApp(scanner, killer, config.Default(), "")

	app.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	app.Update(scanMsg{entries: sampleEntries()})

	// Enter search mode and type "vite"
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	for _, r := range "vite" {
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if len(app.filtered) != 1 || app.filtered[0].Port != 5173 {
		t.Fatalf("expected filtered to contain only port 5173, got %+v", app.filtered)
	}

	view := app.View()
	if !strings.Contains(view, ":5173") || !strings.Contains(view, "Vite") {
		t.Fatalf("expected rendered view to include :5173 and Vite, got:\n%s", view)
	}

	// Narrow terminal should not panic
	app.Update(tea.WindowSizeMsg{Width: 40, Height: 10})
	_ = app.View()
}

func TestTruncateAndPadRightWideCharacters(t *testing.T) {
	samples := []string{
		"🔒:445",
		"🔒:65535",
		"★:3000",
		"日本語テスト",
		"node.exe",
	}

	for _, s := range samples {
		for maxW := 0; maxW <= 12; maxW++ {
			got := Truncate(s, maxW)
			if w := lipgloss.Width(got); w > maxW {
				t.Fatalf("Truncate(%q, %d) = %q has visual width %d > %d", s, maxW, got, w, maxW)
			}
		}
		for padW := 1; padW <= 12; padW++ {
			got := PadRight(s, padW)
			if w := lipgloss.Width(got); w != padW {
				t.Fatalf("PadRight(%q, %d) = %q has visual width %d != %d", s, padW, got, w, padW)
			}
		}
	}

	// Ensure 🔒:445 and :3000 align to the exact same visual width.
	a := PadRight("🔒:445", 9)
	b := PadRight(":3000", 9)
	if lipgloss.Width(a) != 9 || lipgloss.Width(b) != 9 {
		t.Fatalf("expected equal visual width 9, got %d and %d", lipgloss.Width(a), lipgloss.Width(b))
	}
}

func TestRenderFooterANSISafe(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("CLICOLOR_FORCE", "1")
	r := lipgloss.NewRenderer(io.Discard)

	scanner := &stubScanner{entries: sampleEntries()}
	killer := &stubKiller{}
	app := NewApp(scanner, killer, config.Default(), "")
	app.styles.HelpBar = r.NewStyle().Foreground(app.styles.Theme.Subtle)
	app.styles.ToastSuccess = r.NewStyle().Bold(true).Foreground(app.styles.Theme.Green)

	app.toastText = "✓ Killed a-very-long-process-name.exe (PID 99999) on :3000 (+12 child)"
	app.toastLevel = toastSuccess

	for _, w := range []int{25, 45, 60, 80, 120} {
		out := app.renderFooter(w)
		lines := strings.Split(out, "\n")
		if len(lines) != 2 {
			t.Fatalf("renderFooter(%d): expected 2 lines (toast + help), got %d", w, len(lines))
		}
		for _, line := range lines {
			if lw := lipgloss.Width(line); lw > w {
				t.Fatalf("renderFooter(%d) line visual width %d > %d: %q", w, lw, w, line)
			}
			if !strings.Contains(line, "\x1b[") {
				t.Fatalf("renderFooter(%d) expected ANSI color escapes to be active in test, got %q", w, line)
			}
			if !strings.HasSuffix(line, "\x1b[0m") && !strings.HasSuffix(line, "\x1b[m") {
				t.Fatalf("renderFooter(%d) cut ANSI reset sequence: %q", w, line)
			}
		}
	}
}

func TestAppResponsiveWidthsNoOverflow(t *testing.T) {
	entries := sampleEntries()
	entries = append(entries, ports.PortEntry{
		Port:        65535,
		Protocol:    ports.ProtoTCP,
		Family:      "IPv4",
		LocalAddr:   "127.0.0.1",
		Status:      "LISTEN",
		PID:         999999,
		ProcessName: "very-long-development-server-process.exe",
		Tag:         "SuperLongFrameworkTag",
		Category:    ports.CategoryWeb,
		Cmdline:     "node --inspect=0.0.0.0:9229 ./very/long/path/to/server/index.js --port=65535",
		Cwd:         "/Users/developer/workspace/my-very-long-project-name",
		IsSystem:    true,
		SystemReason: "Protected Service",
	})

	scanner := &stubScanner{entries: entries}
	killer := &stubKiller{}
	app := NewApp(scanner, killer, config.Default(), "")
	app.Update(scanMsg{entries: entries})

	// Select two rows to also exercise selection column and selected pill in header.
	app.selected[entries[0].Key()] = true
	app.selected[entries[1].Key()] = true

	// Too narrow (< 45) shows narrow notice.
	app.Update(tea.WindowSizeMsg{Width: 44, Height: 24})
	if !strings.Contains(app.View(), "Terminal too narrow") {
		t.Fatalf("expected narrow terminal notice at width 44, got:\n%s", app.View())
	}

	for _, w := range []int{45, 50, 60, 70, 79, 80, 100, 120} {
		app.Update(tea.WindowSizeMsg{Width: w, Height: 28})
		view := app.View()
		for idx, line := range strings.Split(view, "\n") {
			if lw := lipgloss.Width(line); lw > w {
				t.Fatalf("width %d: line %d visual width %d > %d:\n%s", w, idx, lw, w, line)
			}
		}
	}

	// Verify search mode, help modal, and confirm modal also fit narrow widths.
	app.Update(tea.WindowSizeMsg{Width: 45, Height: 24})
	app.mode = modeSearch
	for idx, line := range strings.Split(app.View(), "\n") {
		if lw := lipgloss.Width(line); lw > 45 {
			t.Fatalf("search mode width 45: line %d visual width %d > 45:\n%s", idx, lw, line)
		}
	}
	app.mode = modeHelp
	for idx, line := range strings.Split(app.View(), "\n") {
		if lw := lipgloss.Width(line); lw > 45 {
			t.Fatalf("help mode width 45: line %d visual width %d > 45:\n%s", idx, lw, line)
		}
	}
	app.mode = modeConfirm
	app.confirm = &confirmPayload{
		targets: entries[:1],
		mode:    process.ModeTree,
		reasons: []string{"System (PID 4): Windows Kernel"},
	}
	for idx, line := range strings.Split(app.View(), "\n") {
		if lw := lipgloss.Width(line); lw > 45 {
			t.Fatalf("confirm mode width 45: line %d visual width %d > 45:\n%s", idx, lw, line)
		}
	}
}

func TestAppPrunesStaleSelectedOnScan(t *testing.T) {
	entries := sampleEntries()
	scanner := &stubScanner{entries: entries}
	killer := &stubKiller{}
	app := NewApp(scanner, killer, config.Default(), "")

	app.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	app.Update(scanMsg{entries: entries})

	key3000 := entries[0].Key() // PID 1001
	key5173 := entries[2].Key() // PID 2002
	app.selected[key3000] = true
	app.selected[key5173] = true

	// Next scan no longer contains PID 1001 (:3000).
	updated := []ports.PortEntry{entries[1], entries[2]}
	app.Update(scanMsg{entries: updated})

	if app.selected[key3000] {
		t.Fatalf("expected stale selection %q to be pruned after scan", key3000)
	}
	if !app.selected[key5173] {
		t.Fatalf("expected live selection %q to remain after scan", key5173)
	}
	if len(app.selected) != 1 {
		t.Fatalf("expected 1 selected entry, got %d", len(app.selected))
	}
}

func TestAppPartialBatchKillShowsWarning(t *testing.T) {
	entries := sampleEntries()
	scanner := &stubScanner{entries: entries}
	killer := &stubKiller{}
	app := NewApp(scanner, killer, config.Default(), "")

	app.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	app.Update(scanMsg{entries: entries})

	app.Update(killDoneMsg{
		targets: []ports.PortEntry{entries[0], entries[1]},
		mode:    process.ModeGraceful,
		results: []process.KillResult{
			{PID: entries[0].PID, KilledCount: 1},
			{PID: entries[1].PID, Err: errors.New("access denied")},
		},
	})

	if app.toastLevel != toastWarning {
		t.Fatalf("expected toastWarning on partial batch kill, got level=%v text=%q", app.toastLevel, app.toastText)
	}
	if !strings.Contains(app.toastText, "1 succeeded") || !strings.Contains(app.toastText, "1 failed") {
		t.Fatalf("expected succeeded and failed counts in toast, got %q", app.toastText)
	}
	if !strings.Contains(app.toastText, "access denied") {
		t.Fatalf("expected error detail in toast, got %q", app.toastText)
	}
}

func TestAppThemeSwitchSavesConfig(t *testing.T) {
	scanner := &stubScanner{entries: sampleEntries()}
	killer := &stubKiller{}
	app := NewApp(scanner, killer, config.Default(), "")

	var saved []config.Config
	app.saveConfig = func(cfg config.Config) error {
		saved = append(saved, cfg)
		return nil
	}

	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})

	if app.cfg.Theme != "catppuccin" {
		t.Fatalf("expected cfg.Theme to update to catppuccin, got %q", app.cfg.Theme)
	}
	if len(saved) != 1 || saved[0].Theme != "catppuccin" {
		t.Fatalf("expected saveConfig to be called with catppuccin, got %+v", saved)
	}

	// Save failure should not block theme switch.
	app.saveConfig = func(cfg config.Config) error {
		return errors.New("disk read-only")
	}
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if app.cfg.Theme != "nord" {
		t.Fatalf("expected cfg.Theme to still advance to nord on save error, got %q", app.cfg.Theme)
	}
	if !strings.Contains(app.toastText, "save failed") {
		t.Fatalf("expected save failure notice in toast, got %q", app.toastText)
	}
}
