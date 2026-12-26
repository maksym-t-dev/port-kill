// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import React, { useCallback, useEffect, useRef, useState } from "react";
import type { PortItem } from "../types";
import type { MatchField } from "../utils/search";
import {
  CheckIcon,
  CopyIcon,
  ExternalLinkIcon,
  FolderIcon,
  LockIcon,
} from "./Icons";

const CONFIRM_RESET_MS = 3000;
const ARM_COOLDOWN_MS = 300;
const COPY_RESET_MS = 1400;

type CopiedKind = "url" | "cmd" | "pid";

const IDE_PROCESS_NAMES = new Set([
  "code",
  "code-insiders",
  "code - insiders",
  "vscodium",
  "codium",
  "cursor",
  "windsurf",
  "antigravity",
  "zed",
  "devenv",
  "idea",
  "idea64",
  "goland",
  "goland64",
  "webstorm",
  "webstorm64",
  "pycharm",
  "pycharm64",
  "clion",
  "clion64",
  "rider",
  "rider64",
  "phpstorm",
  "phpstorm64",
  "rubymine",
  "rubymine64",
  "datagrip",
  "datagrip64",
  "fleet",
  "studio",
  "studio64",
]);

const IDE_TAGS = new Set([
  "vs code",
  "vscode",
  "cursor",
  "windsurf",
  "jetbrains",
]);

function isSensitiveProcess(item: PortItem): boolean {
  if (
    Boolean(item.container_host) ||
    item.category === "db" ||
    item.category === "container"
  ) {
    return true;
  }

  const tag = (item.tag ?? "").trim().toLowerCase();
  if (IDE_TAGS.has(tag) || tag.includes("jetbrains")) {
    return true;
  }

  const procBase = item.process_name.trim().toLowerCase().replace(/\.exe$/, "");
  if (IDE_PROCESS_NAMES.has(procBase) || procBase.includes("jetbrains")) {
    return true;
  }

  return false;
}

async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // Fallback for restricted clipboard contexts
    try {
      const textarea = document.createElement("textarea");
      textarea.value = text;
      textarea.readOnly = true;
      textarea.setAttribute("aria-hidden", "true");
      textarea.style.position = "fixed";
      textarea.style.opacity = "0";
      try {
        document.body.appendChild(textarea);
        textarea.select();
        return document.execCommand("copy");
      } finally {
        if (textarea.parentNode) {
          textarea.parentNode.removeChild(textarea);
        }
      }
    } catch {
      return false;
    }
  }
}

function getMatchBadge(
  matchField: MatchField | undefined,
  item: PortItem
): { label: string; title: string } | null {
  switch (matchField) {
    case "pid":
      return { label: "matched PID", title: `Matched PID ${item.pid}` };
    case "cmdline":
      return {
        label: "matched Cmd",
        title: item.cmdline
          ? `Matched command line: ${item.cmdline}`
          : "Matched command line",
      };
    case "addr":
      return {
        label: "matched Addr",
        title: `Matched address ${item.local_addr}${
          item.remote_addr ? ` → ${item.remote_addr}` : ""
        }`,
      };
    case "tag":
      return {
        label: "matched Tag",
        title: item.tag ? `Matched tag: ${item.tag}` : "Matched tag",
      };
    case "process":
      return {
        label: "matched Proc",
        title: `Matched process: ${item.process_name}`,
      };
    case "container": {
      const details = [
        item.container_name,
        item.container_image,
        item.container_id,
      ]
        .filter(Boolean)
        .join(" · ");
      return {
        label: "matched Ctr",
        title: details ? `Matched container: ${details}` : "Matched container",
      };
    }
    case "port_sub":
      return {
        label: "matched Port",
        title: `Matched port substring :${item.port}`,
      };
    case "":
    case "port_exact":
    case "port_prefix":
    default:
      return null;
  }
}

interface PortRowProps {
  item: PortItem;
  matchField?: MatchField;
  isExpanded: boolean;
  isKilling: boolean;
  onToggleExpand: (key: string) => void;
  onKill: (item: PortItem, tree: boolean) => void;
  onOpenURL: (url: string) => Promise<void>;
  onOpenFolder: (dir: string) => Promise<void>;
  onCopyError: (msg: string) => void;
}

