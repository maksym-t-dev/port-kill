// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package bridge

import (
	"context"
	"errors"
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

	goprocess "github.com/shirou/gopsutil/v4/process"
)

const (
	protectedProcessError = "Protected OS process cannot be terminated from Popover UI"
	scanTimeout           = 3 * time.Second
	killTimeout           = 5 * time.Second
)

// PortItem is the JSON DTO returned to the WebView2 frontend for each socket entry.
type PortItem struct {
	Key             string  `json:"key"`
	Port            uint32  `json:"port"`
	Protocol        string  `json:"protocol"`
	Family          string  `json:"family"`
	LocalAddr       string  `json:"local_addr"`
	RemoteAddr      string  `json:"remote_addr,omitempty"`
	Status          string  `json:"status"`
	PID             int32   `json:"pid"`
	PPID            int32   `json:"ppid"`
	ParentName      string  `json:"parent_name,omitempty"`
	ProcessName     string  `json:"process_name"`
	Cmdline         string  `json:"cmdline,omitempty"`
	Exe             string  `json:"exe,omitempty"`
	Cwd             string  `json:"cwd,omitempty"`
	CPUPercent      float64 `json:"cpu_percent"`
	MemoryRSS       uint64  `json:"memory_rss"`
	MemoryFormatted string  `json:"memory_formatted"`
	UptimeSeconds   int64   `json:"uptime_seconds"`
	UptimeFormatted string  `json:"uptime_formatted"`
	ChildrenCount   int     `json:"children_count"`
	Tag             string  `json:"tag,omitempty"`
	Category        string  `json:"category"`
	IsFavorite      bool    `json:"is_favorite"`
	IsSystem        bool    `json:"is_system"`
	SystemReason    string  `json:"system_reason,omitempty"`
	ReadOnly        bool    `json:"read_only"`
	ContainerID     string  `json:"container_id,omitempty"`
	ContainerName   string  `json:"container_name,omitempty"`
	ContainerImage  string  `json:"container_image,omitempty"`
	ContainerHost   bool    `json:"container_host,omitempty"`
	LocalURL        string  `json:"local_url,omitempty"`
}

// HiddenPortItem is a lightweight summary of a socket hidden from the Dev Ports tab
// (either a protected system listener or a non-listening socket) for search hints.
type HiddenPortItem struct {
	Port           uint32 `json:"port"`
	Protocol       string `json:"protocol"`
	LocalAddr      string `json:"local_addr"`
	RemoteAddr     string `json:"remote_addr,omitempty"`
	Status         string `json:"status"`
	PID            int32  `json:"pid"`
	ProcessName    string `json:"process_name"`
	Tag            string `json:"tag,omitempty"`
	IsSystem       bool   `json:"is_system"`
	SystemReason   string `json:"system_reason,omitempty"`
	ContainerName  string `json:"container_name,omitempty"`
	ContainerImage string `json:"container_image,omitempty"`
	ContainerID    string `json:"container_id,omitempty"`
}

// PortListResponse wraps the scanned port list and counts for the popover UI.
type PortListResponse struct {
	Items       []PortItem       `json:"items"`
	HiddenItems []HiddenPortItem `json:"hidden_items,omitempty"`
	DevCount    int              `json:"dev_count"`
	TotalCount  int              `json:"total_count"`
	Error       string           `json:"error,omitempty"`
}

// KillResponse describes the outcome of a process termination request from the UI.
type KillResponse struct {
	Success     bool   `json:"success"`
	PID         int32  `json:"pid"`
	KilledCount int    `json:"killed_count"`
	Message     string `json:"message,omitempty"`
	Error       string `json:"error,omitempty"`
}

