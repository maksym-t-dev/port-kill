// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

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
	"github.com/maksym-t-dev/port-kill/internal/testutil"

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
		Port:         65535,
		Protocol:     ports.ProtoTCP,
		Family:       "IPv4",
		LocalAddr:    "127.0.0.1",
		Status:       "LISTEN",
		PID:          999999,
		ProcessName:  "very-long-development-server-process.exe",
		Tag:          "SuperLongFrameworkTag",
		Category:     ports.CategoryWeb,
		Cmdline:      "node --inspect=0.0.0.0:9229 ./very/long/path/to/server/index.js --port=65535",
		Cwd:          "/Users/developer/workspace/my-very-long-project-name",
		IsSystem:     true,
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

	// Verify search mode (empty, with match badge + LISTEN hint, and zero results),
	// help modal, and confirm modal also fit narrow and wide widths.
	app.Update(tea.WindowSizeMsg{Width: 45, Height: 24})
	app.mode = modeSearch
	for idx, line := range strings.Split(app.View(), "\n") {
		if lw := lipgloss.Width(line); lw > 45 {
			t.Fatalf("search mode width 45: line %d visual width %d > 45:\n%s", idx, lw, line)
		}
	}
	for _, query := range []string{"9229", "44444", "postgres"} {
		app.search.SetValue(query)
		app.rebuildFiltered("")
		for _, mode := range []uiMode{modeSearch, modeNormal} {
			app.mode = mode
			for _, w := range []int{45, 50, 60, 70, 79, 80, 100, 120} {
				app.Update(tea.WindowSizeMsg{Width: w, Height: 28})
				view := app.View()
				for idx, line := range strings.Split(view, "\n") {
					if lw := lipgloss.Width(line); lw > w {
						t.Fatalf("mode %v search %q width %d: line %d visual width %d > %d:\n%s", mode, query, w, idx, lw, w, line)
					}
				}
			}
		}
	}
	app.search.SetValue("")
	app.rebuildFiltered("")
	app.Update(tea.WindowSizeMsg{Width: 45, Height: 24})
	app.mode = modeHelp
	helpAt45 := app.View()
	for idx, line := range strings.Split(helpAt45, "\n") {
		if lw := lipgloss.Width(line); lw > 45 {
			t.Fatalf("help mode width 45: line %d visual width %d > 45:\n%s", idx, lw, line)
		}
	}
	if !strings.Contains(helpAt45, "No warranty.") || !strings.Contains(helpAt45, "GPL-3.0-only") {
		t.Fatalf("expected GPL-3.0-only warranty summary in narrow help screen, got:\n%s", helpAt45)
	}
	app.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	helpAt80 := app.View()
	if !strings.Contains(helpAt80, "No warranty. Redistributable under GPL-3.0-only.") {
		t.Fatalf("expected full warranty line in help screen at width 80, got:\n%s", helpAt80)
	}
	app.Update(tea.WindowSizeMsg{Width: 45, Height: 24})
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

