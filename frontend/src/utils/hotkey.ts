const DISABLED_HOTKEY_VALUES = new Set(["", "none", "off", "disabled"]);

export function isHotkeyDisabled(hotkey: string | null | undefined): boolean {
  const normalized = (hotkey ?? "").trim().toLowerCase();
  return DISABLED_HOTKEY_VALUES.has(normalized);
}
