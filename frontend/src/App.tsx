// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  DEFAULT_APP_INFO,
  getAppInfo,
  getSettings,
  hideWindow,
  isWebViewBridge,
  killPort,
  listPorts,
  openFolder,
  openTUI,
  openURL,
  saveSettings,
} from "./api";
import { Footer } from "./components/Footer";
import { Header } from "./components/Header";
import { PortList } from "./components/PortList";
import { SearchBar } from "./components/SearchBar";
import { SettingsView } from "./components/SettingsView";
import type {
  ActiveTab,
  AppInfoDTO,
  PortItem,
  PortTab,
  SettingsDTO,
  ThemeName,
  ToastState,
} from "./types";

const DEFAULT_SETTINGS: SettingsDTO = {
  hotkey: "Ctrl+Alt+Shift+P",
  theme: "tokyo-night",
  refresh_interval_ms: 1500,
  show_advanced_tab: true,
  autostart: false,
};

function matchesSearch(item: PortItem, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  const portQ = q.startsWith(":") ? q.slice(1) : q;
  return (
    String(item.port).includes(portQ) ||
    String(item.pid).includes(q) ||
    item.process_name.toLowerCase().includes(q) ||
    (item.tag ? item.tag.toLowerCase().includes(q) : false) ||
    (item.cmdline ? item.cmdline.toLowerCase().includes(q) : false) ||
    (item.container_name
      ? item.container_name.toLowerCase().includes(q)
      : false) ||
    (item.container_image
      ? item.container_image.toLowerCase().includes(q)
      : false) ||
    (item.container_id ? item.container_id.toLowerCase().includes(q) : false) ||
    item.local_addr.toLowerCase().includes(q)
  );
}

