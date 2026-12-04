// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import React from "react";
import type { ActiveTab } from "../types";
import { BoltIcon, ChevronIcon, GearIcon, PinIcon, RefreshIcon } from "./Icons";

interface HeaderProps {
  activeTab: ActiveTab;
  showAdvancedTab: boolean;
  devCount: number;
  totalCount: number;
  isRefreshing: boolean;
  isPinned: boolean;
  isCollapsed: boolean;
  onSelectTab: (tab: ActiveTab) => void;
  onTogglePin: () => void;
  onToggleCollapse: () => void;
  onStartDrag: () => void;
  onRefresh: () => void;
}

export const Header: React.FC<HeaderProps> = ({
  activeTab,
  showAdvancedTab,
  devCount,
  totalCount,
  isRefreshing,
  isPinned,
  isCollapsed,
  onSelectTab,
  onTogglePin,
  onToggleCollapse,
  onStartDrag,
  onRefresh,
}) => {
  const handleHeaderMouseDown = (e: React.MouseEvent<HTMLElement>) => {
    if (e.button !== 0) return;
    const target = e.target as HTMLElement | null;
    if (target?.closest("button, a, input, select, textarea")) return;
    onStartDrag();
  };

  return (
    <header className="pk-header" onMouseDown={handleHeaderMouseDown}>
      <div className="pk-brand" title="Drag to move window">
        <span className="pk-logo" aria-hidden="true">
          <BoltIcon size={13} />
        </span>
        <span className="pk-brand-name">PortKill</span>
      </div>

      <div className="pk-header-right">
        <nav className="pk-tabs" role="tablist" aria-label="PortKill views">
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "dev"}
            className={`pk-tab ${activeTab === "dev" ? "is-active" : ""}`}
            onClick={() => onSelectTab("dev")}
          >
            <span>Dev Ports</span>
            <span className="pk-tab-count mono">{devCount}</span>
          </button>

          {showAdvancedTab && (
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === "advanced"}
              className={`pk-tab ${activeTab === "advanced" ? "is-active" : ""}`}
              onClick={() => onSelectTab("advanced")}
            >
              <span>Advanced</span>
              <span className="pk-tab-count mono">{totalCount}</span>
            </button>
          )}

          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "settings"}
            aria-label="Settings"
            title="Settings"
            className={`pk-tab pk-tab-icon-only ${
              activeTab === "settings" ? "is-active" : ""
            }`}
            onClick={() => onSelectTab("settings")}
          >
            <GearIcon size={14} />
          </button>
        </nav>

        <button
          type="button"
          className={`pk-icon-btn ${isPinned ? "is-pinned" : ""}`}
          onClick={onTogglePin}
          aria-pressed={isPinned}
          title={isPinned ? "Unpin window" : "Pin window on top"}
          aria-label={isPinned ? "Unpin window" : "Pin window on top"}
        >
          <PinIcon size={14} filled={isPinned} />
        </button>

        <button
          type="button"
          className={`pk-icon-btn ${isCollapsed ? "is-pinned" : ""}`}
          onClick={onToggleCollapse}
          aria-pressed={isCollapsed}
          title={isCollapsed ? "Expand window" : "Collapse to compact bar"}
          aria-label={isCollapsed ? "Expand window" : "Collapse to compact bar"}
        >
          <ChevronIcon size={14} direction={isCollapsed ? "down" : "up"} />
        </button>

        <button
          type="button"
          className={`pk-icon-btn ${isRefreshing ? "is-spinning" : ""}`}
          onClick={onRefresh}
          title="Refresh ports"
          aria-label="Refresh ports"
        >
          <RefreshIcon size={14} />
        </button>
      </div>
    </header>
  );
};
