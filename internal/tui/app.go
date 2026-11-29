package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"portkill/internal/config"
	"portkill/internal/ports"
	"portkill/internal/process"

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
	toastError
)

type scanMsg struct {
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

type confirmPayload struct {
	targets []ports.PortEntry
	mode    process.KillMode
	reasons []string
}

// App is the main Bubble Tea model for PortKill.
type App struct {
	scanner ports.Scanner
	killer  process.Killer
	cfg     config.Config
	keys    KeyMap
	styles  Styles
	themeIdx int

	width  int
	height int

	entries  []ports.PortEntry
	filtered []ports.PortEntry
	cursor   int
	offset   int
	selected map[string]bool

	includeAll    bool
	sortField     SortField
	showInspector bool
	scanning      bool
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
	ti.Placeholder = "port, process, tag, cmdline..."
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
		keys:          DefaultKeyMap(),
		styles:        styles,
		themeIdx:      themeIdx,
		selected:      make(map[string]bool),
		includeAll:    !cfg.DefaultListenOnly,
		sortField:     SortPort,
		showInspector: true,
		scanning:      true,
		search:        ti,
		spinner:       sp,
	}
}

func (a *App) Init() tea.Cmd {
	return tea.Batch(
		a.spinner.Tick,
		a.scanCmd(),
		a.tickCmd(),
	)
}