func TestAppScanSeqDropsOutOfOrderResults(t *testing.T) {
	oldEntries := []ports.PortEntry{
		{Port: 3000, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", Status: "LISTEN", PID: 1001, ProcessName: "old.exe"},
	}
	newEntries := []ports.PortEntry{
		{Port: 4000, Protocol: ports.ProtoTCP, LocalAddr: "127.0.0.1", Status: "LISTEN", PID: 2002, ProcessName: "new.exe"},
	}

	app := NewApp(&stubScanner{entries: oldEntries}, &stubKiller{}, config.Default(), "")
	app.Update(tea.WindowSizeMsg{Width: 100, Height: 28})

	// Launch scan 1, then scan 2 before scan 1 completes.
	cmd1 := app.scanCmd()
	if app.scanSeq != 1 {
		t.Fatalf("expected scanSeq=1, got %d", app.scanSeq)
	}
	app.scanning = true
	_ = app.scanCmd()
	if app.scanSeq != 2 {
		t.Fatalf("expected scanSeq=2, got %d", app.scanSeq)
	}

	// Out-of-order stale scan 1 result must be discarded without clearing scanning flag.
	staleMsg := cmd1().(scanMsg)
	app.Update(staleMsg)
	if !app.scanning {
		t.Fatal("expected scanning to remain true when stale scanMsg is discarded")
	}
	if len(app.entries) != 0 {
		t.Fatalf("expected stale scanMsg not to populate entries, got %+v", app.entries)
	}

	// Stale error must also be discarded without toast.
	app.Update(scanMsg{seq: 1, err: errors.New("stale timeout")})
	if app.toastText != "" {
		t.Fatalf("expected stale scan error not to set toast, got %q", app.toastText)
	}

	// Current scan 2 result is accepted and stops scanning.
	app.Update(scanMsg{seq: 2, entries: newEntries})
	if app.scanning {
		t.Fatal("expected scanning=false after matching scanSeq arrives")
	}
	if len(app.entries) != 1 || app.entries[0].Port != 4000 {
		t.Fatalf("expected newEntries to be applied, got %+v", app.entries)
	}

	// Late scan 1 result arriving after scan 2 is still discarded.
	app.Update(staleMsg)
	if len(app.entries) != 1 || app.entries[0].Port != 4000 {
		t.Fatalf("expected late stale scanMsg not to overwrite newer entries, got %+v", app.entries)
	}

	// Zero-seq scanMsg remains accepted for synthetic unit tests.
	app.Update(scanMsg{entries: oldEntries})
	if len(app.entries) != 1 || app.entries[0].Port != 3000 {
		t.Fatalf("expected seq=0 scanMsg to be accepted, got %+v", app.entries)
	}
}

func TestAppSanitizesExternalFieldsAndMasksInspectorSecrets(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:           3000,
			Protocol:       ports.ProtoTCP,
			Family:         "IPv4",
			LocalAddr:      "127.0.0.1\u202E",
			Status:         "LISTEN",
			PID:            4242,
			PPID:           100,
			ParentName:     "bash\x1b[31m",
			ProcessName:    "node\x1b[2J\x1b[31m.exe",
			Tag:            "Vite\x1b]0;EvilTagTitle\x07",
			Category:       ports.CategoryWeb,
			Cmdline:        "node app.js --token=supersecret123 --password \"hunter2\" --port=3000\x1b]0;EvilCmdTitle\x07",
			Cwd:            "/app\u202E/dir\x1b[31m",
			ContainerName:  "web\x1b[33m-api",
			ContainerImage: "node:\x1b[31m22",
			IsSystem:       true,
			SystemReason:   "Kernel\x1b]0;EvilReasonTitle\x07",
		},
	}

	app := NewApp(&stubScanner{entries: entries}, &stubKiller{}, config.Default(), "")
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	app.Update(scanMsg{entries: entries})
	app.Update(app.setToast("err\x1b]0;EvilToastTitle\x07", toastError))

	view := app.View()
	for _, forbidden := range []string{
		"EvilTagTitle",
		"EvilCmdTitle",
		"EvilReasonTitle",
		"EvilToastTitle",
		"\u202E",
		"supersecret123",
		"hunter2",
	} {
		if strings.Contains(view, forbidden) {
			t.Fatalf("expected %q to be stripped/masked from TUI view, got:\n%s", forbidden, view)
		}
	}
	for _, want := range []string{
		"node.exe",
		"Vite",
		"--token=***",
		`--password "***"`,
		"--port=3000",
		"web-api (node:22)",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in sanitized TUI view, got:\n%s", want, view)
		}
	}

	// Confirm screen also sanitizes process name and system reason.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if app.mode != modeConfirm {
		t.Fatalf("expected modeConfirm, got %v", app.mode)
	}
	confirmView := app.View()
	if strings.Contains(confirmView, "EvilReasonTitle") || strings.Contains(confirmView, "\x1b]0;") {
		t.Fatalf("expected confirm screen to sanitize external text, got:\n%s", confirmView)
	}
	if !strings.Contains(confirmView, "node.exe") || !strings.Contains(confirmView, "Kernel") {
		t.Fatalf("expected clean process and reason in confirm screen, got:\n%s", confirmView)
	}
}

