// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

// Search matcher mirroring the Go implementation (PortEntry.MatchQuery in
// internal/ports/model.go) so the popover behaves like the CLI/TUI.

export type MatchField =
  | ""
  | "port_exact"
  | "port_prefix"
  | "port_sub"
  | "tag"
  | "process"
  | "container"
  | "pid"
  | "addr"
  | "cmdline";

export interface SearchableItem {
  port: number;
  pid: number;
  local_addr: string;
  remote_addr?: string;
  process_name: string;
  tag?: string;
  cmdline?: string;
  container_name?: string;
  container_image?: string;
  container_id?: string;
}

export interface SearchMatchResult {
  matched: boolean;
  tier: number;
  field: MatchField;
}

const NO_MATCH: SearchMatchResult = { matched: false, tier: 0, field: "" };

const HOST_PORT_RE =
  /^(\d{1,3}(?:\.\d{1,3}){3}|localhost|\*|\[[0-9a-f:.]+\]):(\d{1,5})$/;

const LOCALHOST_ADDRS = new Set(["127.0.0.1", "::1", "localhost", "0.0.0.0", "::", ""]);

function hit(tier: number, field: MatchField): SearchMatchResult {
  return { matched: true, tier, field };
}

function contains(value: string | undefined, q: string): boolean {
  return !!value && value.toLowerCase().includes(q);
}

function stripBrackets(s: string): string {
  return s.replace(/[[\]]/g, "");
}

function hostMatches(host: string, localAddr: string): boolean {
  if (host === "*") return true;
  const addr = stripBrackets(localAddr.toLowerCase());
  if (host === "localhost") return LOCALHOST_ADDRS.has(addr);
  return stripBrackets(host) === addr;
}

function stripLeadingZeros(digits: string): string {
  return digits.replace(/^0+/, "");
}

export function parseSearchPort(query: string): number | null {
  const q = query.trim();
  let digits: string | null = null;
  let m = /^:?(\d+)$/.exec(q);
  if (m) {
    digits = m[1];
  } else {
    m = /^port:(\d+)$/i.exec(q);
    if (m) digits = m[1];
  }
  if (digits === null) return null;
  const n = Number(stripLeadingZeros(digits) || "0");
  if (!Number.isFinite(n) || n < 1 || n > 65535) return null;
  return n;
}

/** Lowest-tier result; earlier candidates win ties. */
function best(cands: Array<[boolean, number, MatchField]>): SearchMatchResult {
  let res: SearchMatchResult = NO_MATCH;
  for (const [ok, tier, field] of cands) {
    if (ok && (!res.matched || tier < res.tier)) res = hit(tier, field);
  }
  return res;
}

export function matchPortItem(
  item: SearchableItem,
  query: string
): SearchMatchResult {
  const q = query.trim().toLowerCase();

  // 1. empty
  if (q === "") return hit(0, "");

  // 2. bare port markers
  if (q === ":" || q === "port:") return hit(0, "");

  const portStr = String(item.port);
  const pidStr = String(item.pid);

  // 3. strict port query
  const strict = /^(?::|port:)(\d+)$/.exec(q);
  if (strict) {
    const digits = stripLeadingZeros(strict[1]);
    if (digits === "") return NO_MATCH;
    if (portStr === digits) return hit(1, "port_exact");
    if (portStr.startsWith(digits)) return hit(2, "port_prefix");
    return NO_MATCH;
  }

  // 4. host:port
  const hp = HOST_PORT_RE.exec(q);
  if (hp) {
    const port = Number(hp[2]);
    if (item.port === port && hostMatches(hp[1], item.local_addr || "")) {
      return hit(1, "port_exact");
    }
    return NO_MATCH;
  }

  // 5. whitelisted prefixes
  const colon = q.indexOf(":");
  if (colon > 0) {
    const prefix = q.slice(0, colon);
    const value = q.slice(colon + 1).trim();
    switch (prefix) {
      case "pid":
        if (value === "") return hit(0, "");
        if (!/^\d+$/.test(value)) return NO_MATCH;
        return pidStr.startsWith(value) ? hit(4, "pid") : NO_MATCH;
      case "proc":
        if (value === "") return hit(0, "");
        return contains(item.process_name, value)
          ? hit(3, "process")
          : NO_MATCH;
      case "tag":
        if (value === "") return hit(0, "");
        return contains(item.tag, value) ? hit(3, "tag") : NO_MATCH;
      case "container":
        if (value === "") return hit(0, "");
        if (
          contains(item.container_name, value) ||
          contains(item.container_image, value)
        ) {
          return hit(3, "container");
        }
        return contains(item.container_id, value)
          ? hit(5, "container")
          : NO_MATCH;
      case "cmd":
        if (value === "") return hit(0, "");
        return contains(item.cmdline, value) ? hit(5, "cmdline") : NO_MATCH;
      case "addr":
        if (value === "") return hit(0, "");
        return contains(item.local_addr, value) ||
          contains(item.remote_addr, value)
          ? hit(5, "addr")
          : NO_MATCH;
      default:
        break; // fall to generic text
    }
  }

  // 6. bare digits
  if (/^\d+$/.test(q)) {
    if (portStr === q) return hit(1, "port_exact");
    if (portStr.startsWith(q)) return hit(2, "port_prefix");
    return best([
      [contains(item.tag, q), 3, "tag"],
      [contains(item.process_name, q), 3, "process"],
      [
        contains(item.container_name, q) || contains(item.container_image, q),
        3,
        "container",
      ],
      [pidStr.includes(q), 4, "pid"],
      [contains(item.cmdline, q), 5, "cmdline"],
      [
        contains(item.local_addr, q) || contains(item.remote_addr, q),
        5,
        "addr",
      ],
      [contains(item.container_id, q), 5, "container"],
      [portStr.includes(q), 5, "port_sub"],
    ]);
  }

  // 7. generic text
  return best([
    [contains(item.tag, q), 3, "tag"],
    [contains(item.process_name, q), 3, "process"],
    [
      contains(item.container_name, q) || contains(item.container_image, q),
      3,
      "container",
    ],
    [pidStr.includes(q), 4, "pid"],
    [contains(item.local_addr, q) || contains(item.remote_addr, q), 5, "addr"],
    [contains(item.cmdline, q), 5, "cmdline"],
    [contains(item.container_id, q), 5, "container"],
  ]);
}

export function filterAndRankItems<T extends SearchableItem>(
  items: T[],
  query: string
): Array<{ item: T; match: SearchMatchResult }> {
  const hasQuery = query.trim() !== "";
  const out: Array<{ item: T; match: SearchMatchResult; idx: number }> = [];
  items.forEach((item, idx) => {
    const match = matchPortItem(item, query);
    if (match.matched) out.push({ item, match, idx });
  });
  if (hasQuery) {
    out.sort((a, b) => a.match.tier - b.match.tier || a.idx - b.idx);
  }
  return out.map(({ item, match }) => ({ item, match }));
}
