// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import type {
  ActionResponse,
  AppInfoDTO,
  HiddenPortItem,
  KillResponse,
  PortItem,
  PortListResponse,
  PortTab,
  SettingsDTO,
} from "./types";

export const DEFAULT_APP_INFO: AppInfoDTO = {
  name: "PortKill",
  version: "0.2.1",
  license: "GPL-3.0-only",
  copyright: "Copyright (C) 2026 Maksym (maksym-t-dev)",
  source_url: "https://github.com/maksym-t-dev/port-kill",
};

const MOCK_ITEMS: PortItem[] = [
  {
    key: "TCP:127.0.0.1:3000:18420",
    port: 3000,
    protocol: "TCP",
    family: "IPv4",
    local_addr: "127.0.0.1",
    status: "LISTEN",
    pid: 18420,
    ppid: 9104,
    parent_name: "WindowsTerminal.exe",
    process_name: "node.exe",
    cmdline: "node C:\\Projects\\acme-web\\node_modules\\.bin\\next dev -p 3000",
    exe: "C:\\Program Files\\nodejs\\node.exe",
    cwd: "D:\\Projects\\acme-web",
    cpu_percent: 1.8,
    memory_rss: 214958080,
    memory_formatted: "205 MB",
    uptime_seconds: 2640,
    uptime_formatted: "44m",
    children_count: 2,
    tag: "Next.js",
    category: "web",
    is_favorite: true,
    is_system: false,
    read_only: false,
    local_url: "http://localhost:3000",
  },
  {
    key: "TCP:127.0.0.1:5173:22108",
    port: 5173,
    protocol: "TCP",
    family: "IPv4",
    local_addr: "127.0.0.1",
    status: "LISTEN",
    pid: 22108,
    ppid: 14512,
    parent_name: "Code.exe",
    process_name: "node.exe",
    cmdline: "node ./node_modules/vite/bin/vite.js --port 5173",
    exe: "C:\\Program Files\\nodejs\\node.exe",
    cwd: "D:\\MyProjects\\PortKill\\frontend",
    cpu_percent: 0.6,
    memory_rss: 117440512,
    memory_formatted: "112 MB",
    uptime_seconds: 810,
    uptime_formatted: "13m",
    children_count: 1,
    tag: "Vite",
    category: "web",
    is_favorite: true,
    is_system: false,
    read_only: false,
    local_url: "http://localhost:5173",
  },
  {
    key: "TCP:127.0.0.1:8080:16740",
    port: 8080,
    protocol: "TCP",
    family: "IPv4",
    local_addr: "127.0.0.1",
    status: "LISTEN",
    pid: 16740,
    ppid: 9104,
    parent_name: "WindowsTerminal.exe",
    process_name: "api-server.exe",
    cmdline: "go run ./cmd/server --addr :8080",
    exe: "D:\\Projects\\acme-api\\tmp\\api-server.exe",
    cwd: "D:\\Projects\\acme-api",
    cpu_percent: 0.4,
    memory_rss: 39845888,
    memory_formatted: "38 MB",
    uptime_seconds: 5120,
    uptime_formatted: "1h 25m",
    children_count: 0,
    tag: "Go API",
    category: "runtime",
    is_favorite: true,
    is_system: false,
    read_only: false,
    local_url: "http://localhost:8080",
  },
  {
    key: "TCP:127.0.0.1:5432:7840",
    port: 5432,
    protocol: "TCP",
    family: "IPv4",
    local_addr: "127.0.0.1",
    status: "LISTEN",
    pid: 7840,
    ppid: 4120,
    parent_name: "Docker Desktop.exe",
    process_name: "com.docker.backend.exe",
    cmdline: "com.docker.backend.exe --port-forward 127.0.0.1:5432->5432/tcp",
    exe: "C:\\Program Files\\Docker\\Docker\\resources\\com.docker.backend.exe",
    cwd: "C:\\Program Files\\Docker\\Docker\\resources",
    cpu_percent: 0.2,
    memory_rss: 88080384,
    memory_formatted: "84 MB",
    uptime_seconds: 14500,
    uptime_formatted: "4h 1m",
    children_count: 4,
    tag: "Docker: postgres-dev",
    category: "container",
    is_favorite: true,
    is_system: false,
    read_only: false,
    container_id: "a1b2c3d4e5f6",
    container_name: "postgres-dev",
    container_image: "postgres:16-alpine",
    container_host: true,
  },
  {
    key: "TCP:127.0.0.1:6379:11320",
    port: 6379,
    protocol: "TCP",
    family: "IPv4",
    local_addr: "127.0.0.1",
    status: "LISTEN",
    pid: 11320,
    ppid: 4120,
    parent_name: "com.docker.backend.exe",
    process_name: "com.docker.backend.exe",
    cmdline: "docker-proxy -proto tcp -host-ip 127.0.0.1 -host-port 6379",
    exe: "C:\\Program Files\\Docker\\Docker\\resources\\com.docker.backend.exe",
    cwd: "C:\\Program Files\\Docker\\Docker\\resources",
    cpu_percent: 0.1,
    memory_rss: 27262976,
    memory_formatted: "26 MB",
    uptime_seconds: 14480,
    uptime_formatted: "4h 1m",
    children_count: 0,
    tag: "Redis",
    category: "container",
    is_favorite: true,
    is_system: false,
    read_only: false,
  },
  {
    key: "TCP:0.0.0.0:135:1084",
    port: 135,
    protocol: "TCP",
    family: "IPv4",
    local_addr: "0.0.0.0",
    status: "LISTEN",
    pid: 1084,
    ppid: 724,
    parent_name: "services.exe",
    process_name: "svchost.exe",
    cmdline: "C:\\WINDOWS\\system32\\svchost.exe -k rpcss -p",
    exe: "C:\\Windows\\System32\\svchost.exe",
    cpu_percent: 0.1,
    memory_rss: 18874368,
    memory_formatted: "18 MB",
    uptime_seconds: 86400,
    uptime_formatted: "1d 0h",
    children_count: 0,
    tag: "RPC",
    category: "system",
    is_favorite: false,
    is_system: true,
    system_reason: "Core Windows RPC Endpoint Mapper",
    read_only: true,
  },
  {
    key: "TCP:0.0.0.0:445:4",
    port: 445,
    protocol: "TCP",
    family: "IPv4",
    local_addr: "0.0.0.0",
    status: "LISTEN",
    pid: 4,
    ppid: 0,
    process_name: "System",
    cpu_percent: 0.3,
    memory_rss: 4194304,
    memory_formatted: "4 MB",
    uptime_seconds: 86400,
    uptime_formatted: "1d 0h",
    children_count: 0,
    tag: "SMB Kernel",
    category: "system",
    is_favorite: false,
    is_system: true,
    system_reason: "Windows NT Kernel & System process",
    read_only: true,
  },
  {
    key: "UDP:0.0.0.0:5353:4820",
    port: 5353,
    protocol: "UDP",
    family: "IPv4",
    local_addr: "0.0.0.0",
    status: "NONE",
    pid: 4820,
    ppid: 724,
    parent_name: "services.exe",
    process_name: "dnscache",
    exe: "C:\\Windows\\System32\\svchost.exe",
    cpu_percent: 0.0,
    memory_rss: 12582912,
    memory_formatted: "12 MB",
    uptime_seconds: 86400,
    uptime_formatted: "1d 0h",
    children_count: 0,
    tag: "mDNS",
    category: "system",
    is_favorite: false,
    is_system: true,
    system_reason: "Windows DNS Client service",
    read_only: true,
  },
];