func TestFilterAndRankRelevanceOverridesSort(t *testing.T) {
	pidWith3000 := testutil.SafePID(15000) // 5030000 or 5030001; both contain "3000"
	entries := []ports.PortEntry{
		{
			Port:        80,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "0.0.0.0",
			Status:      "LISTEN",
			PID:         testutil.SafePID(1),
			ProcessName: "proxy.exe",
			Cmdline:     "proxy --upstream=127.0.0.1:3000",
			MemoryRSS:   900 << 20,
		},
		{
			Port:        443,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "0.0.0.0",
			Status:      "LISTEN",
			PID:         pidWith3000,
			ProcessName: "worker.exe",
			Cmdline:     "worker serve",
			MemoryRSS:   600 << 20,
		},
		{
			Port:        30001,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(2),
			ProcessName: "api.exe",
			MemoryRSS:   300 << 20,
		},
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(3),
			ProcessName: "node.exe",
			Tag:         "Next.js",
			MemoryRSS:   10 << 20,
		},
	}

	// Empty query preserves SortPort and SortMemory ordering.
	byPort := FilterAndRank(entries, "", SortPort)
	wantEmptyPort := []uint32{80, 443, 3000, 30001}
	for i, want := range wantEmptyPort {
		if byPort[i].Entry.Port != want {
			t.Fatalf("empty query SortPort[%d]: want port %d, got %d", i, want, byPort[i].Entry.Port)
		}
	}

	byMem := FilterAndRank(entries, "   ", SortMemory)
	wantEmptyMem := []uint32{80, 443, 30001, 3000}
	for i, want := range wantEmptyMem {
		if byMem[i].Entry.Port != want {
			t.Fatalf("empty query SortMemory[%d]: want port %d, got %d", i, want, byMem[i].Entry.Port)
		}
	}

	// Active search ranks by Match.Tier first, overriding both SortPort and SortMemory.
	wantRankedPorts := []uint32{3000, 30001, 443, 80}
	wantFields := []ports.MatchField{
		ports.MatchPortExact,
		ports.MatchPortPref,
		ports.MatchPID,
		ports.MatchCmdline,
	}
	for _, field := range []SortField{SortPort, SortMemory} {
		ranked := FilterAndRank(entries, "3000", field)
		if len(ranked) != len(wantRankedPorts) {
			t.Fatalf("field=%v: expected %d ranked results, got %d", field, len(wantRankedPorts), len(ranked))
		}
		for i := range wantRankedPorts {
			if ranked[i].Entry.Port != wantRankedPorts[i] || ranked[i].Match.Field != wantFields[i] {
				t.Fatalf(
					"field=%v idx=%d: want port=%d field=%q, got port=%d field=%q",
					field, i, wantRankedPorts[i], wantFields[i], ranked[i].Entry.Port, ranked[i].Match.Field,
				)
			}
		}

		// FilterAndSort must stay consistent with FilterAndRank.
		sorted := FilterAndSort(entries, "3000", field)
		for i, want := range wantRankedPorts {
			if sorted[i].Port != want {
				t.Fatalf("FilterAndSort(%v)[%d]: want port %d, got %d", field, i, want, sorted[i].Port)
			}
		}
	}

	// Same-tier ties still respect sortField.
	tieEntries := []ports.PortEntry{
		{Port: 7000, Protocol: ports.ProtoTCP, PID: testutil.SafePID(4), Cmdline: "srv --target=3000", MemoryRSS: 50 << 20},
		{Port: 9000, Protocol: ports.ProtoTCP, PID: testutil.SafePID(5), Cmdline: "srv --target=3000", MemoryRSS: 500 << 20},
	}
	tieByPort := FilterAndRank(tieEntries, "3000", SortPort)
	if tieByPort[0].Entry.Port != 7000 {
		t.Fatalf("same-tier SortPort tie-break: want 7000 first, got %d", tieByPort[0].Entry.Port)
	}
	tieByMem := FilterAndRank(tieEntries, "3000", SortMemory)
	if tieByMem[0].Entry.Port != 9000 {
		t.Fatalf("same-tier SortMemory tie-break: want 9000 first, got %d", tieByMem[0].Entry.Port)
	}
}