// ActionResponse describes the outcome of a UI quick-action request (opening URL or folder).
type ActionResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// SettingsDTO represents user settings exchanged with the WebView2 settings view.
type SettingsDTO struct {
	Hotkey            string `json:"hotkey"`
	Theme             string `json:"theme"`
	RefreshIntervalMs int    `json:"refresh_interval_ms"`
	ShowAdvancedTab   bool   `json:"show_advanced_tab"`
	Autostart         bool   `json:"autostart"`
	HotkeyError       string `json:"hotkey_error,omitempty"`
}

// AppInfoDTO exposes static application version, license, copyright, and source metadata.
type AppInfoDTO struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	License   string `json:"license"`
	Copyright string `json:"copyright"`
	SourceURL string `json:"source_url"`
}

// HostHooks connects the bridge to desktop host capabilities (tray, hotkey, autostart, TUI, quick actions).
type HostHooks struct {
	GetAutostart      func() (bool, error)
	SetAutostart      func(enabled bool) error
	ApplyHotkey       func(hotkey string) error
	OpenTUI           func() error
	HideWindow        func()
	SetPinned         func(pinned bool)
	SetCollapsed      func(collapsed bool)
	StartDrag         func()
	OnDevCountChanged func(devCount int)
	SaveConfigFunc    func(cfg config.Config) error
	OpenURL           func(rawURL string) error
	OpenFolder        func(dir string) error
}

// Bridge exposes PortKill backend operations to the WebView2 desktop frontend.
type Bridge struct {
	scanner ports.Scanner
	killer  process.Killer
	hooks   HostHooks

	mu                 sync.Mutex
	settingsMu         sync.Mutex
	scanSeq            uint64
	lastAppliedScanSeq uint64
	cfg                config.Config
	lastEntries        map[int32]ports.PortEntry
	allowedURLs        map[string]struct{}
	allowedFolders     map[string]struct{}
	inspectProcess     processInspector
}

type processInfo struct {
	name         string
	exe          string
	createTime   int64
	accessDenied bool
	notFound     bool
}

type processInspector func(ctx context.Context, pid int32) (processInfo, error)

// New constructs a Bridge backed by scanner, killer, initial config, and desktop host hooks.
func New(scanner ports.Scanner, killer process.Killer, cfg config.Config, hooks HostHooks) *Bridge {
	if hooks.SaveConfigFunc == nil {
		hooks.SaveConfigFunc = config.Save
	}
	if hooks.OpenURL == nil {
		hooks.OpenURL = opener.OpenURL
	}
	if hooks.OpenFolder == nil {
		hooks.OpenFolder = opener.OpenFolder
	}
	return &Bridge{
		scanner:        scanner,
		killer:         killer,
		hooks:          hooks,
		cfg:            cfg,
		lastEntries:    make(map[int32]ports.PortEntry),
		allowedURLs:    make(map[string]struct{}),
		allowedFolders: make(map[string]struct{}),
		inspectProcess: defaultInspectProcess,
	}
}

