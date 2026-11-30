// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func runeKey(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func runAction(t *testing.T, app *App, key tea.KeyMsg) {
	t.Helper()
	prevID := app.toastID
	_, cmd := app.Update(key)
	// Synchronous validation warnings already increment toastID and return a 4s clearToastMsg tick.
	if app.toastID != prevID || cmd == nil {
		return
	}
	if msg := cmd(); msg != nil {
		app.Update(msg)
	}
}

func setupActionApp(entries []ports.PortEntry) (*App, *stubKiller) {
	scanner := &stubScanner{entries: entries}
	killer := &stubKiller{}
	app := NewApp(scanner, killer, config.Default(), "")
	app.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	app.Update(scanMsg{entries: entries})
	return app, killer
}

func TestActionOpenBrowserTCPAndUDP(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "0.0.0.0",
			Status:      "LISTEN",
			PID:         1001,
			ProcessName: "node.exe",
			Tag:         "Next.js",
		},
		{
			Port:        5353,
			Protocol:    ports.ProtoUDP,
			Family:      "IPv4",
			LocalAddr:   "0.0.0.0",
			PID:         1002,
			ProcessName: "mdnsresponder",
		},
		{
			Port:        9000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1/bad",
			Status:      "LISTEN",
			PID:         1003,
			ProcessName: "weird",
		},
		{
			Port:        5432,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "ESTABLISHED",
			PID:         1004,
			ProcessName: "psql",
		},
	}

	app, _ := setupActionApp(entries)

	var openedURLs []string
	var openErr error
	app.openURL = func(rawURL string) error {
		openedURLs = append(openedURLs, rawURL)
		return openErr
	}

	// Row 0: TCP :3000 -> calls openURL("http://localhost:3000") + success toast
	runAction(t, app, runeKey('o'))
	if len(openedURLs) != 1 || openedURLs[0] != "http://localhost:3000" {
		t.Fatalf("expected openURL([http://localhost:3000]), got %v", openedURLs)
	}
	if app.toastLevel != toastSuccess {
		t.Fatalf("expected toastSuccess, got level=%v text=%q", app.toastLevel, app.toastText)
	}
	if !strings.Contains(app.toastText, "http://localhost:3000") {
		t.Fatalf("expected URL in toastText, got %q", app.toastText)
	}

	// Hook failure -> error toast
	openErr = errors.New("browser missing")
	runAction(t, app, runeKey('o'))
	if app.toastLevel != toastError || !strings.Contains(app.toastText, "browser missing") {
		t.Fatalf("expected error toast on openURL failure, got level=%v text=%q", app.toastLevel, app.toastText)
	}
	openErr = nil

	// Move to UDP :5353 -> must NOT call openURL, shows warning toast
	app.Update(runeKey('j'))
	if cur, ok := app.currentEntry(); !ok || cur.Port != 5353 {
		t.Fatalf("expected cursor on port 5353, got %+v", cur)
	}
	before := len(openedURLs)
	runAction(t, app, runeKey('o'))
	if len(openedURLs) != before {
		t.Fatalf("expected openURL not to be called for UDP port, got calls=%v", openedURLs)
	}
	if app.toastLevel != toastWarning || app.toastText != "Open URL requires a TCP port" {
		t.Fatalf("expected UDP warning toast, got level=%v text=%q", app.toastLevel, app.toastText)
	}

	// Move to ESTABLISHED TCP :5432 -> must NOT call openURL, shows warning toast
	app.Update(runeKey('j'))
	if cur, ok := app.currentEntry(); !ok || cur.Port != 5432 {
		t.Fatalf("expected cursor on port 5432, got %+v", cur)
	}
	before = len(openedURLs)
	runAction(t, app, runeKey('o'))
	if len(openedURLs) != before {
		t.Fatalf("expected openURL not to be called for ESTABLISHED TCP port, got calls=%v", openedURLs)
	}
	if app.toastLevel != toastWarning || app.toastText != "Open URL requires a listening TCP port" {
		t.Fatalf("expected non-listening TCP warning toast, got level=%v text=%q", app.toastLevel, app.toastText)
	}

	// Move to TCP :9000 with invalid addr -> BuildPortURL fails -> warning toast, no openURL call
	app.Update(runeKey('j'))
	before = len(openedURLs)
	runAction(t, app, runeKey('o'))
	if len(openedURLs) != before {
		t.Fatalf("expected openURL not to be called when BuildPortURL fails")
	}
	if app.toastLevel != toastWarning {
		t.Fatalf("expected toastWarning on invalid URL, got level=%v text=%q", app.toastLevel, app.toastText)
	}
}