func TestFilterAndRankStrictPortPrefix(t *testing.T) {
	entries := []ports.PortEntry{
		{Port: 3000, Protocol: ports.ProtoTCP, PID: testutil.SafePID(10), ProcessName: "node.exe"},
		{Port: 30001, Protocol: ports.ProtoTCP, PID: testutil.SafePID(11), ProcessName: "api.exe"},
		{Port: 13000, Protocol: ports.ProtoTCP, PID: testutil.SafePID(12), ProcessName: "sub.exe"},
		{Port: 443, Protocol: ports.ProtoTCP, PID: testutil.SafePID(15000), ProcessName: "pidmatch.exe"},
		{Port: 80, Protocol: ports.ProtoTCP, PID: testutil.SafePID(13), ProcessName: "cmdmatch.exe", Cmdline: "proxy --port=3000"},
	}

	for _, q := range []string{":3000", "port:3000"} {
		ranked := FilterAndRank(entries, q, SortPort)
		if len(ranked) != 2 {
			t.Fatalf("query %q: expected exactly 2 port matches (3000, 30001), got %+v", q, ranked)
		}
		if ranked[0].Entry.Port != 3000 || ranked[0].Match.Field != ports.MatchPortExact {
			t.Fatalf("query %q: expected exact match :3000 first, got %+v", q, ranked[0])
		}
		if ranked[1].Entry.Port != 30001 || ranked[1].Match.Field != ports.MatchPortPref {
			t.Fatalf("query %q: expected prefix match :30001 second, got %+v", q, ranked[1])
		}
	}
}

func TestMatchFieldBadgeAndLabel(t *testing.T) {
	cases := []struct {
		field     ports.MatchField
		wantBadge string
		wantLabel string
	}{
		{ports.MatchNone, "", ""},
		{ports.MatchPortExact, "", "port (exact)"},
		{ports.MatchPortPref, "", "port (prefix)"},
		{ports.MatchPortSub, "[Port]", "port (substring)"},
		{ports.MatchPID, "[PID]", "PID"},
		{ports.MatchCmdline, "[Cmd]", "cmdline"},
		{ports.MatchAddr, "[Addr]", "address"},
		{ports.MatchTag, "[Tag]", "tag"},
		{ports.MatchProcess, "[Proc]", "process"},
		{ports.MatchContainer, "[Ctr]", "container"},
	}
	for _, tc := range cases {
		if got := MatchFieldBadge(tc.field); got != tc.wantBadge {
			t.Fatalf("MatchFieldBadge(%q) = %q, want %q", tc.field, got, tc.wantBadge)
		}
		if got := MatchFieldLabel(tc.field); got != tc.wantLabel {
			t.Fatalf("MatchFieldLabel(%q) = %q, want %q", tc.field, got, tc.wantLabel)
		}
	}
}