// ListPorts scans active sockets for the requested tab ("dev" or "advanced").
func (b *Bridge) ListPorts(tab string) (PortListResponse, error) {
	if b.scanner == nil {
		err := errors.New("port scanner is not configured")
		return PortListResponse{Items: []PortItem{}, Error: err.Error()}, err
	}

	showAll := strings.EqualFold(strings.TrimSpace(tab), "advanced")
	ctx, cancel := context.WithTimeout(context.Background(), scanTimeout)
	defer cancel()

	b.mu.Lock()
	b.scanSeq++
	seq := b.scanSeq
	cfg := b.cfg
	b.mu.Unlock()

	// Always scan with IncludeAll: true so dev_count, total_count, and the PID safety
	// cache remain consistent regardless of which tab is active.
	entries, err := b.scanner.Scan(ctx, ports.ScanOptions{IncludeAll: true})
	if err != nil {
		return PortListResponse{Items: []PortItem{}, Error: sanitize.Text(err.Error())}, err
	}

	nextCache := make(map[int32]ports.PortEntry, len(entries))
	nextURLs := make(map[string]struct{})
	nextFolders := make(map[string]struct{})
	checkedFolders := make(map[string]struct{})
	items := make([]PortItem, 0, len(entries))
	var hiddenItems []HiddenPortItem
	devCount := 0

	for _, e := range entries {
		cacheEntryForPID(nextCache, e)

		listening := e.IsListening()
		if listening && !e.IsSystem {
			devCount++
		}

		if !showAll && (e.IsSystem || !listening) {
			hiddenItems = append(hiddenItems, toHiddenPortItem(e))
			continue
		}

		if e.Cwd != "" {
			if _, seen := checkedFolders[e.Cwd]; !seen {
				checkedFolders[e.Cwd] = struct{}{}
				if cleanDir, folderErr := opener.ValidateFolder(e.Cwd); folderErr == nil {
					nextFolders[cleanDir] = struct{}{}
				}
			}
		}

		item := toPortItem(e, cfg.IsFavorite(e.Port))
		if item.LocalURL != "" {
			nextURLs[item.LocalURL] = struct{}{}
		}
		items = append(items, item)
	}

	committed := false
	b.mu.Lock()
	if seq >= b.lastAppliedScanSeq {
		b.lastAppliedScanSeq = seq
		b.lastEntries = nextCache
		b.allowedURLs = nextURLs
		b.allowedFolders = nextFolders
		committed = true
	}
	b.mu.Unlock()

	if committed && b.hooks.OnDevCountChanged != nil {
		b.hooks.OnDevCountChanged(devCount)
	}

	return PortListResponse{
		Items:       items,
		HiddenItems: hiddenItems,
		DevCount:    devCount,
		TotalCount:  len(entries),
	}, nil
}