func TestActionOpenCWD(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         1001,
			ProcessName: "node.exe",
			Cwd:         "   ",
		},
		{
			Port:        4000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         1002,
			ProcessName: "go.exe",
			Cwd:         "/workspace/api-server",
		},
	}

	app, _ := setupActionApp(entries)

	var openedFolders []string
	var folderErr error
	app.openFolder = func(dir string) error {
		openedFolders = append(openedFolders, dir)
		return folderErr
	}

	// Row 0: empty/blank CWD -> warning toast, no openFolder call
	runAction(t, app, runeKey('O'))
	if len(openedFolders) != 0 {
		t.Fatalf("expected no openFolder call for empty CWD, got %v", openedFolders)
	}
	if app.toastLevel != toastWarning || app.toastText != "No CWD available for this process" {
		t.Fatalf("expected CWD warning toast, got level=%v text=%q", app.toastLevel, app.toastText)
	}

	// Row 1: non-empty CWD -> calls openFolder + success toast
	app.Update(runeKey('j'))
	runAction(t, app, runeKey('O'))
	if len(openedFolders) != 1 || openedFolders[0] != "/workspace/api-server" {
		t.Fatalf("expected openFolder([/workspace/api-server]), got %v", openedFolders)
	}
	if app.toastLevel != toastSuccess || !strings.Contains(app.toastText, "/workspace/api-server") {
		t.Fatalf("expected success toast with CWD, got level=%v text=%q", app.toastLevel, app.toastText)
	}

	// Error from openFolder -> error toast
	folderErr = errors.New("permission denied")
	runAction(t, app, runeKey('O'))
	if app.toastLevel != toastError || !strings.Contains(app.toastText, "permission denied") {
		t.Fatalf("expected error toast on openFolder error, got level=%v text=%q", app.toastLevel, app.toastText)
	}
}

