// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/buildinfo"
	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/opener"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
	"github.com/maksym-t-dev/port-kill/internal/sanitize"

	"github.com/atotto/clipboard"
	osc52 "github.com/aymanbagabas/go-osc52/v2"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type uiMode int

const (
	modeNormal uiMode = iota
	modeSearch
	modeConfirm
	modeHelp
)

type toastLevel int

const (
	toastInfo toastLevel = iota
	toastSuccess
	toastWarning
	toastError
)

type scanMsg struct {
	seq     uint64
	entries []ports.PortEntry
	err     error
}

type tickMsg time.Time

type killDoneMsg struct {
	targets []ports.PortEntry
	mode    process.KillMode
	results []process.KillResult
}

type clearToastMsg struct {
	id int
}

type actionDoneMsg struct {
	text  string
	level toastLevel
}

type confirmPayload struct {
	targets []ports.PortEntry
	mode    process.KillMode
	reasons []string
}

// App is the main Bubble Tea model for PortKill.
type App struct {
	scanner       ports.Scanner
	killer        process.Killer
	cfg           config.Config
	saveConfig    func(config.Config) error
	openURL       func(string) error
	openFolder    func(string) error
	copyClipboard func(string) error
	keys          KeyMap
	styles        Styles
	themeIdx      int

	width  int
	height int

	entries    []ports.PortEntry
	filtered   []ports.PortEntry
	ranked     []RankedEntry
	matchByKey map[string]ports.MatchResult
	cursor     int
	offset     int
	selected   map[string]bool

	includeAll    bool
	sortField     SortField
	showInspector bool
	scanning      bool
	scanSeq       uint64
	mode          uiMode
	confirm       *confirmPayload

	search  textinput.Model
	spinner spinner.Model

	toastText  string
	toastLevel toastLevel
	toastID    int
}

// NewApp constructs the TUI model.
func NewApp(scanner ports.Scanner, killer process.Killer, cfg config.Config, initialFilter string) *App {
	ti := textinput.New()
	ti.Placeholder = ":3000, node, pid:, cmd:…"
	ti.Prompt = "🔍 / "
	ti.CharLimit = 64
	if initialFilter != "" {
		ti.SetValue(initialFilter)
	}

	sp := spinner.New()
	sp.Spinner = spinner.Dot

	theme, themeIdx := ThemeByName(cfg.Theme)
	styles := NewStyles(theme)
	sp.Style = lipgloss.NewStyle().Foreground(theme.Accent)

	return &App{
		scanner:       scanner,
		killer:        killer,
		cfg:           cfg,
		saveConfig:    config.Save,
		openURL:       opener.OpenURL,
		openFolder:    opener.OpenFolder,
		copyClipboard: defaultCopyClipboard,
		keys:          DefaultKeyMap(),
		styles:        styles,
		themeIdx:      themeIdx,
		matchByKey:    make(map[string]ports.MatchResult),
		selected:      make(map[string]bool),
		includeAll:    !cfg.DefaultListenOnly,
		sortField:     SortPort,
		showInspector: true,
		scanning:      true,
		search:        ti,
		spinner:       sp,
	}
}

var osc52Mu sync.Mutex

func defaultCopyClipboard(text string) error {
	text = sanitize.Text(text)
	clipErr := clipboard.WriteAll(text)
	if clipErr == nil {
		return nil
	}
	if !sanitize.IsTerminal(os.Stdout.Fd()) {
		return clipErr
	}
	osc52Mu.Lock()
	defer osc52Mu.Unlock()
	if _, oscErr := osc52.New(text).Limit(65536).WriteTo(os.Stdout); oscErr != nil {
		return fmt.Errorf("clipboard: %v; osc52 fallback: %w", clipErr, oscErr)
	}
	return nil
}

func (a *App) Init() tea.Cmd {
	return tea.Batch(
		a.spinner.Tick,
		a.scanCmd(),
		a.tickCmd(),
	)
}

func (a *App) scanCmd() tea.Cmd {
	a.scanSeq++
	seq := a.scanSeq
	includeAll := a.includeAll
	scanner := a.scanner
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		entries, err := scanner.Scan(ctx, ports.ScanOptions{IncludeAll: includeAll})
		return scanMsg{seq: seq, entries: entries, err: err}
	}
}