// KillPort terminates a non-system process by PID (and optionally its child tree).
func (b *Bridge) KillPort(pid int32, tree bool, confirmSensitive bool) (KillResponse, error) {
	if pid <= 0 || int(pid) == os.Getpid() {
		return KillResponse{
			Success: false,
			PID:     pid,
			Error:   protectedProcessError,
		}, nil
	}

	b.mu.Lock()
	cached, hasCached := b.lastEntries[pid]
	inspect := b.inspectProcess
	b.mu.Unlock()

	if !hasCached {
		return KillResponse{
			Success: false,
			PID:     pid,
			Error:   fmt.Sprintf("PID %d is not in the active port list; refresh the port list and try again", pid),
		}, nil
	}

	if inspect == nil {
		inspect = defaultInspectProcess
	}

	var procName string
	var procExe string
	var accessDenied bool
	var cachedSystem bool
	if hasCached {
		procName = cached.ProcessName
		procExe = cached.Exe
		accessDenied = cached.AccessDenied
		cachedSystem = cached.IsSystem
	}

	assessedSystem, _ := ports.AssessSafetyWithExe(pid, procName, procExe, accessDenied)
	if cachedSystem || assessedSystem {
		return KillResponse{
			Success: false,
			PID:     pid,
			Error:   protectedProcessError,
		}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), killTimeout)
	defer cancel()

	info, err := inspect(ctx, pid)
	if info.notFound || isProcessNotFoundErr(err) {
		return KillResponse{
			Success: false,
			PID:     pid,
			Error:   fmt.Sprintf("process %d is not running", pid),
		}, nil
	}
	if err != nil {
		info.accessDenied = true
	}
	if liveSys, _ := ports.AssessSafetyWithExe(pid, info.name, info.exe, info.accessDenied); liveSys {
		return KillResponse{
			Success: false,
			PID:     pid,
			Error:   protectedProcessError,
		}, nil
	}

	if info.createTime <= 0 || strings.TrimSpace(info.name) == "" {
		return KillResponse{
			Success: false,
			PID:     pid,
			Error:   fmt.Sprintf("cannot verify process identity for PID %d; refresh the port list and try again", pid),
		}, nil
	}

	if hasCached {
		if cached.IsSystem {
			return KillResponse{
				Success: false,
				PID:     pid,
				Error:   protectedProcessError,
			}, nil
		}
		if cached.CreateTime > 0 {
			if info.createTime <= 0 {
				return KillResponse{
					Success: false,
					PID:     pid,
					Error:   fmt.Sprintf("cannot verify process identity for PID %d; refresh the port list and try again", pid),
				}, nil
			}
			if info.createTime != cached.CreateTime {
				return KillResponse{
					Success: false,
					PID:     pid,
					Error:   fmt.Sprintf("PID %d was reused by another process; refresh the port list and try again", pid),
				}, nil
			}
		}
		if cached.ProcessName != "" && info.name != "" && !strings.EqualFold(cached.ProcessName, info.name) {
			return KillResponse{
				Success: false,
				PID:     pid,
				Error:   fmt.Sprintf("process identity mismatch for PID %d; refresh the port list and try again", pid),
			}, nil
		}
	}

	isContainerHost := (hasCached && cached.ContainerHost) || ports.IsContainerHostName(info.name)
	if isContainerHost && !confirmSensitive {
		return KillResponse{
			Success: false,
			PID:     pid,
			Error:   "Confirmation required to terminate Docker container host process",
		}, nil
	}

	if b.killer == nil {
		err := errors.New("process killer is not configured")
		return KillResponse{Success: false, PID: pid, Error: sanitize.Text(err.Error())}, err
	}

	mode := process.ModeGraceful
	if tree {
		mode = process.ModeTree
	}

	expectedCT := cached.CreateTime
	if expectedCT <= 0 {
		expectedCT = info.createTime
	}

	var res process.KillResult
	if sk, ok := b.killer.(process.SafeKiller); ok {
		res = sk.KillWithOptions(ctx, pid, process.KillOptions{
			Mode:               mode,
			ExpectedCreateTime: expectedCT,
		})
	} else {
		res = b.killer.Kill(ctx, pid, mode)
	}
	if res.Err != nil {
		return KillResponse{
			Success:     false,
			PID:         pid,
			KilledCount: res.KilledCount,
			Error:       sanitize.Text(res.Err.Error()),
		}, nil
	}

	msg := fmt.Sprintf("Terminated PID %d", pid)
	if tree && res.KilledCount > 1 {
		msg = fmt.Sprintf("Terminated process tree for PID %d (%d processes)", pid, res.KilledCount)
	}

	return KillResponse{
		Success:     true,
		PID:         pid,
		KilledCount: res.KilledCount,
		Message:     msg,
	}, nil
}

// GetSettings returns the current configuration and autostart state.
func (b *Bridge) GetSettings() (SettingsDTO, error) {
	b.mu.Lock()
	cfg := b.cfg
	b.mu.Unlock()

	autostart := false
	if b.hooks.GetAutostart != nil {
		val, err := b.hooks.GetAutostart()
		if err != nil {
			return SettingsDTO{}, err
		}
		autostart = val
	}

	return SettingsDTO{
		Hotkey:            cfg.Hotkey,
		Theme:             cfg.Theme,
		RefreshIntervalMs: cfg.RefreshIntervalMs,
		ShowAdvancedTab:   cfg.ShowAdvancedTab,
		Autostart:         autostart,
	}, nil
}