func TestAppSearchMatchBadgesAndInspector(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(20),
			ProcessName: "node.exe",
			Tag:         "Next.js",
			Category:    ports.CategoryWeb,
			Cmdline:     "node next dev",
		},
		{
			Port:        8080,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(15000), // contains "3000"
			ProcessName: "worker.exe",
			Cmdline:     "worker serve",
		},
		{
			Port:        9090,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(21),
			ProcessName: "proxy.exe",
			Cmdline:     "proxy --target=3000",
		},
	}

	app := NewApp(&stubScanner{entries: entries}, &stubKiller{}, config.Default(), "")
	app.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	app.Update(scanMsg{entries: entries})

	// Type "3000" in search mode.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	for _, r := range "3000" {
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	app.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if len(app.filtered) != 3 || app.filtered[0].Port != 3000 || app.filtered[1].Port != 8080 || app.filtered[2].Port != 9090 {
		t.Fatalf("unexpected ranked order: %+v", app.filtered)
	}

	view0 := app.View()
	if !strings.Contains(view0, "[PID]") || !strings.Contains(view0, "[Cmd]") {
		t.Fatalf("expected [PID] and [Cmd] badges in table view, got:\n%s", view0)
	}
	if !strings.Contains(view0, "Match:") || !strings.Contains(view0, "port (exact)") {
		t.Fatalf("expected inspector match reason for exact port match, got:\n%s", view0)
	}

	// Move to PID match row (:8080) and verify inspector shows PID match reason.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	view1 := app.View()
	if !strings.Contains(view1, "Match:") || !strings.Contains(view1, "PID") {
		t.Fatalf("expected inspector match reason for PID match, got:\n%s", view1)
	}

	// Move to Cmdline match row (:9090) and verify inspector shows cmdline match reason.
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	view2 := app.View()
	if !strings.Contains(view2, "Match:") || !strings.Contains(view2, "cmdline") {
		t.Fatalf("expected inspector match reason for cmdline match, got:\n%s", view2)
	}

	// Clearing search removes badges and Match line.
	app.Update(tea.KeyMsg{Type: tea.KeyEsc})
	cleared := app.View()
	if strings.Contains(cleared, "[PID]") || strings.Contains(cleared, "[Cmd]") || strings.Contains(cleared, "Match:") {
		t.Fatalf("expected match badges and inspector Match line to clear on Esc, got:\n%s", cleared)
	}
}

func TestAppListenOnlySearchHint(t *testing.T) {
	noExactEntries := []ports.PortEntry{
		{
			Port:        8080,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(15000), // contains "3000"
			ProcessName: "worker.exe",
		},
		{
			Port:        9090,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(30),
			ProcessName: "proxy.exe",
			Cmdline:     "proxy --target=3000",
		},
	}

	cfg := config.Default()
	cfg.DefaultListenOnly = true
	app := NewApp(&stubScanner{entries: noExactEntries}, &stubKiller{}, cfg, "")
	app.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	app.Update(scanMsg{entries: noExactEntries})

	// Case 1: Port query with weak matches (PID/cmdline) but no exact port match in LISTEN mode.
	app.search.SetValue("3000")
	app.rebuildFiltered("")
	if len(app.filtered) != 2 {
		t.Fatalf("expected 2 weak matches for 3000, got %d", len(app.filtered))
	}
	viewWeak := app.View()
	if !strings.Contains(viewWeak, "press 'l' for ALL") || !strings.Contains(viewWeak, ":3000") {
		t.Fatalf("expected LISTEN-only hint for missing exact :3000, got:\n%s", viewWeak)
	}

	// Case 2: Zero results in LISTEN-only mode also shows the 'l' for ALL hint.
	app.search.SetValue("postgres")
	app.rebuildFiltered("")
	if len(app.filtered) != 0 {
		t.Fatalf("expected 0 results for postgres, got %d", len(app.filtered))
	}
	viewEmpty := app.View()
	if !strings.Contains(viewEmpty, "press 'l' for ALL") {
		t.Fatalf("expected LISTEN-only hint for 0 results, got:\n%s", viewEmpty)
	}

	// Case 3: Exact port match present suppresses the hint.
	withExact := append([]ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(31),
			ProcessName: "node.exe",
		},
	}, noExactEntries...)
	app.search.SetValue("3000")
	app.Update(scanMsg{entries: withExact})
	viewExact := app.View()
	if strings.Contains(viewExact, "press 'l' for ALL") {
		t.Fatalf("did not expect LISTEN-only hint when exact :3000 is listening, got:\n%s", viewExact)
	}

	// Case 4: In ALL mode (includeAll == true), hint is not shown even with 0 results or missing exact port.
	app.includeAll = true
	app.Update(scanMsg{entries: noExactEntries})
	viewAllWeak := app.View()
	if strings.Contains(viewAllWeak, "press 'l' for ALL") {
		t.Fatalf("did not expect LISTEN-only hint in ALL mode, got:\n%s", viewAllWeak)
	}
	app.search.SetValue("postgres")
	app.rebuildFiltered("")
	viewAllEmpty := app.View()
	if strings.Contains(viewAllEmpty, "press 'l' for ALL") {
		t.Fatalf("did not expect LISTEN-only hint for 0 results in ALL mode, got:\n%s", viewAllEmpty)
	}
}

