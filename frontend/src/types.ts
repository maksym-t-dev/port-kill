// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

export type PortCategory =
  | "web"
  | "db"
  | "runtime"
  | "container"
  | "system"
  | "other";

export type ThemeName = "tokyo-night" | "catppuccin" | "nord";

export type PortTab = "dev" | "advanced";

export type ActiveTab = PortTab | "settings";

export interface PortItem {
  key: string;
  port: number;
  protocol: string;
  family: string;
  local_addr: string;
  remote_addr?: string;
  status: string;
  pid: number;
  ppid: number;
  parent_name?: string;
  process_name: string;
  cmdline?: string;
  exe?: string;
  cwd?: string;
  cpu_percent: number;
  memory_rss: number;
  memory_formatted: string;
  uptime_seconds: number;
  uptime_formatted: string;
  children_count: number;
  tag?: string;
  category: PortCategory;
  is_favorite: boolean;
  is_system: boolean;
  system_reason?: string;
  read_only: boolean;
  container_id?: string;
  container_name?: string;
  container_image?: string;
  container_host?: boolean;
  local_url?: string;
}

export interface HiddenPortItem {
  port: number;
  protocol: string;
  local_addr: string;
  remote_addr?: string;
  status: string;
  pid: number;
  process_name: string;
  tag?: string;
  is_system: boolean;
  system_reason?: string;
  container_name?: string;
  container_image?: string;
  container_id?: string;
}

export interface PortListResponse {
  items: PortItem[];
  hidden_items?: HiddenPortItem[];
  dev_count: number;
  total_count: number;
  error?: string;
}

export interface KillResponse {
  success: boolean;
  pid: number;
  killed_count: number;
  message?: string;
  error?: string;
}

export interface ActionResponse {
  success: boolean;
  message?: string;
  error?: string;
}

export interface SettingsDTO {
  hotkey: string;
  theme: ThemeName;
  refresh_interval_ms: number;
  show_advanced_tab: boolean;
  autostart: boolean;
  hotkey_error?: string;
}

export interface AppInfoDTO {
  name: string;
  version: string;
  license: string;
  copyright: string;
  source_url: string;
}

export interface ToastState {
  id: number;
  kind: "success" | "error" | "info";
  message: string;
}

declare global {
  interface Window {
    pkListPorts?: (tab: PortTab) => Promise<PortListResponse>;
    pkKillPort?: (
      pid: number,
      tree: boolean,
      confirmSensitive?: boolean
    ) => Promise<KillResponse>;
    pkGetSettings?: () => Promise<SettingsDTO>;
    pkSaveSettings?: (req: SettingsDTO) => Promise<SettingsDTO>;
    pkGetAppInfo?: () => Promise<AppInfoDTO>;
    pkOpenTUI?: () => Promise<boolean>;
    pkHideWindow?: () => Promise<void>;
    pkSetPinned?: (pinned: boolean) => Promise<boolean>;
    pkSetCollapsed?: (collapsed: boolean) => Promise<boolean>;
    pkStartDrag?: () => Promise<void>;
    pkOpenURL?: (url: string) => Promise<ActionResponse>;
    pkOpenFolder?: (dir: string) => Promise<ActionResponse>;
  }
}