// SaveSettings validates, applies, and persists updated desktop preferences.
func (b *Bridge) SaveSettings(req SettingsDTO) (SettingsDTO, error) {
	b.settingsMu.Lock()
	defer b.settingsMu.Unlock()

	theme := normalizeTheme(req.Theme)
	interval := req.RefreshIntervalMs
	if interval < config.MinRefreshIntervalMs {
		interval = config.MinRefreshIntervalMs
	}
	if interval > config.MaxRefreshIntervalMs {
		interval = config.MaxRefreshIntervalMs
	}
	hotkey := sanitize.Text(strings.TrimSpace(req.Hotkey))
	if len(hotkey) > config.MaxHotkeyLen {
		return SettingsDTO{}, fmt.Errorf("hotkey exceeds maximum length of %d characters", config.MaxHotkeyLen)
	}

	b.mu.Lock()
	nextCfg := b.cfg
	b.mu.Unlock()

	nextCfg.Theme = theme
	nextCfg.RefreshIntervalMs = interval
	nextCfg.Hotkey = hotkey
	nextCfg.ShowAdvancedTab = req.ShowAdvancedTab

	var prevAuto bool
	var hasPrevAuto bool
	if b.hooks.SetAutostart != nil {
		if b.hooks.GetAutostart != nil {
			if cur, err := b.hooks.GetAutostart(); err == nil {
				prevAuto = cur
				hasPrevAuto = true
			}
		}
		if err := b.hooks.SetAutostart(req.Autostart); err != nil {
			return SettingsDTO{}, err
		}
	}

	saveFn := b.hooks.SaveConfigFunc
	if saveFn == nil {
		saveFn = config.Save
	}
	if err := saveFn(nextCfg); err != nil {
		if b.hooks.SetAutostart != nil && hasPrevAuto {
			_ = b.hooks.SetAutostart(prevAuto)
		}
		return SettingsDTO{}, err
	}

	b.mu.Lock()
	b.cfg = nextCfg
	b.mu.Unlock()

	var hotkeyErr string
	if b.hooks.ApplyHotkey != nil {
		if err := b.hooks.ApplyHotkey(nextCfg.Hotkey); err != nil {
			hotkeyErr = sanitize.Text(err.Error())
		}
	}

	return SettingsDTO{
		Hotkey:            nextCfg.Hotkey,
		Theme:             nextCfg.Theme,
		RefreshIntervalMs: nextCfg.RefreshIntervalMs,
		ShowAdvancedTab:   nextCfg.ShowAdvancedTab,
		Autostart:         req.Autostart,
		HotkeyError:       hotkeyErr,
	}, nil
}

// OpenTUI launches the terminal UI via the host hook.
func (b *Bridge) OpenTUI() (bool, error) {
	if b.hooks.OpenTUI == nil {
		return false, errors.New("open TUI hook is not configured")
	}
	if err := b.hooks.OpenTUI(); err != nil {
		return false, err
	}
	return true, nil
}

// HideWindow hides the desktop popover window via the host hook.
func (b *Bridge) HideWindow() {
	if b.hooks.HideWindow != nil {
		b.hooks.HideWindow()
	}
}

// SetPinned pins or unpins the desktop popover window on top of all windows.
func (b *Bridge) SetPinned(pinned bool) bool {
	if b.hooks.SetPinned != nil {
		b.hooks.SetPinned(pinned)
	}
	return pinned
}

// SetCollapsed collapses or expands the desktop popover window to its compact header bar.
func (b *Bridge) SetCollapsed(collapsed bool) bool {
	if b.hooks.SetCollapsed != nil {
		b.hooks.SetCollapsed(collapsed)
	}
	return collapsed
}

// StartDrag begins an interactive native window drag on platforms that support it.
func (b *Bridge) StartDrag() {
	if b.hooks.StartDrag != nil {
		b.hooks.StartDrag()
	}
}

// GetAppInfo returns application metadata (version, license, copyright, source URL) for the About view.
func (b *Bridge) GetAppInfo() AppInfoDTO {
	return AppInfoDTO{
		Name:      buildinfo.AppName,
		Version:   buildinfo.Version,
		License:   buildinfo.License,
		Copyright: buildinfo.Copyright,
		SourceURL: buildinfo.SourceURL,
	}
}