export const PortRow: React.FC<PortRowProps> = ({
  item,
  matchField,
  isExpanded,
  isKilling,
  onToggleExpand,
  onKill,
  onOpenURL,
  onOpenFolder,
  onCopyError,
}) => {
  const [copiedKind, setCopiedKind] = useState<CopiedKind | null>(null);
  const [busyAction, setBusyAction] = useState<"url" | "folder" | null>(null);
  const [armedAction, setArmedAction] = useState<"kill" | "tree" | null>(null);
  const armTimerRef = useRef<number | null>(null);
  const armedAtRef = useRef<number>(0);
  const copyTimerRef = useRef<number | null>(null);
  const isMountedRef = useRef<boolean>(true);
  const isProtected = item.read_only || item.is_system;
  const isContainerHost = Boolean(item.container_host);
  const requiresConfirm = !isProtected && isSensitiveProcess(item);

  const clearArm = useCallback(() => {
    if (armTimerRef.current !== null) {
      window.clearTimeout(armTimerRef.current);
      armTimerRef.current = null;
    }
    armedAtRef.current = 0;
    setArmedAction(null);
  }, []);

  useEffect(() => {
    isMountedRef.current = true;
    return () => {
      isMountedRef.current = false;
      if (armTimerRef.current !== null) {
        window.clearTimeout(armTimerRef.current);
      }
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    const onHidden = () => {
      clearArm();
    };
    window.addEventListener("portkill:hidden", onHidden);
    return () => {
      window.removeEventListener("portkill:hidden", onHidden);
    };
  }, [clearArm]);

  useEffect(() => {
    if (isKilling) {
      clearArm();
    }
  }, [isKilling, clearArm]);

  const handleActionClick = (e: React.MouseEvent, tree: boolean) => {
    e.stopPropagation();
    const action: "kill" | "tree" = tree ? "tree" : "kill";
    if (requiresConfirm) {
      if (armedAction !== action) {
        if (armTimerRef.current !== null) {
          window.clearTimeout(armTimerRef.current);
        }
        armedAtRef.current = Date.now();
        setArmedAction(action);
        armTimerRef.current = window.setTimeout(() => {
          armTimerRef.current = null;
          armedAtRef.current = 0;
          setArmedAction(null);
        }, CONFIRM_RESET_MS);
        return;
      }
      if (Date.now() - armedAtRef.current < ARM_COOLDOWN_MS) {
        return;
      }
    }

    clearArm();
    onKill(item, tree);
  };

  const handleCopy = async (
    e: React.MouseEvent,
    kind: CopiedKind,
    value: string
  ) => {
    e.stopPropagation();
    const ok = await copyText(value);
    if (!isMountedRef.current) return;
    if (!ok) {
      onCopyError("Failed to copy to clipboard");
      return;
    }
    if (copyTimerRef.current !== null) {
      window.clearTimeout(copyTimerRef.current);
    }
    setCopiedKind(kind);
    copyTimerRef.current = window.setTimeout(() => {
      copyTimerRef.current = null;
      if (isMountedRef.current) {
        setCopiedKind(null);
      }
    }, COPY_RESET_MS);
  };

  const runBusyAction = async (
    e: React.MouseEvent,
    kind: "url" | "folder",
    fn: () => Promise<void>
  ) => {
    e.stopPropagation();
    if (busyAction !== null) return;
    setBusyAction(kind);
    try {
      await fn();
    } finally {
      if (isMountedRef.current) {
        setBusyAction(null);
      }
    }
  };

  const handleOpenURLClick = (e: React.MouseEvent, url: string) =>
    runBusyAction(e, "url", () => onOpenURL(url));

  const handleOpenFolderClick = (e: React.MouseEvent, dir: string) =>
    runBusyAction(e, "folder", () => onOpenFolder(dir));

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

  const containerShortId = item.container_id
    ? item.container_id.slice(0, 12)
    : "";
  const containerDisplayBase = [
    item.container_name,
    item.container_image ? `(${item.container_image})` : "",
  ]
    .filter(Boolean)
    .join(" ");
  const containerDisplay = containerShortId
    ? `${containerDisplayBase} · ${containerShortId}`
    : containerDisplayBase;
  const containerTitle = [
    item.container_name,
    item.container_image,
    item.container_id,
    isContainerHost ? "Docker container host" : "",
  ]
    .filter(Boolean)
    .join(" · ");

  const treeTooltip =
    armedAction === "tree"
      ? isContainerHost
        ? "Click again to confirm terminating Docker container host process tree"
        : "Click again to confirm terminating process tree"
      : requiresConfirm
        ? isContainerHost
          ? item.children_count > 0
            ? `Serves Docker containers — click twice (Confirm?) to kill process tree (${item.children_count + 1} processes)`
            : "Serves Docker containers — click twice (Confirm?) to kill process tree"
          : item.children_count > 0
            ? `Click twice (Confirm?) to kill sensitive process tree (${item.children_count + 1} processes)`
            : "Click twice (Confirm?) to kill sensitive process tree"
        : item.children_count > 0
          ? `Kill process tree (${item.children_count + 1} processes)`
          : "Kill process tree";

  const killTooltip =
    armedAction === "kill"
      ? isContainerHost
        ? `Click again to confirm terminating Docker container host ${item.process_name} (PID ${item.pid})`
        : `Click again to confirm terminating ${item.process_name} (PID ${item.pid})`
      : requiresConfirm
        ? isContainerHost
          ? `Serves Docker containers — click twice (Confirm?) to terminate ${item.process_name} (PID ${item.pid})`
          : `Click twice (Confirm?) to terminate sensitive process ${item.process_name} (PID ${item.pid})`
        : `Terminate ${item.process_name} (PID ${item.pid})`;

  const localUrl = item.local_url;
  const cwd = item.cwd;
  const cmdline = item.cmdline;
  const matchBadge = getMatchBadge(matchField, item);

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

            {item.status &&
              item.status !== "LISTEN" &&
              item.status !== "NONE" && (
                <span className="pk-proto mono" title={`Socket state: ${item.status}`}>
                  {item.status}
                </span>
              )}

            {item.tag && (
              <span
                className={`pk-tag pk-tag-${item.category || "other"}`}
                title={
                  isContainerHost
                    ? `${item.tag} — Docker container host (requires Confirm?)`
                    : item.tag
                }
              >
                {item.tag}
              </span>
            )}

            {matchBadge && (
              <span className="pk-match-badge" title={matchBadge.title}>
                {matchBadge.label}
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
                className={`pk-btn-tree ${armedAction === "tree" ? "is-armed" : ""}`}
                disabled={isKilling}
                title={treeTooltip}
                aria-label={treeTooltip}
                onClick={(e) => handleActionClick(e, true)}
              >
                {armedAction === "tree"
                  ? "Confirm?"
                  : `Tree${item.children_count > 0 ? `·${item.children_count}` : ""}`}
              </button>
              <button
                type="button"
                className={`pk-btn-kill ${armedAction === "kill" ? "is-armed" : ""}`}
                disabled={isKilling}
                title={killTooltip}
                aria-label={killTooltip}
                onClick={(e) => handleActionClick(e, false)}
              >
                {isKilling ? "…" : armedAction === "kill" ? "Confirm?" : "Kill"}
              </button>
            </>
          )}
        </div>
      </div>

      <div
        className="pk-inspector-wrap"
        aria-hidden={!isExpanded}
        inert={!isExpanded}
      >
        <div className="pk-inspector-inner">
          <div className="pk-inspector" onClick={(e) => e.stopPropagation()}>
            <div className="pk-inspector-grid">
              <span className="pk-ins-label">Address</span>
              <span className="pk-ins-val mono">{addressDisplay}</span>

              {item.container_name && (
                <>
                  <span className="pk-ins-label">Container</span>
                  <span className="pk-ins-val mono" title={containerTitle}>
                    {containerDisplay}
                  </span>
                </>
              )}

              <span className="pk-ins-label">Parent</span>
              <span className="pk-ins-val mono">{parentDisplay}</span>

              <span className="pk-ins-label">Children</span>
              <span className="pk-ins-val mono">
                {item.children_count} · Uptime {item.uptime_formatted || "—"}
              </span>

              {cwd && (
                <>
                  <span className="pk-ins-label">CWD</span>
                  <span className="pk-ins-val mono">{cwd}</span>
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

            {cmdline && (
              <div className="pk-ins-cmdline mono" title={cmdline}>
                {cmdline}
              </div>
            )}

            <div className="pk-ins-actions">
              <span className="pk-ins-label pk-ins-meta mono">
                PID {item.pid} · {item.protocol} {item.status || "BOUND"}
              </span>
              <div className="pk-ins-btn-group">
                {localUrl && (
                  <button
                    type="button"
                    className="pk-copy-btn pk-ins-btn-open"
                    disabled={busyAction !== null}
                    title={`Open ${localUrl} in browser`}
                    onClick={(e) => void handleOpenURLClick(e, localUrl)}
                  >
                    <ExternalLinkIcon size={11} />
                    <span>Open</span>
                  </button>
                )}

                {cwd && (
                  <button
                    type="button"
                    className="pk-copy-btn"
                    disabled={busyAction !== null}
                    title={`Open folder: ${cwd}`}
                    onClick={(e) => void handleOpenFolderClick(e, cwd)}
                  >
                    <FolderIcon size={11} />
                    <span>Folder</span>
                  </button>
                )}

                {localUrl && (
                  <button
                    type="button"
                    className={`pk-copy-btn ${copiedKind === "url" ? "is-copied" : ""}`}
                    title={`Copy ${localUrl}`}
                    onClick={(e) => void handleCopy(e, "url", localUrl)}
                  >
                    {copiedKind === "url" ? (
                      <CheckIcon size={11} />
                    ) : (
                      <CopyIcon size={11} />
                    )}
                    <span>{copiedKind === "url" ? "Copied" : "Copy URL"}</span>
                  </button>
                )}

                {cmdline && (
                  <button
                    type="button"
                    className={`pk-copy-btn ${copiedKind === "cmd" ? "is-copied" : ""}`}
                    title="Copy full command line"
                    onClick={(e) => void handleCopy(e, "cmd", cmdline)}
                  >
                    {copiedKind === "cmd" ? (
                      <CheckIcon size={11} />
                    ) : (
                      <CopyIcon size={11} />
                    )}
                    <span>{copiedKind === "cmd" ? "Copied" : "Copy Cmd"}</span>
                  </button>
                )}

                <button
                  type="button"
                  className={`pk-copy-btn ${copiedKind === "pid" ? "is-copied" : ""}`}
                  title={`Copy PID ${item.pid}`}
                  onClick={(e) => void handleCopy(e, "pid", String(item.pid))}
                >
                  {copiedKind === "pid" ? (
                    <CheckIcon size={11} />
                  ) : (
                    <CopyIcon size={11} />
                  )}
                  <span>{copiedKind === "pid" ? "Copied PID" : "Copy PID"}</span>
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </article>
  );
};