func TestActionCopyURLAndCmd(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         1001,
			ProcessName: "node.exe",
			Cmdline:     "  node server.js --port 3000  ",
			Exe:         "/usr/bin/node",
		},
		{
			Port:        4000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         1002,
			ProcessName: "worker.exe",
			Cmdline:     "",
			Exe:         "  /usr/local/bin/worker  ",
		},
		{
			Port:        5000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         1003,
			ProcessName: "hidden.exe",
		},
		{
			Port:        5353,
			Protocol:    ports.ProtoUDP,
			LocalAddr:   "0.0.0.0",
			PID:         1004,
			ProcessName: "udp.exe",
		},
		{
			Port:        6379,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			Status:      "ESTABLISHED",
			PID:         1005,
			ProcessName: "redis-cli",
		},
	}

	app, _ := setupActionApp(entries)

	var copied []string
	var copyErr error
	app.copyClipboard = func(text string) error {
		if copyErr != nil {
			return copyErr
		}
		copied = append(copied, text)
		return nil
	}

	// y on TCP :3000 copies URL
	runAction(t, app, runeKey('y'))
	if len(copied) != 1 || copied[0] != "http://localhost:3000" {
		t.Fatalf("expected copied URL http://localhost:3000, got %v", copied)
	}
	if app.toastLevel != toastSuccess || app.toastText != "Copied URL: http://localhost:3000" {
		t.Fatalf("unexpected toast after copy URL: level=%v text=%q", app.toastLevel, app.toastText)
	}

	// Y on :3000 copies trimmed Cmdline
	runAction(t, app, runeKey('Y'))
	if len(copied) != 2 || copied[1] != "node server.js --port 3000" {
		t.Fatalf("expected copied cmdline, got %v", copied)
	}
	if app.toastLevel != toastSuccess || app.toastText != "Copied command line" {
		t.Fatalf("unexpected toast after copy cmd: level=%v text=%q", app.toastLevel, app.toastText)
	}

	// Y on :4000 (empty Cmdline) falls back to trimmed Exe
	app.Update(runeKey('j'))
	runAction(t, app, runeKey('Y'))
	if len(copied) != 3 || copied[2] != "/usr/local/bin/worker" {
		t.Fatalf("expected fallback to Exe, got %v", copied)
	}
	if app.toastLevel != toastSuccess {
		t.Fatalf("expected toastSuccess on Exe fallback, got level=%v text=%q", app.toastLevel, app.toastText)
	}

	// copyClipboard error shows error toast (for both y and Y)
	copyErr = errors.New("xclip unavailable")
	runAction(t, app, runeKey('y'))
	if app.toastLevel != toastError || !strings.Contains(app.toastText, "xclip unavailable") {
		t.Fatalf("expected error toast when copyClipboard fails on y, got level=%v text=%q", app.toastLevel, app.toastText)
	}
	runAction(t, app, runeKey('Y'))
	if app.toastLevel != toastError || !strings.Contains(app.toastText, "xclip unavailable") {
		t.Fatalf("expected error toast when copyClipboard fails on Y, got level=%v text=%q", app.toastLevel, app.toastText)
	}
	copyErr = nil

	// Y on :5000 (both Cmdline and Exe empty) -> warning toast, no clipboard call
	app.Update(runeKey('j'))
	before := len(copied)
	runAction(t, app, runeKey('Y'))
	if len(copied) != before {
		t.Fatalf("expected no copyClipboard call when cmdline and exe empty")
	}
	if app.toastLevel != toastWarning || app.toastText != "No command line available" {
		t.Fatalf("expected warning toast for empty cmd, got level=%v text=%q", app.toastLevel, app.toastText)
	}

	// y on UDP :5353 -> warning toast, no clipboard call
	app.Update(runeKey('j'))
	before = len(copied)
	runAction(t, app, runeKey('y'))
	if len(copied) != before {
		t.Fatalf("expected no copyClipboard call on UDP port")
	}
	if app.toastLevel != toastWarning {
		t.Fatalf("expected warning toast on UDP y, got level=%v text=%q", app.toastLevel, app.toastText)
	}

	// y on ESTABLISHED TCP :6379 -> warning toast, no clipboard call
	app.Update(runeKey('j'))
	if cur, ok := app.currentEntry(); !ok || cur.Port != 6379 {
		t.Fatalf("expected cursor on port 6379, got %+v", cur)
	}
	before = len(copied)
	runAction(t, app, runeKey('y'))
	if len(copied) != before {
		t.Fatalf("expected no copyClipboard call on ESTABLISHED TCP port")
	}
	if app.toastLevel != toastWarning || app.toastText != "Copy URL requires a listening TCP port" {
		t.Fatalf("expected warning toast on ESTABLISHED TCP y, got level=%v text=%q", app.toastLevel, app.toastText)
	}
}

