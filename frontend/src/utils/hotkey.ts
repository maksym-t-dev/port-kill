// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

const DISABLED_HOTKEY_VALUES = new Set(["", "none", "off", "disabled"]);

export function isHotkeyDisabled(hotkey: string | null | undefined): boolean {
  const normalized = (hotkey ?? "").trim().toLowerCase();
  return DISABLED_HOTKEY_VALUES.has(normalized);
}
