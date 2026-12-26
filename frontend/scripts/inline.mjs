// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";

function normalizeNewlines(text) {
  return text.replace(/\r\n?/g, "\n");
}

export function resolveWithinDist(distDir, assetPath) {
  const baseDir = path.resolve(distDir);
  const resolved = path.resolve(baseDir, assetPath.replace(/^\.?\//, ""));
  const rel = path.relative(baseDir, resolved);
  if (rel.startsWith("..") || path.isAbsolute(rel)) {
    throw new Error(`Asset path escapes dist directory: ${assetPath}`);
  }
  return resolved;
}

export function inlineHtml(distDir, html) {
  const scriptHashes = [];

  let result = html.replace(/<link\b([^>]*)>/gi, (match, attrs) => {
    if (!/\brel=["']stylesheet["']/i.test(attrs)) return match;
    const href = attrs.match(/\bhref=["']([^"']+)["']/i)?.[1];
    if (!href) return match;
    const cssPath = resolveWithinDist(distDir, href);
    const css = normalizeNewlines(fs.readFileSync(cssPath, "utf8")).replace(
      /<\/style/gi,
      "\\3c /style"
    );
    return `<style>\n${css}\n</style>`;
  });

  result = result.replace(/<script\b([^>]*)><\/script>/gi, (match, attrs) => {
    if (!/\btype=["']module["']/i.test(attrs)) return match;
    const src = attrs.match(/\bsrc=["']([^"']+)["']/i)?.[1];
    if (!src) return match;
    const jsPath = resolveWithinDist(distDir, src);
    const js = normalizeNewlines(fs.readFileSync(jsPath, "utf8"))
      .replace(/<\/script/gi, "<\\/script")
      .replace(/<!--/g, "<\\!--");
    const body = `\n${js}\n`;
    const hash = crypto.createHash("sha256").update(body, "utf8").digest("base64");
    scriptHashes.push(`'sha256-${hash}'`);
    return `<script type="module">${body}</script>`;
  });

  const scriptSrc = scriptHashes.length > 0 ? scriptHashes.join(" ") : "'none'";
  const cspMetaTag = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src ${scriptSrc}; style-src 'unsafe-inline'; img-src data:; connect-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none';" />`;

  const existingCspRe = /<meta\b[^>]*http-equiv=["']Content-Security-Policy["'][^>]*\/?>/i;
  if (existingCspRe.test(result)) {
    result = result.replace(existingCspRe, cspMetaTag);
  } else {
    const charsetMetaRe = /<meta\s+charset=["']UTF-8["']\s*\/?>/i;
    if (!charsetMetaRe.test(result)) {
      throw new Error(`Expected <meta charset="UTF-8" /> in HTML`);
    }
    result = result.replace(charsetMetaRe, (match) => `${match}\n    ${cspMetaTag}`);
  }

  return result;
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  const distDir = path.resolve("dist");
  const indexPath = path.join(distDir, "index.html");
  const html = inlineHtml(distDir, fs.readFileSync(indexPath, "utf8"));
  fs.writeFileSync(indexPath, html, "utf8");
  fs.rmSync(path.join(distDir, "assets"), { recursive: true, force: true });
  fs.writeFileSync(path.join(distDir, ".gitkeep"), "", "utf8");
  console.log(`Inlined CSS and JS into ${indexPath} (${Buffer.byteLength(html, "utf8")} bytes)`);
}