export const App: React.FC = () => {
  const [activeTab, setActiveTab] = useState<ActiveTab>("dev");
  const [items, setItems] = useState<PortItem[]>([]);
  const [devCount, setDevCount] = useState(0);
  const [totalCount, setTotalCount] = useState(0);
  const [listError, setListError] = useState<string | undefined>(undefined);
  const [isLoading, setIsLoading] = useState(true);
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [killingPids, setKillingPids] = useState<Set<number>>(() => new Set());
  const [expandedKey, setExpandedKey] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [settings, setSettings] = useState<SettingsDTO>(DEFAULT_SETTINGS);
  const [appInfo, setAppInfo] = useState<AppInfoDTO>(DEFAULT_APP_INFO);
  const [previewTheme, setPreviewTheme] = useState<ThemeName | null>(null);
  const [isSavingSettings, setIsSavingSettings] = useState(false);
  const [toast, setToast] = useState<ToastState | null>(null);
  const [isWindowVisible, setIsWindowVisible] = useState<boolean>(
    () => !isWebViewBridge()
  );

  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const toastTimerRef = useRef<number | null>(null);
  const activeTabRef = useRef<ActiveTab>(activeTab);
  activeTabRef.current = activeTab;
  useEffect(() => {
    activeTabRef.current = activeTab;
  }, [activeTab]);
  const isWindowVisibleRef = useRef<boolean>(isWindowVisible);
  isWindowVisibleRef.current = isWindowVisible;
  const requestIdRef = useRef(0);
  const hasLoadedRef = useRef(false);

  const activeTheme = previewTheme ?? settings.theme;

  useEffect(() => {
    document.documentElement.setAttribute("data-theme", activeTheme);
  }, [activeTheme]);

  useEffect(() => {
    return () => {
      if (toastTimerRef.current !== null) {
        window.clearTimeout(toastTimerRef.current);
        toastTimerRef.current = null;
      }
    };
  }, []);

  const showToast = useCallback(
    (kind: ToastState["kind"], message: string) => {
      if (toastTimerRef.current !== null) {
        window.clearTimeout(toastTimerRef.current);
      }
      setToast({ id: Date.now(), kind, message });
      toastTimerRef.current = window.setTimeout(() => {
        toastTimerRef.current = null;
        setToast(null);
      }, 3200);
    },
    []
  );

  const fetchPorts = useCallback(
    async (tab: PortTab, manual = false) => {
      const reqId = ++requestIdRef.current;
      if (manual) {
        setIsRefreshing(true);
      }
      if (!hasLoadedRef.current) {
        setIsLoading(true);
      }
      try {
        const res = await listPorts(tab);
        if (reqId !== requestIdRef.current) {
          return;
        }
        hasLoadedRef.current = true;
        setItems(res.items ?? []);
        setDevCount(res.dev_count ?? 0);
        setTotalCount(res.total_count ?? 0);
        setListError(res.error);
      } catch (err) {
        if (reqId !== requestIdRef.current) {
          return;
        }
        const msg = err instanceof Error ? err.message : "Failed to scan ports";
        setListError(msg);
      } finally {
        if (reqId === requestIdRef.current) {
          setIsLoading(false);
          setIsRefreshing(false);
        }
      }
    },
    []
  );

  useEffect(() => {
    const refreshSettings = () => {
      getSettings()
        .then((dto) => {
          setSettings(dto);
          setPreviewTheme(null);
        })
        .catch(() => {
          setPreviewTheme(null);
        });
    };
    refreshSettings();
    getAppInfo()
      .then((info) => {
        setAppInfo(info);
      })
      .catch(() => {
        // Keep static defaults if app info fetch fails
      });

    const onShown = () => {
      refreshSettings();
      if (isWindowVisibleRef.current) {
        const currentTab = activeTabRef.current;
        if (currentTab !== "settings") {
          void fetchPorts(currentTab, true);
        }
      } else {
        isWindowVisibleRef.current = true;
        setIsWindowVisible(true);
      }
    };
    const onHidden = () => {
      isWindowVisibleRef.current = false;
      setIsWindowVisible(false);
    };

    window.addEventListener("portkill:shown", onShown);
    window.addEventListener("portkill:hidden", onHidden);
    return () => {
      window.removeEventListener("portkill:shown", onShown);
      window.removeEventListener("portkill:hidden", onHidden);
    };
  }, [fetchPorts]);

  useEffect(() => {
    if (activeTab === "settings" || !isWindowVisible) return;
    void fetchPorts(activeTab);

    const intervalMs = Math.max(500, settings.refresh_interval_ms || 1500);
    const id = window.setInterval(() => {
      void fetchPorts(activeTab);
    }, intervalMs);

    return () => window.clearInterval(id);
  }, [activeTab, isWindowVisible, settings.refresh_interval_ms, fetchPorts]);

  // Block default browser interactions inside WebView2 without affecting text inputs
  useEffect(() => {
    if (!isWebViewBridge()) return;

    const onContextMenu = (e: MouseEvent) => {
      e.preventDefault();
    };

    const onBrowserKeyDown = (e: KeyboardEvent) => {
      if (e.key === "F5") {
        e.preventDefault();
        return;
      }

      if ((e.ctrlKey || e.metaKey) && !e.altKey) {
        const key = e.key.toLowerCase();
        if (
          key === "r" ||
          e.code === "KeyR" ||
          key === "p" ||
          e.code === "KeyP" ||
          key === "+" ||
          key === "=" ||
          key === "-" ||
          key === "_" ||
          key === "0" ||
          e.code === "Equal" ||
          e.code === "Minus" ||
          e.code === "Digit0" ||
          e.code === "NumpadAdd" ||
          e.code === "NumpadSubtract" ||
          e.code === "Numpad0"
        ) {
          e.preventDefault();
        }
      }
    };

    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey) {
        e.preventDefault();
      }
    };

    window.addEventListener("contextmenu", onContextMenu);
    window.addEventListener("keydown", onBrowserKeyDown);
    window.addEventListener("wheel", onWheel, { passive: false });
    return () => {
      window.removeEventListener("contextmenu", onContextMenu);
      window.removeEventListener("keydown", onBrowserKeyDown);
      window.removeEventListener("wheel", onWheel);
    };
  }, []);

  // Prevent drag-and-drop file navigation in WebView2
  useEffect(() => {
    const preventDragNav = (e: DragEvent) => {
      e.preventDefault();
    };

    window.addEventListener("dragover", preventDragNav);
    window.addEventListener("drop", preventDragNav);
    return () => {
      window.removeEventListener("dragover", preventDragNav);
      window.removeEventListener("drop", preventDragNav);
    };
  }, []);

  // If advanced tab gets disabled while viewing it, switch back to dev
  useEffect(() => {
    if (!settings.show_advanced_tab && activeTab === "advanced") {
      setActiveTab("dev");
    }
  }, [settings.show_advanced_tab, activeTab]);

  // Global keyboard shortcuts: '/' focuses search, 'Esc' clears search or hides popover
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      const isInput =
        target?.tagName === "INPUT" ||
        target?.tagName === "TEXTAREA" ||
        target?.tagName === "SELECT";

      if (e.key === "/" && !isInput && activeTab !== "settings") {
        e.preventDefault();
        searchInputRef.current?.focus();
        return;
      }

      if (e.key === "Escape") {
        if (activeTab !== "settings" && query.trim() !== "") {
          e.preventDefault();
          setQuery("");
          searchInputRef.current?.blur();
          return;
        }
        e.preventDefault();
        void hideWindow();
      }
    };

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [activeTab, query]);

  const filteredItems = useMemo(
    () => items.filter((item) => matchesSearch(item, query)),
    [items, query]
  );

  const handleSelectTab = (tab: ActiveTab) => {
    if (tab !== "settings") {
      setPreviewTheme(null);
    }
    setExpandedKey(null);
    setActiveTab(tab);
  };

  const handleKill = async (item: PortItem, tree: boolean) => {
    if (item.is_system || item.read_only) {
      showToast("error", "Protected OS processes cannot be terminated");
      return;
    }

    setKillingPids((prev) => {
      const next = new Set(prev);
      next.add(item.pid);
      return next;
    });
    try {
      const res = await killPort(item.pid, tree, Boolean(item.container_host));
      if (res.success) {
        const fallbackMsg = tree
          ? `Stopped ${item.process_name} tree (${res.killed_count})`
          : `Stopped ${item.process_name} (:${item.port})`;
        showToast("success", res.message || fallbackMsg);
        setExpandedKey((prev) => (prev === item.key ? null : prev));
        const currentTab = activeTabRef.current;
        if (currentTab !== "settings") {
          await fetchPorts(currentTab);
        }
      } else {
        showToast("error", res.error || "Failed to terminate process");
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Kill request failed";
      showToast("error", msg);
    } finally {
      setKillingPids((prev) => {
        if (!prev.has(item.pid)) return prev;
        const next = new Set(prev);
        next.delete(item.pid);
        return next;
      });
    }
  };

  const handleSaveSettings = async (draft: SettingsDTO) => {
    setIsSavingSettings(true);
    try {
      const updated = await saveSettings(draft);
      setSettings(updated);
      setPreviewTheme(null);
      if (updated.hotkey_error) {
        showToast("error", `Saved, but hotkey failed: ${updated.hotkey_error}`);
      } else {
        showToast("success", "Settings saved");
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to save settings";
      showToast("error", msg);
    } finally {
      setIsSavingSettings(false);
    }
  };

  const handleOpenTUI = async () => {
    try {
      const ok = await openTUI();
      if (!ok) {
        showToast("error", "Could not launch PortKill TUI");
      } else {
        showToast("info", "Opening PortKill TUI…");
      }
    } catch {
      showToast("error", "Could not launch PortKill TUI");
    }
  };

  const handleOpenURL = async (url: string) => {
    try {
      const res = await openURL(url);
      if (res.success) {
        showToast("info", res.message || `Opening ${url}`);
      } else {
        showToast("error", res.error || "Could not open URL");
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Could not open URL";
      showToast("error", msg);
    }
  };

  const handleOpenFolder = async (dir: string) => {
    try {
      const res = await openFolder(dir);
      if (res.success) {
        showToast("info", res.message || "Opened working directory");
      } else {
        showToast("error", res.error || "Could not open folder");
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Could not open folder";
      showToast("error", msg);
    }
  };

  return (
    <div className="pk-shell">
      <Header
        activeTab={activeTab}
        showAdvancedTab={settings.show_advanced_tab}
        devCount={devCount}
        totalCount={totalCount}
        isRefreshing={isRefreshing}
        onSelectTab={handleSelectTab}
        onRefresh={() => {
          if (activeTab === "settings") {
            void fetchPorts("dev", true);
          } else {
            void fetchPorts(activeTab, true);
          }
        }}
      />

      {activeTab !== "settings" && (
        <SearchBar
          inputRef={searchInputRef}
          value={query}
          onChange={setQuery}
          placeholder={
            activeTab === "dev"
              ? "Filter by :port, process, container, tag…"
              : "Filter all sockets by port, PID, process…"
          }
        />
      )}

      <main className="pk-main">
        {activeTab === "settings" ? (
          <SettingsView
            settings={settings}
            appInfo={appInfo}
            isSaving={isSavingSettings}
            onPreviewTheme={(theme) => setPreviewTheme(theme)}
            onSave={handleSaveSettings}
            onOpenURL={(url) => void handleOpenURL(url)}
          />
        ) : (
          <PortList
            tab={activeTab}
            items={filteredItems}
            query={query}
            isLoading={isLoading}
            error={listError}
            expandedKey={expandedKey}
            killingPids={killingPids}
            onToggleExpand={(key) =>
              setExpandedKey((prev) => (prev === key ? null : key))
            }
            onKill={handleKill}
            onOpenURL={handleOpenURL}
            onOpenFolder={handleOpenFolder}
            onCopyError={(msg) => showToast("error", msg)}
          />
        )}
      </main>

      <Footer
        toast={toast}
        hotkey={settings.hotkey}
        onOpenTUI={() => void handleOpenTUI()}
      />
    </div>
  );
};