// OpenURL validates rawURL as an HTTP(S) URL in the active allowlist and opens it via the configured host hook.
func (b *Bridge) OpenURL(rawURL string) (ActionResponse, error) {
	validURL, err := opener.ValidateHTTPURL(rawURL)
	if err != nil {
		return ActionResponse{Success: false, Error: sanitize.Text(err.Error())}, nil
	}

	b.mu.Lock()
	_, allowlisted := b.allowedURLs[validURL]
	b.mu.Unlock()

	if validURL != buildinfo.SourceURL && !allowlisted {
		return ActionResponse{
			Success: false,
			Error:   "URL is not in the active PortKill allowlist",
		}, nil
	}

	openFn := b.hooks.OpenURL
	if openFn == nil {
		openFn = opener.OpenURL
	}
	if err := openFn(validURL); err != nil {
		return ActionResponse{Success: false, Error: sanitize.Text(err.Error())}, nil
	}

	return ActionResponse{
		Success: true,
		Message: "Opened " + validURL,
	}, nil
}

// OpenFolder validates dir as an existing allowlisted directory and opens it via the configured host hook.
func (b *Bridge) OpenFolder(dir string) (ActionResponse, error) {
	cleanDir, err := opener.ValidateFolder(dir)
	if err != nil {
		return ActionResponse{Success: false, Error: sanitize.Text(err.Error())}, nil
	}

	b.mu.Lock()
	_, allowlisted := b.allowedFolders[cleanDir]
	b.mu.Unlock()

	if !allowlisted {
		return ActionResponse{
			Success: false,
			Error:   "Folder is not in the active PortKill allowlist",
		}, nil
	}

	openFn := b.hooks.OpenFolder
	if openFn == nil {
		openFn = opener.OpenFolder
	}
	if err := openFn(cleanDir); err != nil {
		return ActionResponse{Success: false, Error: sanitize.Text(err.Error())}, nil
	}

	return ActionResponse{
		Success: true,
		Message: "Opened " + cleanDir,
	}, nil
}

func cacheEntryForPID(cache map[int32]ports.PortEntry, entry ports.PortEntry) {
	if prev, exists := cache[entry.PID]; exists {
		if prev.IsSystem && !entry.IsSystem {
			return
		}
		if prev.AccessDenied && !entry.AccessDenied {
			entry.AccessDenied = true
		}
		if prev.CreateTime > 0 && entry.CreateTime == 0 {
			entry.CreateTime = prev.CreateTime
		}
		if prev.ContainerHost && !entry.ContainerHost {
			entry.ContainerHost = true
		}
	}
	cache[entry.PID] = entry
}

func defaultInspectProcess(ctx context.Context, pid int32) (processInfo, error) {
	p, err := goprocess.NewProcessWithContext(ctx, pid)
	if err != nil {
		if isProcessNotFoundErr(err) {
			return processInfo{notFound: true}, nil
		}
		return processInfo{accessDenied: true}, err
	}

	var info processInfo
	name, nameErr := p.NameWithContext(ctx)
	if nameErr != nil {
		if isProcessNotFoundErr(nameErr) {
			return processInfo{notFound: true}, nil
		}
		info.accessDenied = true
	} else {
		info.name = name
	}

	ct, ctErr := p.CreateTimeWithContext(ctx)
	if ctErr == nil && ct > 0 {
		info.createTime = ct
	} else if ctErr != nil {
		if isProcessNotFoundErr(ctErr) {
			return processInfo{notFound: true}, nil
		}
		if isAccessDeniedErr(ctErr) {
			info.accessDenied = true
		}
	}

	if exe, exeErr := p.ExeWithContext(ctx); exeErr == nil {
		info.exe = exe
	} else if isAccessDeniedErr(exeErr) {
		info.accessDenied = true
	}

	return info, nil
}

func isProcessNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, goprocess.ErrorProcessNotRunning) ||
		errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, os.ErrProcessDone) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") ||
		strings.Contains(msg, "not running") ||
		strings.Contains(msg, "no such process") ||
		strings.Contains(msg, "does not exist") ||
		strings.Contains(msg, "already finished")
}

func isAccessDeniedErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, goprocess.ErrorNotPermitted) || errors.Is(err, os.ErrPermission) || os.IsPermission(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "access is denied") ||
		strings.Contains(msg, "operation not permitted") ||
		strings.Contains(msg, "permission denied")
}

