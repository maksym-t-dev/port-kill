//go:build !windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package tray

import "errors"

// ErrUnsupportedPlatform is returned when system tray operations are invoked on non-Windows OSes.
var ErrUnsupportedPlatform = errors.New("system tray is only supported on Windows")

// Callbacks connects system tray interactions to the desktop popover host.
type Callbacks struct {
	OnOpen       func()
	OnOpenTUI    func()
	IsAutostart  func() (bool, error)
	OnToggleAuto func(enabled bool) error
	OnQuit       func()
}

// Tray is a stub implementation on non-Windows platforms.
type Tray struct {
	cb Callbacks
}

// New constructs a stub Tray controller on non-Windows platforms.
func New(cb Callbacks) *Tray {
	return &Tray{cb: cb}
}

// Start returns ErrUnsupportedPlatform because the tray UI is only supported on Windows.
func (t *Tray) Start() error {
	return ErrUnsupportedPlatform
}

// Quit is a no-op on non-Windows platforms.
func (t *Tray) Quit() {}

// UpdateDevCount is a no-op on non-Windows platforms.
func (t *Tray) UpdateDevCount(count int) {}

// SetAutostartChecked is a no-op on non-Windows platforms.
func (t *Tray) SetAutostartChecked(checked bool) {}