func TestActionCopyCmdMasksSecretsAndStripsANSI(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         1001,
			ProcessName: "node.exe",
			Cmdline:     "node server.js --token=secret99 --password \"my pass\" --database-url postgres://svc:dbpass@127.0.0.1:5432/app --port=3000\x1b]0;EvilTitle\x07",
		},
	}

	app, _ := setupActionApp(entries)
	var copied []string
	app.copyClipboard = func(text string) error {
		copied = append(copied, text)
		return nil
	}

	runAction(t, app, runeKey('Y'))
	if len(copied) != 1 {
		t.Fatalf("expected 1 copied cmdline, got %d", len(copied))
	}
	got := copied[0]
	for _, forbidden := range []string{"secret99", "my pass", "dbpass", "\x1b", "EvilTitle"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("expected %q to be masked/stripped in copied command line, got %q", forbidden, got)
		}
	}
	for _, want := range []string{"--token=***", `--password "***"`, "postgres://svc:***@127.0.0.1:5432/app", "--port=3000"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in copied command line, got %q", want, got)
		}
	}
}

func TestContainerHostKillConfirmation(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:          2375,
			Protocol:      ports.ProtoTCP,
			Family:        "IPv4",
			LocalAddr:     "127.0.0.1",
			Status:        "LISTEN",
			PID:           4242,
			ProcessName:   "com.docker.backend",
			Tag:           "Docker",
			Category:      ports.CategoryContainer,
			IsSystem:      false,
			ContainerHost: true,
		},
	}

	app, killer := setupActionApp(entries)

	// Pressing x on ContainerHost (with IsSystem: false) must require confirmation
	_, cmd := app.Update(runeKey('x'))
	if app.mode != modeConfirm {
		t.Fatalf("expected modeConfirm for ContainerHost process, got %v", app.mode)
	}
	if cmd != nil || len(killer.calls) != 0 {
		t.Fatalf("expected no kill before confirmation, got cmd=%v calls=%+v", cmd, killer.calls)
	}
	if app.confirm == nil || len(app.confirm.reasons) == 0 {
		t.Fatalf("expected confirm payload with reasons, got %+v", app.confirm)
	}

	joined := strings.Join(app.confirm.reasons, "\n")
	if !strings.Contains(joined, "Docker host daemon") || !strings.Contains(joined, "containers") {
		t.Fatalf("expected Docker container warning in confirm reasons, got %q", joined)
	}
	if !strings.Contains(joined, ":2375") || !strings.Contains(joined, "4242") {
		t.Fatalf("expected port and PID in confirm reason, got %q", joined)
	}

	confirmView := app.View()
	if !strings.Contains(confirmView, "Docker host daemon") {
		t.Fatalf("expected confirm screen to display Docker warning, got:\n%s", confirmView)
	}

	// Cancel returns to modeNormal without killing
	app.Update(runeKey('n'))
	if app.mode != modeNormal || len(killer.calls) != 0 {
		t.Fatalf("expected cancelled confirm to return to normal mode without kills")
	}

	// Tree-kill X also requires confirmation and executes upon pressing y
	app.Update(runeKey('X'))
	if app.mode != modeConfirm {
		t.Fatalf("expected modeConfirm for ContainerHost tree-kill, got %v", app.mode)
	}
	_, killTeaCmd := app.Update(runeKey('y'))
	if app.mode != modeNormal || killTeaCmd == nil {
		t.Fatalf("expected kill command after confirming with y")
	}
	app.Update(killTeaCmd())
	if len(killer.calls) != 1 || killer.calls[0].pid != 4242 || killer.calls[0].mode != process.ModeTree {
		t.Fatalf("unexpected killer calls after confirmation: %+v", killer.calls)
	}

	// When ConfirmOnSystem is disabled, ContainerHost kills immediately without confirm modal.
	cfgNoConfirm := config.Default()
	cfgNoConfirm.ConfirmOnSystem = false
	app2 := NewApp(&stubScanner{entries: entries}, &stubKiller{}, cfgNoConfirm, "")
	app2.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	app2.Update(scanMsg{entries: entries})
	_, instantCmd := app2.Update(runeKey('x'))
	if app2.mode != modeNormal || instantCmd == nil {
		t.Fatalf("expected instant kill when ConfirmOnSystem=false, got mode=%v cmd=%v", app2.mode, instantCmd)
	}
}

