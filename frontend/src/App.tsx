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
  setCollapsed,
  setPinned,
  startDrag,
} from "./api";
import { Footer } from "./components/Footer";
import { Header } from "./components/Header";
import { PortList } from "./components/PortList";
import { SearchBar } from "./components/SearchBar";
import { SettingsView } from "./components/SettingsView";
import type {
  ActiveTab,
  AppInfoDTO,
  HiddenPortItem,
  PortItem,
  PortTab,
  SettingsDTO,
  ThemeName,
  ToastState,
} from "./types";
import { filterAndRankItems, parseSearchPort } from "./utils/search";

const DEFAULT_SETTINGS: SettingsDTO = {
  hotkey: "Ctrl+Alt+Shift+P",
  theme: "tokyo-night",
  refresh_interval_ms: 1500,
  show_advanced_tab: true,
  autostart: false,
};

export const App: React.FC = () => {
  const [activeTab, setActiveTab] = useState<ActiveTab>("dev");
  const [items, setItems] = useState<PortItem[]>([]);
  const [hiddenItems, setHiddenItems] = useState<HiddenPortItem[]>([]);
  const [devCount, setDevCount] = useState(0);
  const [totalCount, setTotalCount] = useState(0);
  const [listError, setListError] = useState<string | undefined>(undefined);
  const [isLoading, setIsLoading] = useState(true);
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [killingPids, setKillingPids] = useState<Set<number>>(() => new Set());
  const [expandedKey, setExpandedKey] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [settings, setSettings] = useState<SettingsDTO>(DEFAULT_SETTINGS);
  const [revealAdvancedTab, setRevealAdvancedTab] = useState(false);
  const [appInfo, setAppInfo] = useState<AppInfoDTO>(DEFAULT_APP_INFO);
  const [previewTheme, setPreviewTheme] = useState<ThemeName | null>(null);
  const [isSavingSettings, setIsSavingSettings] = useState(false);
  const [isPinned, setIsPinned] = useState(false);
  const [isCollapsed, setIsCollapsed] = useState(false);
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
        setHiddenItems(res.hidden_items ?? []);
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
    let cancelled = false;
    let timerId: number | null = null;
    const intervalMs = Math.min(
      60000,
      Math.max(500, settings.refresh_interval_ms || 1500)
    );

    const poll = async () => {
      try {
        await fetchPorts(activeTab);
      } finally {
        if (!cancelled) {
          timerId = window.setTimeout(() => {
            void poll();
          }, intervalMs);
        }
      }
    };

    void poll();

    return () => {
      cancelled = true;
      if (timerId !== null) {
        window.clearTimeout(timerId);
        timerId = null;
      }
    };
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
      if (e.ctrlKey || e.metaKey) {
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

  const effectiveShowAdvancedTab =
    settings.show_advanced_tab || revealAdvancedTab;

  // If advanced tab gets disabled while viewing it, switch back to dev
  useEffect(() => {
    if (!effectiveShowAdvancedTab && activeTab === "advanced") {
      setActiveTab("dev");
    }
  }, [effectiveShowAdvancedTab, activeTab]);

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
        if (!isPinned) {
          e.preventDefault();
          void hideWindow();
        }
      }
    };

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [activeTab, query, isPinned]);

  const rankedItems = useMemo(
    () => filterAndRankItems(items, query),
    [items, query]
  );

  const hiddenMatches = useMemo<HiddenPortItem[]>(() => {
    if (activeTab !== "dev" || query.trim() === "" || hiddenItems.length === 0) {
      return [];
    }
    const isPortQuery = parseSearchPort(query) !== null;
    const hasExactVisiblePort = rankedItems.some(
      ({ match }) => match.field === "port_exact"
    );
    if (rankedItems.length > 0 && (!isPortQuery || hasExactVisiblePort)) {
      return [];
    }
    const matched = filterAndRankItems(hiddenItems, query).filter(
      ({ match }) => match.field !== ""
    );
    const filtered =
      rankedItems.length > 0
        ? matched.filter(({ match }) => match.field === "port_exact")
        : matched;
    return filtered.map(({ item }) => item);
  }, [activeTab, hiddenItems, query, rankedItems]);

  const handleSelectTab = (tab: ActiveTab) => {
    if (tab !== "settings") {
      setPreviewTheme(null);
    }
    setExpandedKey(null);
    setActiveTab(tab);
    if (isCollapsed) {
      setIsCollapsed(false);
      void setCollapsed(false);
    }
  };

  const handleSwitchToAdvanced = useCallback(() => {
    if (!settings.show_advanced_tab) {
      setRevealAdvancedTab(true);
    }
    setPreviewTheme(null);
    setExpandedKey(null);
    setActiveTab("advanced");
  }, [settings.show_advanced_tab]);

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
      if (!updated.show_advanced_tab) {
        setRevealAdvancedTab(false);
      }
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

  const handleTogglePin = async () => {
    const next = !isPinned;
    try {
      const applied = await setPinned(next);
      setIsPinned(applied);
      showToast("info", applied ? "Pinned on top of all windows" : "Unpinned window");
    } catch {
      showToast("error", "Could not update pin state");
    }
  };

  const handleToggleCollapse = async () => {
    const next = !isCollapsed;
    try {
      const applied = await setCollapsed(next);
      setIsCollapsed(applied);
    } catch {
      showToast("error", "Could not resize window");
    }
  };

  return (
    <div className={`pk-shell ${isCollapsed ? "is-collapsed" : ""}`}>
      <Header
        activeTab={activeTab}
        showAdvancedTab={effectiveShowAdvancedTab}
        devCount={devCount}
        totalCount={totalCount}
        isRefreshing={isRefreshing}
        isPinned={isPinned}
        isCollapsed={isCollapsed}
        onSelectTab={handleSelectTab}
        onTogglePin={() => void handleTogglePin()}
        onToggleCollapse={() => void handleToggleCollapse()}
        onStartDrag={() => void startDrag()}
        onRefresh={() => {
          if (activeTab === "settings") {
            void fetchPorts("dev", true);
          } else {
            void fetchPorts(activeTab, true);
          }
        }}
      />

      {!isCollapsed && activeTab !== "settings" && (
        <SearchBar
          inputRef={searchInputRef}
          value={query}
          onChange={setQuery}
          placeholder={
            activeTab === "dev"
              ? "Search port (:3000), name, pid:, cmd:…"
              : "Search all sockets (:445, pid:, addr:)…"
          }
        />
      )}

      {!isCollapsed && (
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
              rankedItems={rankedItems}
              hiddenMatches={hiddenMatches}
              onSwitchToAdvanced={handleSwitchToAdvanced}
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
      )}

      {!isCollapsed && (
        <Footer
          toast={toast}
          hotkey={settings.hotkey}
          onOpenTUI={() => void handleOpenTUI()}
        />
      )}
    </div>
  );
};
