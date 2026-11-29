import React, { useState } from "react";
import type { PortItem } from "../types";
import { CheckIcon, CopyIcon, LockIcon } from "./Icons";

interface PortRowProps {
  item: PortItem;
  isExpanded: boolean;
  isKilling: boolean;
  onToggleExpand: (key: string) => void;
  onKill: (item: PortItem, tree: boolean) => void;
}

export const PortRow: React.FC<PortRowProps> = ({
  item,
  isExpanded,
  isKilling,
  onToggleExpand,
  onKill,
}) => {
  const [copiedPid, setCopiedPid] = useState(false);
  const isProtected = item.read_only || item.is_system;

  const handleCopyPid = async (e: React.MouseEvent) => {
    e.stopPropagation();
    const pidText = String(item.pid);
    try {
      await navigator.clipboard.writeText(pidText);
      setCopiedPid(true);
      window.setTimeout(() => setCopiedPid(false), 1400);
    } catch {
      // Fallback for restricted clipboard contexts
      const textarea = document.createElement("textarea");
      textarea.value = pidText;
      textarea.style.position = "fixed";
      textarea.style.opacity = "0";
      document.body.appendChild(textarea);
      textarea.select();
      document.execCommand("copy");
      document.body.removeChild(textarea);
      setCopiedPid(true);
      window.setTimeout(() => setCopiedPid(false), 1400);
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      onToggleExpand(item.key);
    }
  };

  const parentDisplay = item.parent_name
    ? `${item.parent_name} (${item.ppid})`
    : `PID ${item.ppid}`;

  const addressDisplay = item.remote_addr
    ? `${item.local_addr}:${item.port} → ${item.remote_addr}`
    : `${item.local_addr}:${item.port} (${item.family || item.protocol})`;

  return (
    <article
      className={`pk-card ${isExpanded ? "is-expanded" : ""} ${
        isProtected ? "is-system" : ""
      }`}
    >
      <div
        className="pk-row"
        role="button"
        tabIndex={0}
        aria-expanded={isExpanded}
        onClick={() => onToggleExpand(item.key)}
        onKeyDown={handleKeyDown}
      >
        <div className="pk-row-left">
          <div className="pk-row-top">
            <span className="pk-port-badge mono">
              {item.is_favorite && (
                <span className="pk-star" title="Favorite dev port">
                  ★
                </span>
              )}
              :{item.port}
            </span>

            {item.protocol && item.protocol !== "TCP" && (
              <span className="pk-proto mono">{item.protocol}</span>
            )}

            {item.tag && (
              <span
                className={`pk-tag pk-tag-${item.category || "other"}`}
                title={item.tag}
              >
                {item.tag}
              </span>
            )}
          </div>

          <div className="pk-row-sub">
            <span className="pk-proc-name" title={item.process_name}>
              {item.process_name}
            </span>
            <span className="pk-dot">·</span>
            <span className="pk-metrics mono">
              <span>{item.memory_formatted}</span>
              <span className="pk-dot">·</span>
              <span>{item.cpu_percent.toFixed(1)}%</span>
            </span>
          </div>
        </div>

        <div className="pk-row-actions">
          {isProtected ? (
            <span
              className="pk-lock-badge"
              title={item.system_reason || "Protected OS process (read-only)"}
            >
              <LockIcon size={11} />
              <span>Protected OS</span>
            </span>
          ) : (
            <>
              <button
                type="button"
                className="pk-btn-tree"
                disabled={isKilling}
                title={
                  item.children_count > 0
                    ? `Kill process tree (${item.children_count + 1} processes)`
                    : "Kill process tree"
                }
                onClick={(e) => {
                  e.stopPropagation();
                  onKill(item, true);
                }}
              >
                Tree{item.children_count > 0 ? `·${item.children_count}` : ""}
              </button>
              <button
                type="button"
                className="pk-btn-kill"
                disabled={isKilling}
                title={`Terminate ${item.process_name} (PID ${item.pid})`}
                onClick={(e) => {
                  e.stopPropagation();
                  onKill(item, false);
                }}
              >
                {isKilling ? "…" : "Kill"}
              </button>
            </>
          )}
        </div>
      </div>

      <div className="pk-inspector-wrap">
        <div className="pk-inspector-inner">
          <div className="pk-inspector" onClick={(e) => e.stopPropagation()}>
            <div className="pk-inspector-grid">
              <span className="pk-ins-label">Address</span>
              <span className="pk-ins-val mono">{addressDisplay}</span>

              <span className="pk-ins-label">Parent</span>
              <span className="pk-ins-val mono">{parentDisplay}</span>

              <span className="pk-ins-label">Children</span>
              <span className="pk-ins-val mono">
                {item.children_count} · Uptime {item.uptime_formatted || "—"}
              </span>

              {item.cwd && (
                <>
                  <span className="pk-ins-label">CWD</span>
                  <span className="pk-ins-val mono">{item.cwd}</span>
                </>
              )}

              {item.exe && (
                <>
                  <span className="pk-ins-label">Binary</span>
                  <span className="pk-ins-val mono">{item.exe}</span>
                </>
              )}

              {isProtected && item.system_reason && (
                <>
                  <span className="pk-ins-label">Protection</span>
                  <span className="pk-ins-val">{item.system_reason}</span>
                </>
              )}
            </div>

            {item.cmdline && (
              <div className="pk-ins-cmdline mono" title={item.cmdline}>
                {item.cmdline}
              </div>
            )}

            <div className="pk-ins-actions">
              <span className="pk-ins-label mono">
                PID {item.pid} · {item.protocol} {item.status || "BOUND"}
              </span>
              <button
                type="button"
                className="pk-copy-btn"
                onClick={handleCopyPid}
              >
                {copiedPid ? <CheckIcon size={11} /> : <CopyIcon size={11} />}
                <span>{copiedPid ? "Copied PID" : "Copy PID"}</span>
              </button>
            </div>
          </div>
        </div>
      </div>
    </article>
  );
};
