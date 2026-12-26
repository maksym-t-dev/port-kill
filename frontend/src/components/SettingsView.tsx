// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import React, { useEffect, useState } from "react";
import type { AppInfoDTO, SettingsDTO, ThemeName } from "../types";
import { isHotkeyDisabled } from "../utils/hotkey";
import { InfoIcon } from "./Icons";

interface SettingsViewProps {
  settings: SettingsDTO;
  appInfo: AppInfoDTO;
  isSaving: boolean;
  onPreviewTheme: (theme: ThemeName) => void;
  onSave: (draft: SettingsDTO) => Promise<void>;
  onOpenURL: (url: string) => void;
}

const HOTKEY_PRESETS: Array<{ label: string; value: string }> = [
  { label: "Ctrl+Alt+Shift+P", value: "Ctrl+Alt+Shift+P" },
  { label: "Ctrl+Alt+P", value: "Ctrl+Alt+P" },
  { label: "Alt+Shift+P", value: "Alt+Shift+P" },
  { label: "None / Disabled", value: "" },
];

const THEMES: Array<{
  id: ThemeName;
  label: string;
  swatches: [string, string, string];
}> = [
  {
    id: "tokyo-night",
    label: "Tokyo Night",
    swatches: ["#1a1b26", "#7aa2f7", "#9ece6a"],
  },
  {
    id: "catppuccin",
    label: "Catppuccin",
    swatches: ["#1e1e2e", "#89b4fa", "#cba6f7"],
  },
  {
    id: "nord",
    label: "Nord",
    swatches: ["#2e3440", "#88c0d0", "#a3be8c"],
  },
];

const INTERVAL_OPTIONS = [1000, 1500, 3000, 5000];

const isPresetDisabled = isHotkeyDisabled;

const isMacOS =
  typeof navigator !== "undefined" &&
  /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent);

const OS_NAME = isMacOS ? "macOS" : "Windows";
const TRAY_LOCATION = isMacOS ? "menu bar" : "system tray";