func TestAppSearchResetsScrollToTopRankedMatch(t *testing.T) {
	entry3000 := ports.PortEntry{
		Port:        3000,
		Protocol:    ports.ProtoTCP,
		Family:      "IPv4",
		LocalAddr:   "127.0.0.1",
		Status:      "LISTEN",
		PID:         testutil.SafePID(1),
		ProcessName: "node.exe",
		Tag:         "Next.js",
		Category:    ports.CategoryWeb,
	}
	entry8080 := ports.PortEntry{
		Port:        8080,
		Protocol:    ports.ProtoTCP,
		Family:      "IPv4",
		LocalAddr:   "127.0.0.1",
		Status:      "LISTEN",
		PID:         testutil.SafePID(15000), // contains "3000" -> Tier 4 PID match
		ProcessName: "worker.exe",
	}

	entries := make([]ports.PortEntry, 0, 22)
	entries = append(entries, entry3000)
	for i := 0; i < 20; i++ {
		entries = append(entries, ports.PortEntry{
			Port:        uint32(4001 + i),
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(int32(100 + i)),
			ProcessName: "svc.exe",
		})
	}
	entries = append(entries, entry8080)

	app := NewApp(&stubScanner{entries: entries}, &stubKiller{}, config.Default(), "")
	app.Update(tea.WindowSizeMsg{Width: 100, Height: 22})
	app.Update(scanMsg{entries: entries})

	// Scroll down past the first viewport onto the last entry (:8080).
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
	if app.cursor <= 10 || app.offset <= 5 {
		t.Fatalf("expected scrolled position (cursor > 10, offset > 5), got cursor=%d offset=%d", app.cursor, app.offset)
	}
	if cur, ok := app.currentEntry(); !ok || cur.Port != 8080 {
		t.Fatalf("expected cursor on :8080 before search, got %+v (ok=%v)", cur, ok)
	}

	// Enter search mode and type "3000" -> must reset cursor/offset to 0 and render #1 match (:3000).
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	for _, r := range "3000" {
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}

	if len(app.filtered) != 2 {
		t.Fatalf("expected 2 matches (:3000 and :8080), got %d", len(app.filtered))
	}
	if app.filtered[0].Port != 3000 || app.filtered[1].Port != 8080 {
		t.Fatalf("expected ranked order [:3000, :8080], got [:%d, :%d]", app.filtered[0].Port, app.filtered[1].Port)
	}
	if app.cursor != 0 || app.offset != 0 {
		t.Fatalf("expected cursor=0 and offset=0 after typing search, got cursor=%d offset=%d", app.cursor, app.offset)
	}

	view := app.View()
	if !strings.Contains(view, ":3000") {
		t.Fatalf("expected #1 ranked match :3000 to be visibly rendered in View(), got:\n%s", view)
	}
	if !strings.Contains(view, ":8080") {
		t.Fatalf("expected #2 ranked match :8080 to be visibly rendered in View(), got:\n%s", view)
	}
}