let mockItems = [...MOCK_ITEMS];
let mockSettings: SettingsDTO = {
  hotkey: "Ctrl+Alt+Shift+P",
  theme: "tokyo-night",
  refresh_interval_ms: 1500,
  show_advanced_tab: true,
  autostart: false,
};

export const isWebViewBridge = (): boolean =>
  typeof window !== "undefined" && typeof window.pkListPorts === "function";

function toHiddenPortItem(item: PortItem): HiddenPortItem {
  return {
    port: item.port,
    protocol: item.protocol,
    local_addr: item.local_addr,
    remote_addr: item.remote_addr,
    status: item.status,
    pid: item.pid,
    process_name: item.process_name,
    tag: item.tag,
    is_system: item.is_system,
    system_reason: item.system_reason,
    container_name: item.container_name,
    container_image: item.container_image,
    container_id: item.container_id,
  };
}

export async function listPorts(tab: PortTab): Promise<PortListResponse> {
  if (window.pkListPorts) {
    return window.pkListPorts(tab);
  }
  const devItems = mockItems.filter((item) => !item.is_system && !item.read_only);
  const hiddenItems =
    tab === "dev"
      ? mockItems
          .filter((item) => item.is_system || item.read_only)
          .map(toHiddenPortItem)
      : undefined;
  return {
    items: tab === "dev" ? devItems : mockItems,
    hidden_items: hiddenItems,
    dev_count: devItems.length,
    total_count: mockItems.length,
  };
}

