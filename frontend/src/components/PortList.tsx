// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import React from "react";
import type { HiddenPortItem, PortItem, PortTab } from "../types";
import type { SearchMatchResult } from "../utils/search";
import { InfoIcon } from "./Icons";
import { PortRow } from "./PortRow";

interface PortListProps {
  tab: PortTab;
  rankedItems: Array<{ item: PortItem; match: SearchMatchResult }>;
  hiddenMatches: HiddenPortItem[];
  onSwitchToAdvanced: () => void;
  query: string;
  isLoading: boolean;
  error?: string;
  expandedKey: string | null;
  killingPids: Set<number>;
  onToggleExpand: (key: string) => void;
  onKill: (item: PortItem, tree: boolean) => void;
  onOpenURL: (url: string) => Promise<void>;
  onOpenFolder: (dir: string) => Promise<void>;
  onCopyError: (msg: string) => void;
}

function formatHiddenReason(item: HiddenPortItem): string {
  if (item.is_system) {
    return item.system_reason || "Protected OS";
  }
  const status = (item.status || "").trim();
  if (!status || status === "NONE") {
    return "non-listening";
  }
  if (status !== "LISTEN") {
    return status;
  }
  return "filtered from Dev";
}

function formatHiddenSummary(hiddenMatches: HiddenPortItem[]): string {
  const first = hiddenMatches[0];
  const proc = first.process_name || "unknown";
  const reason = formatHiddenReason(first);
  if (hiddenMatches.length === 1) {
    return `Port :${first.port} (${proc} · ${reason}) is hidden in Dev.`;
  }
  return `${hiddenMatches.length} hidden matches in Advanced (e.g. :${first.port} · ${proc}, ${reason}).`;
}

export const PortList: React.FC<PortListProps> = ({
  tab,
  rankedItems,
  hiddenMatches,
  onSwitchToAdvanced,
  query,
  isLoading,
  error,
  expandedKey,
  killingPids,
  onToggleExpand,
  onKill,
  onOpenURL,
  onOpenFolder,
  onCopyError,
}) => {
  const hasQuery = query.trim() !== "";
  const showHiddenBanner =
    tab === "dev" && hasQuery && hiddenMatches.length > 0;

  return (
    <div>
      {tab === "advanced" && (
        <div className="pk-banner pk-banner-info">
          <span className="pk-banner-icon">
            <InfoIcon size={14} />
          </span>
          <span>
            Diagnostics view shows all active sockets. Protected OS services are
            read-only and cannot be terminated from PortKill.
          </span>
        </div>
      )}

      {error && (
        <div className="pk-banner pk-banner-error" role="alert">
          <span className="pk-banner-icon">
            <InfoIcon size={14} />
          </span>
          <span>{error}</span>
        </div>
      )}

      {showHiddenBanner && (
        <div className="pk-banner pk-banner-info" role="status">
          <span className="pk-banner-icon">
            <InfoIcon size={14} />
          </span>
          <div className="pk-banner-body">
            <span>{formatHiddenSummary(hiddenMatches)}</span>
            <button
              type="button"
              className="pk-banner-btn"
              onClick={onSwitchToAdvanced}
            >
              Switch to Advanced
            </button>
          </div>
        </div>
      )}

      {isLoading && rankedItems.length === 0 ? (
        <div className="pk-empty">
          <div className="pk-empty-title">Scanning active ports…</div>
          <div className="pk-empty-sub">Collecting local socket and process metadata.</div>
        </div>
      ) : rankedItems.length === 0 ? (
        <div className="pk-empty">
          <div className="pk-empty-title">
            {showHiddenBanner
              ? "No matching Dev ports"
              : hasQuery
                ? "No matching ports"
                : "No active ports"}
          </div>
          <div className="pk-empty-sub">
            {showHiddenBanner
              ? "Switch to Advanced above to inspect hidden matches, or press Esc to clear."
              : hasQuery
                ? `No processes matched "${query.trim()}". Press Esc to clear.`
                : tab === "dev"
                  ? "No local developer servers are currently listening."
                  : "No sockets returned by scanner."}
          </div>
        </div>
      ) : (
        <div className="pk-list">
          {rankedItems.map(({ item, match }) => (
            <PortRow
              key={item.key}
              item={item}
              matchField={hasQuery ? match.field : ""}
              isExpanded={expandedKey === item.key}
              isKilling={killingPids.has(item.pid)}
              onToggleExpand={onToggleExpand}
              onKill={onKill}
              onOpenURL={onOpenURL}
              onOpenFolder={onOpenFolder}
              onCopyError={onCopyError}
            />
          ))}
        </div>
      )}
    </div>
  );
};