func TestClampCursorAndRebuildFilteredClampsStaleOffset(t *testing.T) {
	entry3000 := ports.PortEntry{
		Port:        3000,
		Protocol:    ports.ProtoTCP,
		Family:      "IPv4",
		LocalAddr:   "127.0.0.1",
		Status:      "LISTEN",
		PID:         testutil.SafePID(1),
		ProcessName: "node.exe",
	}
	entry8080 := ports.PortEntry{
		Port:        8080,
		Protocol:    ports.ProtoTCP,
		Family:      "IPv4",
		LocalAddr:   "127.0.0.1",
		Status:      "LISTEN",
		PID:         testutil.SafePID(15000), // contains "3000"
		ProcessName: "worker.exe",
	}

	app := NewApp(&stubScanner{entries: []ports.PortEntry{entry3000, entry8080}}, &stubKiller{}, config.Default(), "")
	app.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	app.Update(scanMsg{entries: []ports.PortEntry{entry3000, entry8080}})

	// Simulate stale scroll offset > 0 while preserving index 1 (:8080) in a 2-item filtered list.
	app.search.SetValue("3000")
	app.cursor = 15
	app.offset = 10
	app.rebuildFiltered(entry8080.Key())

	if len(app.filtered) != 2 {
		t.Fatalf("expected 2 filtered entries, got %d", len(app.filtered))
	}
	if app.cursor != 1 {
		t.Fatalf("expected preserved cursor=1 for :8080, got %d", app.cursor)
	}
	if app.offset != 0 {
		t.Fatalf("expected stale offset to clamp to max(0, len-vis)=0, got %d", app.offset)
	}
	view := app.View()
	if !strings.Contains(view, ":3000") || !strings.Contains(view, ":8080") {
		t.Fatalf("expected both :3000 and :8080 visible after offset clamp, got:\n%s", view)
	}

	// Direct clampCursor check with stale offset == 1 on index 1 of a 2-item list.
	app.cursor = 1
	app.offset = 1
	app.clampCursor()
	if app.offset != 0 {
		t.Fatalf("clampCursor: expected offset=0 for 2-item list when vis>=2, got %d", app.offset)
	}

	// Missing preserveKey resets cursor and offset to 0.
	app.cursor = 1
	app.offset = 5
	app.rebuildFiltered("missing-key")
	if app.cursor != 0 || app.offset != 0 {
		t.Fatalf("expected missing preserveKey to reset cursor=0 offset=0, got cursor=%d offset=%d", app.cursor, app.offset)
	}
}

func TestAppSearchHintModeWordingAndHelpOverlayPrefixes(t *testing.T) {
	noExactEntries := []ports.PortEntry{
		{
			Port:        8080,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(15000), // contains "3000"
			ProcessName: "worker.exe",
		},
	}

	cfg := config.Default()
	cfg.DefaultListenOnly = true
	app := NewApp(&stubScanner{entries: noExactEntries}, &stubKiller{}, cfg, "")
	app.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	app.Update(scanMsg{entries: noExactEntries})

	// In modeSearch, port miss hint tells user to press Enter before 'l'.
	app.mode = modeSearch
	app.search.SetValue("3000")
	app.rebuildFiltered("")

	wideSearchPortHint := app.listenHintForSearch(80)
	if !strings.Contains(wideSearchPortHint, "Enter") || !strings.Contains(wideSearchPortHint, "'l'") || !strings.Contains(wideSearchPortHint, ":3000") {
		t.Fatalf("expected modeSearch port hint to mention Enter, 'l', and :3000, got %q", wideSearchPortHint)
	}
	if strings.Contains(wideSearchPortHint, "press 'l'") {
		t.Fatalf("modeSearch hint should not say 'press 'l'' directly, got %q", wideSearchPortHint)
	}

	// Narrow fallback in modeSearch still fits within maxW and mentions Enter and 'l'.
	narrowSearchPortHint := app.listenHintForSearch(37)
	if lipgloss.Width(narrowSearchPortHint) > 37 {
		t.Fatalf("narrow modeSearch port hint exceeded width 37: %q (w=%d)", narrowSearchPortHint, lipgloss.Width(narrowSearchPortHint))
	}
	if !strings.Contains(narrowSearchPortHint, "Enter") || !strings.Contains(narrowSearchPortHint, "'l'") {
		t.Fatalf("expected narrow modeSearch port hint to mention Enter and 'l', got %q", narrowSearchPortHint)
	}

	// Non-port empty query in modeSearch also mentions Enter and 'l'.
	app.search.SetValue("postgres")
	app.rebuildFiltered("")
	wideSearchEmptyHint := app.listenHintForSearch(80)
	if !strings.Contains(wideSearchEmptyHint, "Enter") || !strings.Contains(wideSearchEmptyHint, "'l'") {
		t.Fatalf("expected modeSearch empty hint to mention Enter and 'l', got %q", wideSearchEmptyHint)
	}
	narrowSearchEmptyHint := app.listenHintForSearch(37)
	if lipgloss.Width(narrowSearchEmptyHint) > 37 {
		t.Fatalf("narrow modeSearch empty hint exceeded width 37: %q (w=%d)", narrowSearchEmptyHint, lipgloss.Width(narrowSearchEmptyHint))
	}
	if !strings.Contains(narrowSearchEmptyHint, "Enter") || !strings.Contains(narrowSearchEmptyHint, "'l'") {
		t.Fatalf("expected narrow modeSearch empty hint to mention Enter and 'l', got %q", narrowSearchEmptyHint)
	}

	// In modeNormal, hints keep "press 'l' for ALL".
	app.mode = modeNormal
	normalEmptyHint := app.listenHintForSearch(80)
	if !strings.Contains(normalEmptyHint, "press 'l' for ALL") {
		t.Fatalf("expected modeNormal empty hint to say \"press 'l' for ALL\", got %q", normalEmptyHint)
	}
	app.search.SetValue("3000")
	app.rebuildFiltered("")
	normalPortHint := app.listenHintForSearch(80)
	if !strings.Contains(normalPortHint, "press 'l' for ALL") || !strings.Contains(normalPortHint, ":3000") {
		t.Fatalf("expected modeNormal port hint to say \"press 'l' for ALL\" and :3000, got %q", normalPortHint)
	}

	// Help overlay documents port: and container: prefixes and fits widths 45..120.
	app.mode = modeHelp
	for _, w := range []int{45, 60, 80, 120} {
		helpView := app.renderHelpScreen(w)
		for idx, line := range strings.Split(helpView, "\n") {
			if lw := lipgloss.Width(line); lw > w {
				t.Fatalf("renderHelpScreen(%d): line %d visual width %d > %d:\n%s", w, idx, lw, w, line)
			}
		}
		if w >= 60 {
			if !strings.Contains(helpView, "port:") || !strings.Contains(helpView, "container:") {
				t.Fatalf("renderHelpScreen(%d): expected port: and container: prefixes, got:\n%s", w, helpView)
			}
		}
	}
}