func (a *App) scanCmd() tea.Cmd {
	includeAll := a.includeAll
	scanner := a.scanner
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		entries, err := scanner.Scan(ctx, ports.ScanOptions{IncludeAll: includeAll})
		return scanMsg{entries: entries, err: err}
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
			results = append(results, killer.Kill(ctx, t.PID, mode))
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
		a.scanning = false
		if msg.err != nil {
			cmd := a.setToast(fmt.Sprintf("Scan error: %v", msg.err), toastError)
			return a, cmd
		}
		prevKey := a.currentKey()
		a.entries = msg.entries
		a.rebuildFiltered(prevKey)
		return a, nil

	case killDoneMsg:
		var cmds []tea.Cmd
		succeeded := 0
		totalKilled := 0
		var firstErr error
		for _, r := range msg.results {
			if r.Err != nil {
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
			a.rebuildFiltered(a.currentKey())
		}
		return a, cmd
	}

	// modeNormal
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
		return a, a.setToast("Theme: "+nextTheme.Name, toastInfo)

	case key.Matches(msg, a.keys.Kill):
		return a, a.triggerKill(process.ModeGraceful)

	case key.Matches(msg, a.keys.TreeKill):
		return a, a.triggerKill(process.ModeTree)
	}

	return a, nil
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
		if t.IsSystem && a.cfg.ConfirmOnSystem {
			needsConfirm = true
			reason := t.SystemReason
			if reason == "" {
				reason = "Protected system process"
			}
			reasons = append(reasons, fmt.Sprintf("%s (PID %d): %s", t.ProcessName, t.PID, reason))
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
	a.toastText = text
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

func (a *App) rebuildFiltered(preserveKey string) {
	a.filtered = FilterAndSort(a.entries, a.search.Value(), a.sortField)
	if preserveKey != "" {
		for i, e := range a.filtered {
			if e.Key() == preserveKey {
				a.cursor = i
				a.clampCursor()
				return
			}
		}
	}
	a.clampCursor()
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
	if a.showInspector {
		reserved += 5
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
	if a.offset < 0 {
		a.offset = 0
	}
}

func (a *App) View() string {
	if a.width > 0 && a.width < 45 {
		return "Terminal too narrow for PortKill (min 45 cols)."
	}

	innerW := a.width - 4
	if innerW < 76 {
		innerW = 76
	}

	var sections []string
	sections = append(sections, a.renderHeader(innerW))
	sections = append(sections, a.renderSearchBar(innerW))
	sections = append(sections, a.renderTable(innerW))

	if a.showInspector {
		sections = append(sections, a.renderInspector(innerW))
	}

	mainBox := a.styles.Frame.Width(innerW + 2).Render(strings.Join(sections, "\n"))

	if a.mode == modeConfirm && a.confirm != nil {
		return a.renderConfirmScreen(innerW)
	}
	if a.mode == modeHelp {
		return a.renderHelpScreen(innerW)
	}

	footer := a.renderFooter(innerW + 2)
	return mainBox + "\n" + footer
}

func (a *App) renderHeader(width int) string {
	title := a.styles.TitleBadge.Render("PORTKILL")

	spin := "●"
	if a.scanning {
		spin = a.spinner.View()
	}

	countPill := a.styles.Pill.Render(fmt.Sprintf("%d/%d ports", len(a.filtered), len(a.entries)))

	listenPill := a.styles.PillActive.Render("LISTEN")
	if a.includeAll {
		listenPill = a.styles.Pill.
			Foreground(a.styles.Theme.Bg).
			Background(a.styles.Theme.Yellow).
			Bold(true).
			Render("ALL")
	}

	sortPill := a.styles.Pill.Render(a.sortField.Label())
	themePill := a.styles.Pill.Render(a.styles.Theme.Name)

	selPill := ""
	if len(a.selected) > 0 {
		selPill = " " + a.styles.Pill.
			Foreground(a.styles.Theme.Bg).
			Background(a.styles.Theme.Magenta).
			Bold(true).
			Render(fmt.Sprintf("%d selected", len(a.selected)))
	}

	left := title + " " + countPill + selPill
	right := fmt.Sprintf("%s %s %s %s", spin, listenPill, sortPill, themePill)

	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (a *App) renderSearchBar(width int) string {
	a.search.Width = max(20, width-12)
	box := a.styles.SearchBox
	if a.mode == modeSearch {
		box = a.styles.SearchBoxFocus
	}
	hint := ""
	if a.mode != modeSearch && a.search.Value() == "" {
		hint = a.styles.Muted.Render("press / to filter")
	} else if a.mode == modeSearch {
		hint = a.styles.Muted.Render("enter apply • esc clear")
	}

	inputView := a.search.View()
	gap := width - lipgloss.Width(inputView) - lipgloss.Width(hint) - 2
	if gap < 1 {
		gap = 1
	}
	return box.Width(width).Render(inputView + strings.Repeat(" ", gap) + hint)
}

func (a *App) renderTable(width int) string {
	// Dynamic column widths
	hasSel := len(a.selected) > 0
	selW := 0
	if hasSel {
		selW = 4
	}
	portW := 9
	protoW := 6
	pidW := 8
	memW := 9
	cpuW := 7
	upW := 8
	procW := 18
	tagAddrW := width - (2 + selW + portW + protoW + pidW + procW + memW + cpuW + upW + 8)
	if tagAddrW < 14 {
		procW = 14
		tagAddrW = max(10, width-(2+selW+portW+protoW+pidW+procW+memW+cpuW+upW+8))
	}

	var b strings.Builder

	headerCols := []string{
		"  ",
		PadRight("PORT", portW),
		PadRight("PROTO", protoW),
		PadRight("PID", pidW),
		PadRight("PROCESS", procW),
		PadRight("MEM", memW),
		PadRight("CPU", cpuW),
		PadRight("UPTIME", upW),
		PadRight("SERVICE / ADDR", tagAddrW),
	}
	if hasSel {
		headerCols[0] = "SEL "
	}
	b.WriteString(a.styles.TableHeader.Width(width).Render(strings.Join(headerCols, " ")))
	b.WriteString("\n")

	vis := a.visibleRows()
	if len(a.filtered) == 0 {
		empty := a.styles.Muted.Render("  No matching ports found. Press 'l' to toggle ALL connections or 'r' to refresh.")
		b.WriteString(empty)
		for i := 1; i < vis; i++ {
			b.WriteString("\n")
		}
		return b.String()
	}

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

		cpuStr := fmt.Sprintf("%.1f%%", e.CPUPercent)
		memStr := FormatBytes(e.MemoryRSS)
		upStr := FormatUptime(e.Uptime)

		addr := e.LocalAddr
		if !e.IsListening() && e.Status != "" {
			addr = fmt.Sprintf("%s (%s)", e.LocalAddr, e.Status)
		}

		badge := a.styles.CategoryBadge(e.Category, e.Tag)
		servicePart := Truncate(addr, tagAddrW)
		if badge != "" {
			rem := max(4, tagAddrW-lipgloss.Width(badge)-1)
			servicePart = badge + " " + a.styles.Muted.Render(Truncate(addr, rem))
		}

		rowText := strings.Join([]string{
			prefix,
			PadRight(portStr, portW),
			PadRight(string(e.Protocol), protoW),
			PadRight(fmt.Sprintf("%d", e.PID), pidW),
			PadRight(e.ProcessName, procW),
			PadRight(memStr, memW),
			PadRight(cpuStr, cpuW),
			PadRight(upStr, upW),
			servicePart,
		}, " ")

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
	e, ok := a.currentEntry()
	if !ok {
		return a.styles.InspectorBox.Width(width).Render(
			a.styles.InspectorTitle.Render("Inspector") + "  " + a.styles.Muted.Render("No process selected"),
		)
	}

	title := a.styles.InspectorTitle.Render(fmt.Sprintf("Inspector • :%d (%s PID %d)", e.Port, e.ProcessName, e.PID))
	if e.IsSystem && e.SystemReason != "" {
		title += "  " + lipgloss.NewStyle().Foreground(a.styles.Theme.Red).Bold(true).Render("🔒 "+e.SystemReason)
	}

	cmdText := e.Cmdline
	if cmdText == "" {
		cmdText = e.Exe
	}
	if cmdText == "" {
		cmdText = "(unavailable — try elevated privileges)"
	}

	cwd := e.Cwd
	if cwd == "" {
		cwd = "—"
	}
	parent := fmt.Sprintf("PID %d", e.PPID)
	if e.ParentName != "" {
		parent = fmt.Sprintf("%s (%d)", e.ParentName, e.PPID)
	}
	if e.PPID <= 0 {
		parent = "—"
	}

	metaLine := fmt.Sprintf(
		"CWD: %s  │  Parent: %s  │  Children: %d  │  Addr: %s:%d (%s)",
		Truncate(cwd, max(18, width/3)),
		Truncate(parent, 22),
		e.ChildrenCount,
		e.LocalAddr,
		e.Port,
		e.Family,
	)

	content := strings.Join([]string{
		title,
		a.styles.Muted.Render("Cmd: ") + Truncate(cmdText, max(30, width-8)),
		a.styles.Muted.Render(Truncate(metaLine, max(30, width-4))),
	}, "\n")

	return a.styles.InspectorBox.Width(width).Render(content)
}

func (a *App) renderFooter(width int) string {
	var toast string
	if a.toastText != "" {
		switch a.toastLevel {
		case toastSuccess:
			toast = a.styles.ToastSuccess.Render(a.toastText)
		case toastError:
			toast = a.styles.ToastError.Render(a.toastText)
		default:
			toast = a.styles.ToastInfo.Render(a.toastText)
		}
	}

	help := a.styles.HelpBar.Render(
		"↑/k ↓/j move • / filter • x kill • X tree-kill • space select • l listen/all • s sort • tab details • t theme • ? help • q quit",
	)
	if toast != "" {
		return " " + toast + "\n " + Truncate(help, width)
	}
	return " " + Truncate(help, width)
}

func (a *App) renderConfirmScreen(width int) string {
	var lines []string
	action := "Terminate"
	if a.confirm.mode == process.ModeTree {
		action = "Tree-Kill (with child processes)"
	}

	lines = append(lines, lipgloss.NewStyle().Bold(true).Foreground(a.styles.Theme.Red).Render("⚠ Confirmation Required: "+action))
	lines = append(lines, "")
	for _, r := range a.confirm.reasons {
		lines = append(lines, "  • "+r)
	}
	lines = append(lines, "")
	lines = append(lines, a.styles.Muted.Render("Press [y] or [Enter] to confirm, [n] or [Esc] to cancel."))

	box := a.styles.ConfirmBox.Width(min(width, 76)).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(max(width, 80), max(a.height, 18), lipgloss.Center, lipgloss.Center, box)
}

func (a *App) renderHelpScreen(width int) string {
	helpLines := []string{
		a.styles.TitleBadge.Render("PORTKILL — KEYBINDINGS"),
		"",
		"  ↑ / k, ↓ / j    Move cursor",
		"  g / G           Jump to top / bottom",
		"  /               Filter by port, name, tag, cmdline",
		"  esc             Clear filter or selection",
		"  x / del         Instant kill (graceful -> force)",
		"  X               Instant tree-kill (process + children)",
		"  space / c       Toggle multi-select / clear selection",
		"  l               Toggle LISTEN Only vs All connections",
		"  s               Cycle sort (Port / CPU / Mem / PID)",
		"  tab / enter     Toggle Inspector details panel",
		"  r               Force immediate refresh",
		"  t               Switch color theme (tokyo-night / catppuccin / nord)",
		"  q / ctrl+c      Quit",
		"",
		a.styles.Muted.Render("Note: Dev processes kill immediately; system/batch actions ask confirmation."),
		a.styles.Muted.Render("Press ?, esc, or q to close help."),
	}
	box := a.styles.HelpModal.Width(min(width, 76)).Render(strings.Join(helpLines, "\n"))
	return lipgloss.Place(max(width, 80), max(a.height, 22), lipgloss.Center, lipgloss.Center, box)
}