export const SettingsView: React.FC<SettingsViewProps> = ({
  settings,
  appInfo,
  isSaving,
  onPreviewTheme,
  onSave,
  onOpenURL,
}) => {
  const [draft, setDraft] = useState<SettingsDTO>(settings);

  useEffect(() => {
    setDraft(settings);
  }, [settings]);

  const hasChanges =
    draft.hotkey !== settings.hotkey ||
    draft.theme !== settings.theme ||
    draft.refresh_interval_ms !== settings.refresh_interval_ms ||
    draft.autostart !== settings.autostart ||
    draft.show_advanced_tab !== settings.show_advanced_tab;

  const handleThemeSelect = (theme: ThemeName) => {
    setDraft((prev) => ({ ...prev, theme }));
    onPreviewTheme(theme);
  };

  const handleCancel = () => {
    setDraft(settings);
    onPreviewTheme(settings.theme);
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!hasChanges) return;
    await onSave(draft);
  };

  return (
    <form className="pk-settings" onSubmit={handleSubmit}>
      {settings.hotkey_error && (
        <div className="pk-banner pk-banner-error" role="alert">
          <span className="pk-banner-icon">
            <InfoIcon size={14} />
          </span>
          <span>Hotkey error: {settings.hotkey_error}</span>
        </div>
      )}

      <section className="pk-setting-group">
        <div className="pk-setting-title">
          <span>Global Hotkey</span>
          <span className="pk-ins-label mono">
            {isPresetDisabled(draft.hotkey) ? "Disabled" : draft.hotkey.trim()}
          </span>
        </div>
        <p className="pk-setting-desc">
          Toggle the PortKill flyout from anywhere on {OS_NAME}.
        </p>

        <div className="pk-preset-row">
          {HOTKEY_PRESETS.map((preset) => {
            const selected =
              preset.value === ""
                ? isPresetDisabled(draft.hotkey)
                : draft.hotkey.trim().toLowerCase() === preset.value.toLowerCase();
            return (
              <button
                key={preset.label}
                type="button"
                className={`pk-chip ${selected ? "is-selected" : ""}`}
                onClick={() => setDraft((prev) => ({ ...prev, hotkey: preset.value }))}
              >
                {preset.label}
              </button>
            );
          })}
        </div>

        <input
          type="text"
          className="pk-input mono"
          value={draft.hotkey}
          onChange={(e) => setDraft((prev) => ({ ...prev, hotkey: e.target.value }))}
          placeholder="Custom shortcut (e.g. Ctrl+Alt+Shift+P or empty to disable)"
          aria-label="Custom global hotkey"
          maxLength={128}
          spellCheck={false}
        />
      </section>

      <section className="pk-setting-group">
        <div className="pk-setting-title">
          <span>Theme</span>
          <span className="pk-ins-label">Live preview</span>
        </div>
        <div className="pk-theme-grid">
          {THEMES.map((theme) => {
            const selected = draft.theme === theme.id;
            return (
              <button
                key={theme.id}
                type="button"
                className={`pk-theme-card ${selected ? "is-selected" : ""}`}
                onClick={() => handleThemeSelect(theme.id)}
              >
                <span className="pk-theme-swatches" aria-hidden="true">
                  {theme.swatches.map((hex) => (
                    <span
                      key={hex}
                      className="pk-swatch"
                      style={{ backgroundColor: hex }}
                    />
                  ))}
                </span>
                <span className="pk-theme-label">{theme.label}</span>
              </button>
            );
          })}
        </div>
      </section>

      <section className="pk-setting-group">
        <div className="pk-setting-title">
          <span>Auto-Refresh Interval</span>
        </div>
        <div className="pk-interval-row">
          {INTERVAL_OPTIONS.map((ms) => (
            <button
              key={ms}
              type="button"
              className={`pk-chip mono ${
                draft.refresh_interval_ms === ms ? "is-selected" : ""
              }`}
              onClick={() =>
                setDraft((prev) => ({ ...prev, refresh_interval_ms: ms }))
              }
            >
              {ms}ms
            </button>
          ))}
        </div>
      </section>

      <section className="pk-setting-group">
        <div className="pk-toggle-row">
          <div className="pk-toggle-text">
            <span className="pk-toggle-label">Autostart with {OS_NAME}</span>
            <span className="pk-toggle-sub">
              Launch PortKill in the {TRAY_LOCATION} at sign-in
            </span>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={draft.autostart}
            aria-label={`Autostart with ${OS_NAME}`}
            className={`pk-switch ${draft.autostart ? "is-on" : ""}`}
            onClick={() =>
              setDraft((prev) => ({ ...prev, autostart: !prev.autostart }))
            }
          >
            <span className="pk-switch-thumb" />
          </button>
        </div>

        <div className="pk-toggle-row">
          <div className="pk-toggle-text">
            <span className="pk-toggle-label">Show Advanced diagnostics tab</span>
            <span className="pk-toggle-sub">
              Inspect system and background OS socket bindings
            </span>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={draft.show_advanced_tab}
            aria-label="Show Advanced diagnostics tab"
            className={`pk-switch ${draft.show_advanced_tab ? "is-on" : ""}`}
            onClick={() =>
              setDraft((prev) => ({
                ...prev,
                show_advanced_tab: !prev.show_advanced_tab,
              }))
            }
          >
            <span className="pk-switch-thumb" />
          </button>
        </div>
      </section>

      <section className="pk-setting-group pk-about-group" aria-label="About PortKill">
        <div className="pk-setting-title">
          <span>About {appInfo.name}</span>
          <span className="pk-ins-label mono">v{appInfo.version}</span>
        </div>
        <div className="pk-about-meta">
          <span>License: {appInfo.license}</span>
          <span>{appInfo.copyright}</span>
          <span>No warranty. Redistributable under GPL-3.0-only.</span>
        </div>
        <div className="pk-about-actions">
          <button
            type="button"
            className="pk-btn-secondary pk-about-btn"
            onClick={() => onOpenURL(appInfo.source_url)}
          >
            Source &amp; License on GitHub
          </button>
        </div>
      </section>

      {hasChanges && (
        <div className="pk-settings-sticky-bar" role="region" aria-label="Unsaved settings actions">
          <span className="pk-settings-sticky-label">Unsaved changes</span>
          <div className="pk-settings-sticky-actions">
            <button
              type="button"
              className="pk-btn-secondary"
              disabled={isSaving}
              onClick={handleCancel}
            >
              Cancel
            </button>
            <button type="submit" className="pk-btn-primary" disabled={isSaving}>
              {isSaving ? "Saving…" : "Save"}
            </button>
          </div>
        </div>
      )}
    </form>
  );
};