func TestInspectorDisplaysContainerInfoAndResponsiveWidths(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:           5432,
			Protocol:       ports.ProtoTCP,
			Family:         "IPv4",
			LocalAddr:      "0.0.0.0",
			Status:         "LISTEN",
			PID:            7777,
			ProcessName:    "com.docker.backend",
			Tag:            "PostgreSQL",
			Category:       ports.CategoryDB,
			Cmdline:        "docker-proxy -proto tcp -host-port 5432 -container-port 5432",
			Cwd:            "/Users/dev/project",
			ContainerID:    "abcdef123456",
			ContainerName:  "my-postgres-db",
			ContainerImage: "postgres:16-alpine",
			ContainerHost:  true,
		},
		{
			Port:          6379,
			Protocol:      ports.ProtoTCP,
			Family:        "IPv4",
			LocalAddr:     "127.0.0.1",
			Status:        "LISTEN",
			PID:           8888,
			ProcessName:   "docker-proxy",
			ContainerName: "redis-cache-only",
		},
	}

	app, _ := setupActionApp(entries)

	view := app.View()
	if !strings.Contains(view, "Container:") || !strings.Contains(view, "my-postgres-db") || !strings.Contains(view, "postgres:16-alpine") {
		t.Fatalf("expected inspector to display ContainerName and ContainerImage, got:\n%s", view)
	}

	// Second entry has ContainerName without ContainerImage -> no empty parens
	app.Update(runeKey('j'))
	view2 := app.View()
	if !strings.Contains(view2, "redis-cache-only") {
		t.Fatalf("expected inspector to display ContainerName without image, got:\n%s", view2)
	}
	if strings.Contains(view2, "redis-cache-only ()") {
		t.Fatalf("did not expect empty parens when ContainerImage is empty, got:\n%s", view2)
	}

	// Verify responsive widths for modeNormal, modeHelp, and modeConfirm with container data
	app.Update(runeKey('k'))
	for _, w := range []int{45, 50, 60, 80, 100, 120} {
		app.Update(tea.WindowSizeMsg{Width: w, Height: 28})

		app.mode = modeNormal
		for idx, line := range strings.Split(app.View(), "\n") {
			if lw := lipgloss.Width(line); lw > w {
				t.Fatalf("modeNormal width %d: line %d visual width %d > %d:\n%s", w, idx, lw, w, line)
			}
		}

		app.mode = modeHelp
		helpView := app.View()
		for _, k := range []string{"o / O", "y / Y"} {
			if !strings.Contains(helpView, k) {
				t.Fatalf("modeHelp width %d: expected keybinding %q in help view", w, k)
			}
		}
		for idx, line := range strings.Split(helpView, "\n") {
			if lw := lipgloss.Width(line); lw > w {
				t.Fatalf("modeHelp width %d: line %d visual width %d > %d:\n%s", w, idx, lw, w, line)
			}
		}

		app.mode = modeConfirm
		app.confirm = &confirmPayload{
			targets: entries[:1],
			mode:    process.ModeGraceful,
			reasons: []string{":5432 com.docker.backend (PID 7777): Docker host daemon — killing stops all running containers"},
		}
		for idx, line := range strings.Split(app.View(), "\n") {
			if lw := lipgloss.Width(line); lw > w {
				t.Fatalf("modeConfirm width %d: line %d visual width %d > %d:\n%s", w, idx, lw, w, line)
			}
		}
	}
}

func TestActionsNoOpWhenNoEntrySelected(t *testing.T) {
	app, _ := setupActionApp(nil)

	called := false
	app.openURL = func(string) error { called = true; return nil }
	app.openFolder = func(string) error { called = true; return nil }
	app.copyClipboard = func(string) error { called = true; return nil }

	for _, r := range []rune{'o', 'O', 'y', 'Y'} {
		runAction(t, app, runeKey(r))
	}
	if called {
		t.Fatal("expected no action hook to be called when entry list is empty")
	}
}