func (a *App) tickCmd() tea.Cmd {
	d := a.cfg.RefreshDuration()
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (a *App) killCmd(targets []ports.PortEntry, mode process.KillMode) tea.Cmd {
	killer := a.killer
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		seenPIDs := make(map[int32]bool)
		results := make([]process.KillResult, 0, len(targets))
		for _, t := range targets {
			if seenPIDs[t.PID] {
				continue
			}
			seenPIDs[t.PID] = true
			if sk, ok := killer.(process.SafeKiller); ok {
				results = append(results, sk.KillWithOptions(ctx, t.PID, process.KillOptions{
					Mode:               mode,
					ExpectedCreateTime: t.CreateTime,
				}))
			} else {
				results = append(results, killer.Kill(ctx, t.PID, mode))
			}
		}
		return killDoneMsg{targets: targets, mode: mode, results: results}
	}
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		a.clampCursor()
		return a, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		a.spinner, cmd = a.spinner.Update(msg)
		return a, cmd

	case tickMsg:
		if a.mode == modeConfirm || a.scanning {
			return a, a.tickCmd()
		}
		a.scanning = true
		return a, tea.Batch(a.scanCmd(), a.tickCmd())

	case scanMsg:
		if msg.seq != 0 && msg.seq != a.scanSeq {
			return a, nil
		}
		a.scanning = false
		if msg.err != nil {
			cmd := a.setToast(fmt.Sprintf("Scan error: %v", msg.err), toastError)
			return a, cmd
		}
		prevKey := a.currentKey()
		a.entries = msg.entries
		a.pruneSelected()
		a.rebuildFiltered(prevKey)
		return a, nil

	case killDoneMsg:
		var cmds []tea.Cmd
		succeeded := 0
		failed := 0
		totalKilled := 0
		var firstErr error
		for _, r := range msg.results {
			if r.Err != nil {
				failed++
				if firstErr == nil {
					firstErr = r.Err
				}
				continue
			}
			succeeded++
			totalKilled += r.KilledCount
		}

		for _, t := range msg.targets {
			delete(a.selected, t.Key())
		}

		if firstErr != nil && succeeded == 0 {
			cmds = append(cmds, a.setToast(fmt.Sprintf("Kill failed: %v", firstErr), toastError))
		} else if firstErr != nil && succeeded > 0 {
			cmds = append(cmds, a.setToast(
				fmt.Sprintf("⚠ Partial kill: %d succeeded, %d failed (%v)", succeeded, failed, firstErr),
				toastWarning,
			))
		} else if len(msg.targets) == 1 {
			t := msg.targets[0]
			extra := ""
			if msg.mode == process.ModeTree && totalKilled > 1 {
				extra = fmt.Sprintf(" (+%d child)", totalKilled-1)
			}
			cmds = append(cmds, a.setToast(
				fmt.Sprintf("✓ Killed %s (PID %d) on :%d%s", t.ProcessName, t.PID, t.Port, extra),
				toastSuccess,
			))
		} else {
			cmds = append(cmds, a.setToast(
				fmt.Sprintf("✓ Terminated %d target(s) (%d processes)", succeeded, totalKilled),
				toastSuccess,
			))
		}

		a.scanning = true
		cmds = append(cmds, a.scanCmd())
		return a, tea.Batch(cmds...)

	case clearToastMsg:
		if msg.id == a.toastID {
			a.toastText = ""
		}
		return a, nil

	case actionDoneMsg:
		return a, a.setToast(msg.text, msg.level)

	case tea.KeyMsg:
		return a.handleKey(msg)
	}

	return a, nil
}

func (a *App) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return a, tea.Quit
	}

	switch a.mode {
	case modeHelp:
		if key.Matches(msg, a.keys.Help, a.keys.Escape, a.keys.Quit) {
			a.mode = modeNormal
		}
		return a, nil

	case modeConfirm:
		switch strings.ToLower(msg.String()) {
		case "y", "enter":
			payload := a.confirm
			a.confirm = nil
			a.mode = modeNormal
			if payload != nil {
				return a, a.killCmd(payload.targets, payload.mode)
			}
		case "n", "esc":
			a.confirm = nil
			a.mode = modeNormal
			return a, a.setToast("Cancelled", toastInfo)
		}
		return a, nil

	case modeSearch:
		switch {
		case key.Matches(msg, a.keys.Escape):
			if a.search.Value() != "" {
				a.search.SetValue("")
				a.rebuildFiltered("")
			}
			a.search.Blur()
			a.mode = modeNormal
			return a, nil
		case msg.String() == "enter":
			a.search.Blur()
			a.mode = modeNormal
			return a, nil
		case key.Matches(msg, a.keys.Up):
			a.moveCursor(-1)
			return a, nil
		case key.Matches(msg, a.keys.Down):
			a.moveCursor(1)
			return a, nil
		}

		prev := a.search.Value()
		var cmd tea.Cmd
		a.search, cmd = a.search.Update(msg)
		if a.search.Value() != prev {
			a.cursor = 0
			a.offset = 0
			a.rebuildFiltered("")
		}
		return a, cmd
	}

	return a.handleNormalKey(msg)
}

func (a *App) handleNormalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, a.keys.Quit):
		return a, tea.Quit

	case key.Matches(msg, a.keys.Help):
		a.mode = modeHelp
		return a, nil

	case key.Matches(msg, a.keys.Search):
		a.mode = modeSearch
		a.search.Focus()
		return a, textinput.Blink

	case key.Matches(msg, a.keys.Escape):
		if a.search.Value() != "" {
			a.search.SetValue("")
			a.rebuildFiltered("")
			return a, nil
		}
		if len(a.selected) > 0 {
			a.selected = make(map[string]bool)
			return a, nil
		}

	case key.Matches(msg, a.keys.Up):
		a.moveCursor(-1)

	case key.Matches(msg, a.keys.Down):
		a.moveCursor(1)

	case key.Matches(msg, a.keys.Top):
		a.cursor = 0
		a.clampCursor()

	case key.Matches(msg, a.keys.Bottom):
		a.cursor = max(0, len(a.filtered)-1)
		a.clampCursor()

	case key.Matches(msg, a.keys.Select):
		if e, ok := a.currentEntry(); ok {
			k := e.Key()
			if a.selected[k] {
				delete(a.selected, k)
			} else {
				a.selected[k] = true
			}
			a.moveCursor(1)
		}

	case key.Matches(msg, a.keys.ClearSel):
		a.selected = make(map[string]bool)

	case key.Matches(msg, a.keys.ToggleAll):
		a.includeAll = !a.includeAll
		a.scanning = true
		modeLabel := "LISTEN Only"
		if a.includeAll {
			modeLabel = "All Connections"
		}
		return a, tea.Batch(a.scanCmd(), a.setToast("Filter: "+modeLabel, toastInfo))

	case key.Matches(msg, a.keys.Sort):
		a.sortField = a.sortField.Next()
		a.rebuildFiltered(a.currentKey())
		return a, a.setToast("Sorted by "+a.sortField.Label(), toastInfo)

	case key.Matches(msg, a.keys.Inspector):
		a.showInspector = !a.showInspector
		a.clampCursor()

	case key.Matches(msg, a.keys.Refresh):
		a.scanning = true
		return a, a.scanCmd()

	case key.Matches(msg, a.keys.Theme):
		a.themeIdx = (a.themeIdx + 1) % len(themes)
		nextTheme := themes[a.themeIdx]
		a.styles = NewStyles(nextTheme)
		a.spinner.Style = lipgloss.NewStyle().Foreground(nextTheme.Accent)
		a.cfg.Theme = nextTheme.Name
		toastMsg := "Theme: " + nextTheme.Name
		if a.saveConfig != nil {
			if err := a.saveConfig(a.cfg); err != nil {
				toastMsg = fmt.Sprintf("Theme: %s (save failed)", nextTheme.Name)
			}
		}
		return a, a.setToast(toastMsg, toastInfo)

	case key.Matches(msg, a.keys.OpenBrowser):
		return a, a.triggerOpenBrowser()

	case key.Matches(msg, a.keys.OpenCWD):
		return a, a.triggerOpenCWD()

	case key.Matches(msg, a.keys.CopyURL):
		return a, a.triggerCopyURL()

	case key.Matches(msg, a.keys.CopyCmd):
		return a, a.triggerCopyCmd()

	case key.Matches(msg, a.keys.Kill):
		return a, a.triggerKill(process.ModeGraceful)

	case key.Matches(msg, a.keys.TreeKill):
		return a, a.triggerKill(process.ModeTree)
	}

	return a, nil
}