export async function killPort(
  pid: number,
  tree: boolean,
  confirmSensitive = false
): Promise<KillResponse> {
  if (window.pkKillPort) {
    return window.pkKillPort(pid, tree, Boolean(confirmSensitive));
  }
  const target = mockItems.find((item) => item.pid === pid);
  if (!target) {
    return {
      success: false,
      pid,
      killed_count: 0,
      error: `Process ${pid} not found`,
    };
  }
  if (target.is_system || target.read_only) {
    return {
      success: false,
      pid,
      killed_count: 0,
      error: "Protected OS process cannot be terminated",
    };
  }
  if (target.container_host && !confirmSensitive) {
    return {
      success: false,
      pid,
      killed_count: 0,
      error: "Confirmation required to terminate Docker container host process",
    };
  }
  const killedCount = tree ? 1 + target.children_count : 1;
  mockItems = mockItems.filter((item) => item.pid !== pid);
  return {
    success: true,
    pid,
    killed_count: killedCount,
    message: tree
      ? `Stopped ${target.process_name} tree (${killedCount} processes)`
      : `Stopped ${target.process_name} (PID ${pid})`,
  };
}

export async function getSettings(): Promise<SettingsDTO> {
  if (window.pkGetSettings) {
    return window.pkGetSettings();
  }
  return { ...mockSettings };
}

export async function saveSettings(req: SettingsDTO): Promise<SettingsDTO> {
  if (window.pkSaveSettings) {
    return window.pkSaveSettings(req);
  }
  mockSettings = {
    ...req,
    hotkey_error: undefined,
  };
  return { ...mockSettings };
}

export async function getAppInfo(): Promise<AppInfoDTO> {
  if (window.pkGetAppInfo) {
    try {
      const info = await window.pkGetAppInfo();
      if (info && info.version && info.source_url) {
        return info;
      }
    } catch {
      // Fall back to static defaults if bridge call fails
    }
  }
  return { ...DEFAULT_APP_INFO };
}

export async function openTUI(): Promise<boolean> {
  if (window.pkOpenTUI) {
    return window.pkOpenTUI();
  }
  return true;
}

export async function hideWindow(): Promise<void> {
  if (window.pkHideWindow) {
    return window.pkHideWindow();
  }
}

export async function setPinned(pinned: boolean): Promise<boolean> {
  if (window.pkSetPinned) {
    return window.pkSetPinned(pinned);
  }
  return pinned;
}

export async function setCollapsed(collapsed: boolean): Promise<boolean> {
  if (window.pkSetCollapsed) {
    return window.pkSetCollapsed(collapsed);
  }
  return collapsed;
}

export async function startDrag(): Promise<void> {
  if (window.pkStartDrag) {
    return window.pkStartDrag();
  }
}

export async function openURL(url: string): Promise<ActionResponse> {
  if (window.pkOpenURL) {
    return window.pkOpenURL(url);
  }
  if (isWebViewBridge()) {
    return {
      success: false,
      error: "Open URL bridge is unavailable",
    };
  }
  const trimmed = url.trim();
  if (!trimmed) {
    return {
      success: false,
      error: "URL is empty",
    };
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return {
        success: false,
        error: `Unsupported URL scheme: ${parsed.protocol}`,
      };
    }
    window.open(parsed.toString(), "_blank", "noopener,noreferrer");
    return {
      success: true,
      message: `Opened ${parsed.toString()}`,
    };
  } catch {
    return {
      success: false,
      error: "Invalid URL",
    };
  }
}

export async function openFolder(dir: string): Promise<ActionResponse> {
  if (window.pkOpenFolder) {
    return window.pkOpenFolder(dir);
  }
  if (isWebViewBridge()) {
    return {
      success: false,
      error: "Open folder bridge is unavailable",
    };
  }
  const trimmed = dir.trim();
  if (!trimmed) {
    return {
      success: false,
      error: "Folder path is empty",
    };
  }
  return {
    success: true,
    message: `Opened ${trimmed}`,
  };
}
