// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import React from "react";
import type { PortItem, PortTab } from "../types";
import { InfoIcon } from "./Icons";
import { PortRow } from "./PortRow";

interface PortListProps {
  tab: PortTab;
  items: PortItem[];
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

export const PortList: React.FC<PortListProps> = ({
  tab,
  items,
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

      {isLoading && items.length === 0 ? (
        <div className="pk-empty">
          <div className="pk-empty-title">Scanning active ports…</div>
          <div className="pk-empty-sub">Collecting local socket and process metadata.</div>
        </div>
      ) : items.length === 0 ? (
        <div className="pk-empty">
          <div className="pk-empty-title">
            {query.trim() ? "No matching ports" : "No active ports"}
          </div>
          <div className="pk-empty-sub">
            {query.trim()
              ? `No processes matched "${query.trim()}". Press Esc to clear.`
              : tab === "dev"
                ? "No local developer servers are currently listening."
                : "No sockets returned by scanner."}
          </div>
        </div>
      ) : (
        <div className="pk-list">
          {items.map((item) => (
            <PortRow
              key={item.key}
              item={item}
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