func (a *App) currentPortURL(action string) (string, tea.Cmd) {
	e, ok := a.currentEntry()
	if !ok {
		return "", nil
	}
	if e.Protocol != ports.ProtoTCP {
		return "", a.setToast(action+" requires a TCP port", toastWarning)
	}
	if !e.IsListening() {
		return "", a.setToast(action+" requires a listening TCP port", toastWarning)
	}
	targetURL, err := opener.BuildPortURL(e.LocalAddr, e.Port, e.Tag, e.ProcessName, e.Cmdline)
	if err != nil {
		return "", a.setToast(fmt.Sprintf("%s failed: %v", action, err), toastWarning)
	}
	return targetURL, nil
}

func (a *App) runActionCmd(fn func() error, successText, errPrefix string) tea.Cmd {
	return func() tea.Msg {
		if err := fn(); err != nil {
			return actionDoneMsg{
				text:  fmt.Sprintf("%s failed: %v", errPrefix, err),
				level: toastError,
			}
		}
		return actionDoneMsg{
			text:  successText,
			level: toastSuccess,
		}
	}
}

func (a *App) copyTextCmd(text, successText, errPrefix string) tea.Cmd {
	copyFn := a.copyClipboard
	if copyFn == nil {
		copyFn = defaultCopyClipboard
	}
	return a.runActionCmd(func() error { return copyFn(text) }, successText, errPrefix)
}

func (a *App) triggerOpenBrowser() tea.Cmd {
	targetURL, errCmd := a.currentPortURL("Open URL")
	if targetURL == "" {
		return errCmd
	}
	openFn := a.openURL
	if openFn == nil {
		openFn = opener.OpenURL
	}
	return a.runActionCmd(func() error { return openFn(targetURL) }, "Opened "+targetURL, "Open URL")
}

func (a *App) triggerOpenCWD() tea.Cmd {
	e, ok := a.currentEntry()
	if !ok {
		return nil
	}
	if strings.TrimSpace(e.Cwd) == "" {
		return a.setToast("No CWD available for this process", toastWarning)
	}
	openFn := a.openFolder
	if openFn == nil {
		openFn = opener.OpenFolder
	}
	return a.runActionCmd(func() error { return openFn(e.Cwd) }, "Opened "+e.Cwd, "Open CWD")
}

func (a *App) triggerCopyURL() tea.Cmd {
	targetURL, errCmd := a.currentPortURL("Copy URL")
	if targetURL == "" {
		return errCmd
	}
	return a.copyTextCmd(targetURL, "Copied URL: "+targetURL, "Copy URL")
}

func (a *App) triggerCopyCmd() tea.Cmd {
	e, ok := a.currentEntry()
	if !ok {
		return nil
	}
	cmd := strings.TrimSpace(sanitize.Text(sanitize.MaskSecrets(e.Cmdline)))
	if cmd == "" {
		cmd = strings.TrimSpace(sanitize.Text(e.Exe))
	}
	if cmd == "" {
		return a.setToast("No command line available", toastWarning)
	}
	return a.copyTextCmd(cmd, "Copied command line", "Copy command")
}

func (a *App) triggerKill(mode process.KillMode) tea.Cmd {
	targets := a.collectTargets()
	if len(targets) == 0 {
		return nil
	}

	needsConfirm := false
	var reasons []string
	if len(targets) > 1 && a.cfg.ConfirmOnBatch {
		needsConfirm = true
		reasons = append(reasons, fmt.Sprintf("batch kill %d selected entries", len(targets)))
	}
	for _, t := range targets {
		if (t.IsSystem || t.ContainerHost) && a.cfg.ConfirmOnSystem {
			needsConfirm = true
			procName := sanitize.Text(t.ProcessName)
			if t.IsSystem {
				reason := sanitize.Text(t.SystemReason)
				if reason == "" {
					reason = "Protected system process"
				}
				reasons = append(reasons, fmt.Sprintf("%s (PID %d): %s", procName, t.PID, reason))
			} else if t.ContainerHost {
				reasons = append(reasons, fmt.Sprintf(":%d %s (PID %d): Docker host daemon — killing stops all running containers", t.Port, procName, t.PID))
			}
		}
	}

	if needsConfirm {
		a.confirm = &confirmPayload{
			targets: targets,
			mode:    mode,
			reasons: reasons,
		}
		a.mode = modeConfirm
		return nil
	}

	// Instant kill for regular single dev processes.
	return a.killCmd(targets, mode)
}

