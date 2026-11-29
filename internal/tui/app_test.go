package tui

import (
	"context"
	"strings"
	"testing"

	"portkill/internal/config"
	"portkill/internal/ports"
	"portkill/internal/process"

	tea "github.com/charmbracelet/bubbletea"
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