type stubSafeKillCall struct {
	pid  int32
	opts process.KillOptions
}

type stubSafeKiller struct {
	stubKiller
	safeCalls []stubSafeKillCall
}

func (k *stubSafeKiller) KillWithOptions(_ context.Context, pid int32, opts process.KillOptions) process.KillResult {
	k.safeCalls = append(k.safeCalls, stubSafeKillCall{pid: pid, opts: opts})
	return process.KillResult{PID: pid, KilledCount: 1}
}

func TestAppKillCmdForwardsExpectedCreateTimeAndBadgeSanitizes(t *testing.T) {
	pid := testutil.SafePID(77)
	killer := &stubSafeKiller{}
	app := NewApp(&stubScanner{}, killer, config.Default(), "")

	targets := []ports.PortEntry{
		{Port: 3000, Protocol: ports.ProtoTCP, PID: pid, ProcessName: "node.exe", CreateTime: 1700000555666},
	}
	msg := app.killCmd(targets, process.ModeTree)()
	if _, ok := msg.(killDoneMsg); !ok {
		t.Fatalf("expected killDoneMsg, got %T", msg)
	}
	if len(killer.calls) != 0 {
		t.Fatalf("expected KillWithOptions instead of Kill, got %+v", killer.calls)
	}
	if len(killer.safeCalls) != 1 ||
		killer.safeCalls[0].pid != pid ||
		killer.safeCalls[0].opts.Mode != process.ModeTree ||
		killer.safeCalls[0].opts.ExpectedCreateTime != 1700000555666 {
		t.Fatalf("unexpected safeCalls: %+v", killer.safeCalls)
	}

	badge := app.styles.CategoryBadge(ports.CategoryWeb, "Vite\x1b[31m\x1b]0;Evil\x07\u202E")
	if strings.Contains(badge, "\x1b]0;") || strings.Contains(badge, "Evil") || strings.Contains(badge, "\u202E") {
		t.Fatalf("CategoryBadge did not sanitize ANSI/OSC/BiDi: %q", badge)
	}
	if !strings.Contains(badge, "Vite") {
		t.Fatalf("expected sanitized tag text 'Vite' in badge, got %q", badge)
	}
}