func (a *App) collectTargets() []ports.PortEntry {
	if len(a.selected) > 0 {
		out := make([]ports.PortEntry, 0, len(a.selected))
		for _, e := range a.filtered {
			if a.selected[e.Key()] {
				out = append(out, e)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if e, ok := a.currentEntry(); ok {
		return []ports.PortEntry{e}
	}
	return nil
}

func (a *App) setToast(text string, level toastLevel) tea.Cmd {
	a.toastID++
	id := a.toastID
	a.toastText = sanitize.Text(text)
	a.toastLevel = level
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg {
		return clearToastMsg{id: id}
	})
}

func (a *App) currentEntry() (ports.PortEntry, bool) {
	if a.cursor < 0 || a.cursor >= len(a.filtered) {
		return ports.PortEntry{}, false
	}
	return a.filtered[a.cursor], true
}

func (a *App) currentKey() string {
	if e, ok := a.currentEntry(); ok {
		return e.Key()
	}
	return ""
}

func (a *App) pruneSelected() {
	if len(a.selected) == 0 {
		return
	}
	liveKeys := make(map[string]struct{}, len(a.entries))
	for _, e := range a.entries {
		liveKeys[e.Key()] = struct{}{}
	}
	for k := range a.selected {
		if _, ok := liveKeys[k]; !ok {
			delete(a.selected, k)
		}
	}
}

func (a *App) rebuildFiltered(preserveKey string) {
	a.ranked = FilterAndRank(a.entries, a.search.Value(), a.sortField)
	a.filtered = make([]ports.PortEntry, len(a.ranked))
	a.matchByKey = make(map[string]ports.MatchResult, len(a.ranked))
	for i, r := range a.ranked {
		a.filtered[i] = r.Entry
		a.matchByKey[r.Entry.Key()] = r.Match
	}
	if preserveKey != "" {
		for i, e := range a.filtered {
			if e.Key() == preserveKey {
				a.cursor = i
				a.clampCursor()
				return
			}
		}
	}
	a.cursor = 0
	a.offset = 0
	a.clampCursor()
}

func (a *App) matchAt(idx int, e ports.PortEntry) ports.MatchResult {
	if idx >= 0 && idx < len(a.ranked) {
		return a.ranked[idx].Match
	}
	if a.matchByKey != nil {
		return a.matchByKey[e.Key()]
	}
	return ports.MatchResult{}
}

func (a *App) currentMatch() ports.MatchResult {
	if e, ok := a.currentEntry(); ok {
		return a.matchAt(a.cursor, e)
	}
	return ports.MatchResult{}
}

func (a *App) hasExactPortMatch() bool {
	for i, e := range a.filtered {
		if a.matchAt(i, e).Field == ports.MatchPortExact {
			return true
		}
	}
	return false
}

func (a *App) hasTableHintBanner() bool {
	if a.includeAll || len(a.filtered) == 0 {
		return false
	}
	q := strings.TrimSpace(a.search.Value())
	if q == "" {
		return false
	}
	_, isPortQuery := ports.ParseSearchPort(q)
	return isPortQuery && !a.hasExactPortMatch()
}

func (a *App) listenHintForSearch(maxW int) string {
	if a.includeAll {
		return ""
	}
	q := strings.TrimSpace(a.search.Value())
	if q == "" {
		return ""
	}
	port, isPortQuery := ports.ParseSearchPort(q)
	inSearch := a.mode == modeSearch
	formatPortMiss := func() string {
		var msg string
		if inSearch {
			msg = fmt.Sprintf("No exact :%d in LISTEN — Enter, then 'l' for ALL", port)
			if lipgloss.Width(msg) > maxW {
				msg = fmt.Sprintf("No :%d — Enter, 'l' ALL", port)
			}
		} else {
			msg = fmt.Sprintf("No exact :%d in LISTEN — press 'l' for ALL", port)
			if lipgloss.Width(msg) > maxW {
				msg = fmt.Sprintf("No :%d — press 'l' for ALL", port)
			}
		}
		return Truncate(msg, maxW)
	}
	if len(a.filtered) == 0 {
		if isPortQuery {
			return formatPortMiss()
		}
		var msg string
		if inSearch {
			msg = "No LISTEN match — Enter, then 'l' for ALL"
			if lipgloss.Width(msg) > maxW {
				msg = "No LISTEN — Enter, 'l' ALL"
			}
		} else {
			msg = "No LISTEN match — press 'l' for ALL"
		}
		return Truncate(msg, maxW)
	}
	if isPortQuery && !a.hasExactPortMatch() {
		return formatPortMiss()
	}
	return ""
}

func (a *App) moveCursor(delta int) {
	if len(a.filtered) == 0 {
		a.cursor = 0
		a.offset = 0
		return
	}
	a.cursor += delta
	a.clampCursor()
}

func (a *App) visibleRows() int {
	if a.height <= 0 {
		return 12
	}
	// Overhead: outer border(2) + header(1) + search(2) + table header(1) + footer/toast(2)
	reserved := 8
	if a.hasTableHintBanner() {
		reserved++
	}
	if a.showInspector {
		reserved += 5
		if e, ok := a.currentEntry(); ok {
			if sanitize.Text(e.ContainerName) != "" {
				reserved++
			}
			if strings.TrimSpace(a.search.Value()) != "" && MatchFieldLabel(a.currentMatch().Field) != "" {
				reserved++
			}
		}
	}
	rows := a.height - reserved
	if rows < 3 {
		rows = 3
	}
	return rows
}

func (a *App) clampCursor() {
	if len(a.filtered) == 0 {
		a.cursor = 0
		a.offset = 0
		return
	}
	if a.cursor < 0 {
		a.cursor = 0
	}
	if a.cursor >= len(a.filtered) {
		a.cursor = len(a.filtered) - 1
	}

	vis := a.visibleRows()
	if a.cursor < a.offset {
		a.offset = a.cursor
	}
	if a.cursor >= a.offset+vis {
		a.offset = a.cursor - vis + 1
	}
	maxOffset := max(0, len(a.filtered)-vis)
	if a.offset > maxOffset {
		a.offset = maxOffset
	}
	if a.offset < 0 {
		a.offset = 0
	}
}

func (a *App) View() string {
	if a.width > 0 && a.width < 45 {
		return "Terminal too narrow for PortKill (min 45 cols)."
	}

	termW := a.width
	if termW <= 0 {
		termW = 80
	}
	// Frame has 2 border cols + 2 padding cols = 4 horizontal chrome cols.
	innerW := termW - 4

	if a.mode == modeConfirm && a.confirm != nil {
		return a.renderConfirmScreen(termW)
	}
	if a.mode == modeHelp {
		return a.renderHelpScreen(termW)
	}

	var sections []string
	sections = append(sections, a.renderHeader(innerW))
	sections = append(sections, a.renderSearchBar(innerW))
	sections = append(sections, a.renderTable(innerW))

	if a.showInspector {
		sections = append(sections, a.renderInspector(innerW))
	}

	mainBox := a.styles.Frame.Width(innerW + 2).Render(strings.Join(sections, "\n"))

	footer := a.renderFooter(termW)
	return mainBox + "\n" + footer
}

func (a *App) renderHeader(width int) string {
	title := a.styles.TitleBadge.Render("PORTKILL")

	spin := "●"
	if a.scanning {
		spin = a.spinner.View()
	}

	listenPill := a.styles.PillActive.Render("LISTEN")
	if a.includeAll {
		listenPill = a.styles.Pill.
			Foreground(a.styles.Theme.Bg).
			Background(a.styles.Theme.Yellow).
			Bold(true).
			Render("ALL")
	}

	left := title
	right := fmt.Sprintf("%s %s", spin, listenPill)

	fits := func(l, r string) bool {
		return lipgloss.Width(l)+1+lipgloss.Width(r) <= width
	}

	countLong := a.styles.Pill.Render(fmt.Sprintf("%d/%d ports", len(a.filtered), len(a.entries)))
	countShort := a.styles.Pill.Render(fmt.Sprintf("%d/%d", len(a.filtered), len(a.entries)))

	if len(a.selected) > 0 {
		selStyle := a.styles.Pill.
			Foreground(a.styles.Theme.Bg).
			Background(a.styles.Theme.Magenta).
			Bold(true)
		selLong := selStyle.Render(fmt.Sprintf("%d selected", len(a.selected)))
		selShort := selStyle.Render(fmt.Sprintf("%d sel", len(a.selected)))

		switch {
		case fits(left+" "+countLong+" "+selLong, right):
			left = left + " " + countLong + " " + selLong
		case fits(left+" "+countShort+" "+selLong, right):
			left = left + " " + countShort + " " + selLong
		case fits(left+" "+countShort+" "+selShort, right):
			left = left + " " + countShort + " " + selShort
		case fits(left+" "+selShort, right):
			left = left + " " + selShort
		}
	} else {
		if fits(left+" "+countLong, right) {
			left = left + " " + countLong
		} else if fits(left+" "+countShort, right) {
			left = left + " " + countShort
		}
	}

	sortPill := a.styles.Pill.Render(a.sortField.Label())
	if fits(left, right+" "+sortPill) {
		right = right + " " + sortPill
	}

	themePill := a.styles.Pill.Render(a.styles.Theme.Name)
	if fits(left, right+" "+themePill) {
		right = right + " " + themePill
	}

	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (a *App) renderSearchBar(width int) string {
	// SearchBox has Padding(0, 1) and bottom border only -> content width is width - 2.
	contentW := max(10, width-2)

	hint := ""
	if a.mode != modeSearch && a.search.Value() == "" {
		hint = a.styles.Muted.Render("press / to filter")
	} else if a.mode == modeSearch {
		hint = a.styles.Muted.Render("enter apply • esc clear")
	}

	promptW := lipgloss.Width(a.search.Prompt)
	hintW := lipgloss.Width(hint)
	if hint != "" && contentW-promptW-hintW-3 < 16 {
		hint = ""
		hintW = 0
	}

	inputBudget := contentW - promptW - 2
	if hintW > 0 {
		inputBudget -= hintW + 1
	}
	if inputBudget < 8 {
		inputBudget = 8
	}
	a.search.Width = inputBudget

	box := a.styles.SearchBox
	if a.mode == modeSearch {
		box = a.styles.SearchBoxFocus
	}

	inputView := a.search.View()
	if hint != "" {
		gap := contentW - lipgloss.Width(inputView) - hintW
		if gap >= 1 {
			return box.Width(width).Render(inputView + strings.Repeat(" ", gap) + hint)
		}
	}
	return box.Width(width).Render(inputView)
}

type tableLayout struct {
	prefixW     int
	portW       int
	protoW      int
	pidW        int
	procW       int
	memW        int
	cpuW        int
	upW         int
	tagAddrW    int
	showProto   bool
	showMem     bool
	showCPU     bool
	showUptime  bool
	showService bool
}

func computeTableLayout(contentW int, hasSel bool) tableLayout {
	prefixW := 2
	if hasSel {
		prefixW = 4
	}

	switch {
	case contentW >= 94:
		l := tableLayout{
			prefixW:     prefixW,
			portW:       9,
			protoW:      6,
			pidW:        8,
			procW:       18,
			memW:        9,
			cpuW:        7,
			upW:         8,
			showProto:   true,
			showMem:     true,
			showCPU:     true,
			showUptime:  true,
			showService: true,
		}
		fixed := l.prefixW + l.portW + l.protoW + l.pidW + l.procW + l.memW + l.cpuW + l.upW + 8
		l.tagAddrW = max(10, contentW-fixed)
		return l

	case contentW >= 80:
		l := tableLayout{
			prefixW:     prefixW,
			portW:       8,
			protoW:      5,
			pidW:        7,
			procW:       14,
			memW:        8,
			cpuW:        6,
			upW:         7,
			showProto:   true,
			showMem:     true,
			showCPU:     true,
			showUptime:  true,
			showService: true,
		}
		fixed := l.prefixW + l.portW + l.protoW + l.pidW + l.procW + l.memW + l.cpuW + l.upW + 8
		l.tagAddrW = max(10, contentW-fixed)
		return l

	case contentW >= 62:
		l := tableLayout{
			prefixW:     prefixW,
			portW:       8,
			protoW:      5,
			pidW:        7,
			procW:       14,
			memW:        8,
			showProto:   true,
			showMem:     true,
			showService: true,
		}
		fixed := l.prefixW + l.portW + l.protoW + l.pidW + l.procW + l.memW + 6
		l.tagAddrW = max(10, contentW-fixed)
		return l

	case contentW >= 48:
		l := tableLayout{
			prefixW:     prefixW,
			portW:       8,
			pidW:        7,
			procW:       13,
			showService: true,
		}
		fixed := l.prefixW + l.portW + l.pidW + l.procW + 4
		l.tagAddrW = max(10, contentW-fixed)
		return l

	default:
		// Compact narrow split (down to 45 terminal cols -> contentW 39).
		l := tableLayout{
			prefixW: prefixW,
			portW:   8,
			pidW:    7,
		}
		fixed := l.prefixW + l.portW + l.pidW + 3
		l.procW = max(8, contentW-fixed)
		return l
	}
}

func (a *App) renderTable(width int) string {
	// TableHeader / Row / RowSelected have Padding(0, 1) -> inner content width is width - 2.
	contentW := max(20, width-2)
	hasSel := len(a.selected) > 0
	layout := computeTableLayout(contentW, hasSel)

	var b strings.Builder

	headerPrefix := "  "
	if hasSel {
		headerPrefix = "SEL "
	}
	headerCols := []string{
		headerPrefix,
		PadRight("PORT", layout.portW),
	}
	if layout.showProto {
		headerCols = append(headerCols, PadRight("PROTO", layout.protoW))
	}
	headerCols = append(headerCols,
		PadRight("PID", layout.pidW),
		PadRight("PROCESS", layout.procW),
	)
	if layout.showMem {
		headerCols = append(headerCols, PadRight("MEM", layout.memW))
	}
	if layout.showCPU {
		headerCols = append(headerCols, PadRight("CPU", layout.cpuW))
	}
	if layout.showUptime {
		headerCols = append(headerCols, PadRight("UPTIME", layout.upW))
	}
	if layout.showService {
		headerCols = append(headerCols, PadRight("SERVICE / ADDR", layout.tagAddrW))
	}
	b.WriteString(a.styles.TableHeader.Width(width).Render(strings.Join(headerCols, " ")))
	b.WriteString("\n")

	vis := a.visibleRows()
	hintMaxW := max(10, contentW-2)
	if len(a.filtered) == 0 {
		var empty string
		if hint := a.listenHintForSearch(hintMaxW); hint != "" {
			empty = a.styles.ToastInfo.Render("  " + hint)
		} else if strings.TrimSpace(a.search.Value()) != "" {
			emptyMsg := Truncate("No matching sockets found. Press Esc to clear or 'r' to refresh.", hintMaxW)
			empty = a.styles.Muted.Render("  " + emptyMsg)
		} else {
			emptyMsg := Truncate("No matching ports found. Press 'l' to toggle ALL connections or 'r' to refresh.", hintMaxW)
			empty = a.styles.Muted.Render("  " + emptyMsg)
		}
		b.WriteString(empty)
		for i := 1; i < vis; i++ {
			b.WriteString("\n")
		}
		return b.String()
	}

	if hint := a.listenHintForSearch(hintMaxW); hint != "" {
		b.WriteString(a.styles.ToastInfo.Render("  " + hint))
		b.WriteString("\n")
	}

	activeSearch := strings.TrimSpace(a.search.Value()) != ""
	matchBadgeStyle := lipgloss.NewStyle().Foreground(a.styles.Theme.Yellow)

	end := min(len(a.filtered), a.offset+vis)
	for i := a.offset; i < end; i++ {
		e := a.filtered[i]
		isCur := i == a.cursor

		prefix := "  "
		if isCur {
			prefix = "▸ "
		}
		if hasSel {
			if a.selected[e.Key()] {
				prefix = "[✓] "
			} else if isCur {
				prefix = "▸[ ]"
			} else {
				prefix = "[ ] "
			}
		}

		portStr := fmt.Sprintf(":%d", e.Port)
		if a.cfg.IsFavorite(e.Port) {
			portStr = "★" + portStr
		}
		if e.IsSystem {
			portStr = "🔒" + fmt.Sprintf(":%d", e.Port)
		}

		rowCols := []string{
			prefix,
			PadRight(portStr, layout.portW),
		}
		if layout.showProto {
			rowCols = append(rowCols, PadRight(sanitize.Text(string(e.Protocol)), layout.protoW))
		}
		rowCols = append(rowCols,
			PadRight(fmt.Sprintf("%d", e.PID), layout.pidW),
			PadRight(sanitize.Text(e.ProcessName), layout.procW),
		)
		if layout.showMem {
			rowCols = append(rowCols, PadRight(FormatBytes(e.MemoryRSS), layout.memW))
		}
		if layout.showCPU {
			rowCols = append(rowCols, PadRight(fmt.Sprintf("%.1f%%", e.CPUPercent), layout.cpuW))
		}
		if layout.showUptime {
			rowCols = append(rowCols, PadRight(FormatUptime(e.Uptime), layout.upW))
		}
		if layout.showService {
			localAddr := sanitize.Text(e.LocalAddr)
			status := sanitize.Text(e.Status)
			tag := sanitize.Text(e.Tag)

			addr := localAddr
			if !e.IsListening() && status != "" {
				addr = fmt.Sprintf("%s (%s)", localAddr, status)
			}

			matchBadgePlain := ""
			if activeSearch {
				matchBadgePlain = MatchFieldBadge(a.matchAt(i, e).Field)
			}

			var servicePart string
			if matchBadgePlain != "" {
				mb := matchBadgeStyle.Render(Truncate(matchBadgePlain, layout.tagAddrW))
				mbW := lipgloss.Width(mb)
				rem := layout.tagAddrW - mbW - 1
				if rem < 3 {
					servicePart = mb
				} else if badge := a.styles.CategoryBadgeMax(e.Category, tag, rem); badge != "" {
					rem2 := rem - lipgloss.Width(badge) - 1
					if rem2 >= 3 && addr != "" {
						servicePart = mb + " " + badge + " " + a.styles.Muted.Render(Truncate(addr, rem2))
					} else {
						servicePart = mb + " " + badge
					}
				} else if addr != "" {
					servicePart = mb + " " + a.styles.Muted.Render(Truncate(addr, rem))
				} else {
					servicePart = mb
				}
			} else {
				badge := a.styles.CategoryBadgeMax(e.Category, tag, layout.tagAddrW)
				servicePart = Truncate(addr, layout.tagAddrW)
				if badge != "" {
					badgeW := lipgloss.Width(badge)
					rem := layout.tagAddrW - badgeW - 1
					if rem >= 3 && addr != "" {
						servicePart = badge + " " + a.styles.Muted.Render(Truncate(addr, rem))
					} else {
						servicePart = badge
					}
				}
			}
			rowCols = append(rowCols, servicePart)
		}

		rowText := strings.Join(rowCols, " ")
		if isCur {
			b.WriteString(a.styles.RowSelected.Width(width).Render(rowText))
		} else {
			b.WriteString(a.styles.Row.Width(width).Render(rowText))
		}
		if i < end-1 {
			b.WriteString("\n")
		}
	}

	// Pad remaining rows for a steady frame height.
	rendered := end - a.offset
	for i := rendered; i < vis; i++ {
		b.WriteString("\n")
	}

	return b.String()
}

func (a *App) renderInspector(width int) string {
	// InspectorBox has RoundedBorder (2 cols) + Padding(0, 1) (2 cols).
	// Width(boxW) excludes the border, so boxW = width - 2 yields total outer width == width.
	boxW := max(10, width-2)
	contentW := max(8, boxW-2)

	e, ok := a.currentEntry()
	if !ok {
		if contentW >= 30 {
			return a.styles.InspectorBox.Width(boxW).Render(
				a.styles.InspectorTitle.Render("Inspector") + "  " + a.styles.Muted.Render("No process selected"),
			)
		}
		return a.styles.InspectorBox.Width(boxW).Render(
			a.styles.InspectorTitle.Render(Truncate("Inspector — none", contentW)),
		)
	}

	procName := sanitize.Text(e.ProcessName)
	sysReason := sanitize.Text(e.SystemReason)
	titlePlain := fmt.Sprintf("Inspector • :%d (%s PID %d)", e.Port, procName, e.PID)
	var title string
	if e.IsSystem && sysReason != "" {
		sysPlain := "🔒 " + sysReason
		sysW := lipgloss.Width(sysPlain)
		if contentW-sysW-2 >= 18 {
			title = a.styles.InspectorTitle.Render(Truncate(titlePlain, contentW-sysW-2)) +
				"  " + lipgloss.NewStyle().Foreground(a.styles.Theme.Red).Bold(true).Render(sysPlain)
		} else {
			title = a.styles.InspectorTitle.Render(Truncate(titlePlain+" "+sysPlain, contentW))
		}
	} else {
		title = a.styles.InspectorTitle.Render(Truncate(titlePlain, contentW))
	}

	cmdText := sanitize.Text(sanitize.MaskSecrets(e.Cmdline))
	if strings.TrimSpace(cmdText) == "" {
		cmdText = sanitize.Text(e.Exe)
	}
	if strings.TrimSpace(cmdText) == "" {
		cmdText = "(unavailable — try elevated privileges)"
	}

	cwd := sanitize.Text(e.Cwd)
	if strings.TrimSpace(cwd) == "" {
		cwd = "—"
	}
	parentName := sanitize.Text(e.ParentName)
	parent := fmt.Sprintf("PID %d", e.PPID)
	if parentName != "" {
		parent = fmt.Sprintf("%s (%d)", parentName, e.PPID)
	}
	if e.PPID <= 0 {
		parent = "—"
	}

	metaLine := fmt.Sprintf(
		"CWD: %s  │  Parent: %s  │  Children: %d  │  Addr: %s:%d (%s)",
		Truncate(cwd, max(12, contentW/3)),
		Truncate(parent, 22),
		e.ChildrenCount,
		sanitize.Text(e.LocalAddr),
		e.Port,
		sanitize.Text(e.Family),
	)

	lines := []string{
		title,
		a.styles.Muted.Render("Cmd: ") + Truncate(cmdText, max(4, contentW-5)),
	}
	if strings.TrimSpace(a.search.Value()) != "" {
		if matchLabel := MatchFieldLabel(a.currentMatch().Field); matchLabel != "" {
			const label = "Match: "
			labelW := lipgloss.Width(label)
			if contentW > labelW+2 {
				lines = append(lines, a.styles.Muted.Render(label)+lipgloss.NewStyle().Foreground(a.styles.Theme.Yellow).Render(Truncate(matchLabel, contentW-labelW)))
			} else {
				lines = append(lines, a.styles.Muted.Render(Truncate(label+matchLabel, contentW)))
			}
		}
	}
	containerName := sanitize.Text(e.ContainerName)
	containerImage := sanitize.Text(e.ContainerImage)
	if containerName != "" {
		containerInfo := containerName
		if containerImage != "" {
			containerInfo = fmt.Sprintf("%s (%s)", containerName, containerImage)
		}
		const label = "Container: "
		labelW := lipgloss.Width(label)
		if contentW > labelW+2 {
			lines = append(lines, a.styles.Muted.Render(label)+Truncate(containerInfo, contentW-labelW))
		} else {
			lines = append(lines, a.styles.Muted.Render(Truncate(label+containerInfo, contentW)))
		}
	}
	lines = append(lines, a.styles.Muted.Render(Truncate(metaLine, contentW)))

	return a.styles.InspectorBox.Width(boxW).Render(strings.Join(lines, "\n"))
}

func (a *App) renderFooter(width int) string {
	avail := width - 1
	if avail < 1 {
		avail = 1
	}

	var toast string
	if a.toastText != "" {
		toastPlain := Truncate(sanitize.Text(a.toastText), avail)
		switch a.toastLevel {
		case toastSuccess:
			toast = a.styles.ToastSuccess.Render(toastPlain)
		case toastWarning:
			toast = a.styles.ToastWarning.Render(toastPlain)
		case toastError:
			toast = a.styles.ToastError.Render(toastPlain)
		default:
			toast = a.styles.ToastInfo.Render(toastPlain)
		}
	}

	helpPlain := Truncate(
		"↑/k ↓/j move • / filter • x kill • X tree-kill • o/y open/copy • space select • l listen/all • s sort • tab details • t theme • ? help • q quit",
		avail,
	)
	help := a.styles.HelpBar.Render(helpPlain)
	if toast != "" {
		return " " + toast + "\n " + help
	}
	return " " + help
}

func (a *App) renderConfirmScreen(width int) string {
	var lines []string
	action := "Terminate"
	if a.confirm.mode == process.ModeTree {
		action = "Tree-Kill (with child processes)"
	}

	boxW := min(max(36, width-4), 76)
	lines = append(lines, lipgloss.NewStyle().Bold(true).Foreground(a.styles.Theme.Red).Render("⚠ Confirmation Required: "+action))
	lines = append(lines, "")
	for _, r := range a.confirm.reasons {
		lines = append(lines, "  • "+sanitize.Text(r))
	}
	lines = append(lines, "")
	lines = append(lines, a.styles.Muted.Render("Press [y] or [Enter] to confirm, [n] or [Esc] to cancel."))

	box := a.styles.ConfirmBox.Width(boxW).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(width, max(a.height, 18), lipgloss.Center, lipgloss.Center, box)
}

func (a *App) renderHelpScreen(width int) string {
	boxW := min(max(36, width-4), 76)
	contentW := max(20, boxW-4)
	metaSummary := Truncate(fmt.Sprintf("%s v%s • %s", buildinfo.AppName, buildinfo.Version, buildinfo.License), contentW)
	metaSource := Truncate(buildinfo.ShortSourceURL, contentW)
	metaCopy := Truncate(buildinfo.Copyright, contentW)
	metaWarranty := Truncate("No warranty. Redistributable under GPL-3.0-only.", contentW)
	filterDescW := max(1, contentW-18)
	filterLine1 := "  /               " + Truncate("Filter (:3000, port:, pid:, proc:,", filterDescW)
	filterLine2 := "                  " + Truncate("tag:, container:, cmd:, addr:)", filterDescW)
	helpLines := []string{
		a.styles.TitleBadge.Render("PORTKILL — KEYBINDINGS"),
		"",
		"  ↑ / k, ↓ / j    Move cursor",
		"  g / G           Jump to top / bottom",
		filterLine1,
		filterLine2,
		"  esc             Clear filter or selection",
		"  x / del         Instant kill (graceful -> force)",
		"  X               Instant tree-kill (process + children)",
		"  o / O           Open port URL / Open CWD folder",
		"  y / Y           Copy port URL / Copy command line",
		"  space / c       Toggle multi-select / clear selection",
		"  l               Toggle LISTEN Only vs All connections",
		"  s               Cycle sort (Port / CPU / Mem / PID)",
		"  tab / enter     Toggle Inspector details panel",
		"  r               Force immediate refresh",
		"  t               Switch color theme (tokyo-night / catppuccin / nord)",
		"  q / ctrl+c      Quit",
		"",
		a.styles.Muted.Render("Note: Dev processes kill immediately; system/batch actions ask confirmation."),
		a.styles.Muted.Render(metaSummary),
		a.styles.Muted.Render(metaSource),
		a.styles.Muted.Render(metaCopy),
		a.styles.Muted.Render(metaWarranty),
		a.styles.Muted.Render("Press ?, esc, or q to close help."),
	}
	box := a.styles.HelpModal.Width(boxW).Render(strings.Join(helpLines, "\n"))
	return lipgloss.Place(width, max(a.height, 29), lipgloss.Center, lipgloss.Center, box)
}
