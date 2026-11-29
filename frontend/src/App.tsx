import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  getSettings,
  hideWindow,
  killPort,
  listPorts,
  openTUI,
  saveSettings,
} from "./api";
import { Footer } from "./components/Footer";
import { Header } from "./components/Header";
import { PortList } from "./components/PortList";
import { SearchBar } from "./components/SearchBar";
import { SettingsView } from "./components/SettingsView";
import type {
  ActiveTab,
  PortItem,
  PortTab,
  SettingsDTO,
  ThemeName,
  ToastState,
} from "./types";

const DEFAULT_SETTINGS: SettingsDTO = {
  hotkey: "Ctrl+Shift+P",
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
  const [killingPid, setKillingPid] = useState<number | null>(null);
  const [expandedKey, setExpandedKey] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [settings, setSettings] = useState<SettingsDTO>(DEFAULT_SETTINGS);
  const [previewTheme, setPreviewTheme] = useState<ThemeName | null>(null);
  const [isSavingSettings, setIsSavingSettings] = useState(false);
  const [toast, setToast] = useState<ToastState | null>(null);
  const [isWindowVisible, setIsWindowVisible] = useState(true);

  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const toastTimerRef = useRef<number | null>(null);
  const activeTabRef = useRef<ActiveTab>(activeTab);
  activeTabRef.current = activeTab;

  const activeTheme = previewTheme ?? settings.theme;

  useEffect(() => {
    document.documentElement.setAttribute("data-theme", activeTheme);
  }, [activeTheme]);

  const showToast = useCallback(
    (kind: ToastState["kind"], message: string) => {
      if (toastTimerRef.current) {
        window.clearTimeout(toastTimerRef.current);
      }
      setToast({ id: Date.now(), kind, message });
      toastTimerRef.current = window.setTimeout(() => {
        setToast(null);
      }, 3200);
    },
    []
  );

  const fetchPorts = useCallback(
    async (tab: PortTab, manual = false) => {
      if (manual) {
        setIsRefreshing(true);
      }
      try {
        const res = await listPorts(tab);
        setItems(res.items ?? []);
        setDevCount(res.dev_count ?? 0);
        setTotalCount(res.total_count ?? 0);
        setListError(res.error);
      } catch (err) {
        const msg = err instanceof Error ? err.message : "Failed to scan ports";
        setListError(msg);
      } finally {
        setIsLoading(false);
        setIsRefreshing(false);
      }
    },
    []
  );

  useEffect(() => {
    const refreshSettings = () => {
      getSettings()
        .then((dto) => {
          setSettings(dto);
        })
        .catch(() => {
          // Keep defaults if settings fetch fails
        });
    };
    refreshSettings();

    const onShown = () => {
      setIsWindowVisible(true);
      refreshSettings();
      const currentTab = activeTabRef.current;
      if (currentTab !== "settings") {
        void fetchPorts(currentTab, true);
      }
    };
    const onHidden = () => {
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
    setIsLoading(true);
    void fetchPorts(activeTab);

    const intervalMs = Math.max(500, settings.refresh_interval_ms || 1500);
    const id = window.setInterval(() => {
      void fetchPorts(activeTab);
    }, intervalMs);

    return () => window.clearInterval(id);
  }, [activeTab, isWindowVisible, settings.refresh_interval_ms, fetchPorts]);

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

    setKillingPid(item.pid);
    try {
      const res = await killPort(item.pid, tree);
      if (res.success) {
        const fallbackMsg = tree
          ? `Stopped ${item.process_name} tree (${res.killed_count})`
          : `Stopped ${item.process_name} (:${item.port})`;
        showToast("success", res.message || fallbackMsg);
        if (expandedKey === item.key) {
          setExpandedKey(null);
        }
        if (activeTab !== "settings") {
          await fetchPorts(activeTab);
        }
      } else {
        showToast("error", res.error || "Failed to terminate process");
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Kill request failed";
      showToast("error", msg);
    } finally {
      setKillingPid(null);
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
              ? "Filter by :port, process, tag, PID…"
              : "Filter all sockets by port, PID, process…"
          }
        />
      )}

      <main className="pk-main">
        {activeTab === "settings" ? (
          <SettingsView
            settings={settings}
            isSaving={isSavingSettings}
            onPreviewTheme={(theme) => setPreviewTheme(theme)}
            onSave={handleSaveSettings}
          />
        ) : (
          <PortList
            tab={activeTab}
            items={filteredItems}
            query={query}
            isLoading={isLoading}
            error={listError}
            expandedKey={expandedKey}
            killingPid={killingPid}
            onToggleExpand={(key) =>
              setExpandedKey((prev) => (prev === key ? null : key))
            }
            onKill={handleKill}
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