func localURLForEntry(e ports.PortEntry) string {
	if e.Protocol != ports.ProtoTCP || !e.IsListening() {
		return ""
	}
	u, err := opener.BuildPortURL(e.LocalAddr, e.Port, e.Tag, e.ProcessName, e.Cmdline)
	if err != nil {
		return ""
	}
	return u
}

func toPortItem(e ports.PortEntry, isFavorite bool) PortItem {
	var uptimeSeconds int64
	if e.Uptime > 0 {
		uptimeSeconds = int64(e.Uptime.Seconds())
	}

	// Compute localURL from raw e.Cmdline before secret masking so HTTPS flags are preserved.
	localURL := localURLForEntry(e)

	protocol := sanitize.Text(string(e.Protocol))
	family := sanitize.Text(e.Family)
	localAddr := sanitize.Text(e.LocalAddr)
	remoteAddr := sanitize.Text(e.RemoteAddr)
	status := sanitize.Text(e.Status)
	category := sanitize.Text(string(e.Category))
	containerID := sanitize.Text(e.ContainerID)

	key := sanitize.Text(e.Key())
	if status != "" && status != "LISTEN" && status != "NONE" {
		key += ":" + status
	}
	if remoteAddr != "" {
		key += ":" + remoteAddr
	}

	return PortItem{
		Key:             key,
		Port:            e.Port,
		Protocol:        protocol,
		Family:          family,
		LocalAddr:       localAddr,
		RemoteAddr:      remoteAddr,
		Status:          status,
		PID:             e.PID,
		PPID:            e.PPID,
		ParentName:      sanitize.Text(e.ParentName),
		ProcessName:     sanitize.Text(e.ProcessName),
		Cmdline:         sanitize.Text(sanitize.MaskSecrets(e.Cmdline)),
		Exe:             sanitize.Text(e.Exe),
		Cwd:             sanitize.Text(e.Cwd),
		CPUPercent:      e.CPUPercent,
		MemoryRSS:       e.MemoryRSS,
		MemoryFormatted: formatBytes(e.MemoryRSS),
		UptimeSeconds:   uptimeSeconds,
		UptimeFormatted: formatUptime(e.Uptime),
		ChildrenCount:   e.ChildrenCount,
		Tag:             sanitize.Text(e.Tag),
		Category:        category,
		IsFavorite:      isFavorite,
		IsSystem:        e.IsSystem,
		SystemReason:    sanitize.Text(e.SystemReason),
		ReadOnly:        e.IsSystem,
		ContainerID:     containerID,
		ContainerName:   sanitize.Text(e.ContainerName),
		ContainerImage:  sanitize.Text(e.ContainerImage),
		ContainerHost:   e.ContainerHost,
		LocalURL:        localURL,
	}
}

func toHiddenPortItem(e ports.PortEntry) HiddenPortItem {
	return HiddenPortItem{
		Port:           e.Port,
		Protocol:       sanitize.Text(string(e.Protocol)),
		LocalAddr:      sanitize.Text(e.LocalAddr),
		RemoteAddr:     sanitize.Text(e.RemoteAddr),
		Status:         sanitize.Text(e.Status),
		PID:            e.PID,
		ProcessName:    sanitize.Text(e.ProcessName),
		Tag:            sanitize.Text(e.Tag),
		IsSystem:       e.IsSystem,
		SystemReason:   sanitize.Text(e.SystemReason),
		ContainerName:  sanitize.Text(e.ContainerName),
		ContainerImage: sanitize.Text(e.ContainerImage),
		ContainerID:    sanitize.Text(e.ContainerID),
	}
}

func normalizeTheme(theme string) string {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "tokyo-night", "catppuccin", "nord":
		return strings.ToLower(strings.TrimSpace(theme))
	default:
		return "tokyo-night"
	}
}

func formatBytes(b uint64) string {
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

func formatUptime(d time.Duration) string {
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
