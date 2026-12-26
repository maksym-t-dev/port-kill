// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import { inlineHtml, resolveWithinDist } from "./inline.mjs";

function withTempDist(fn) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "portkill-inline-test-"));
  try {
    fn(dir);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

test("resolveWithinDist rejects path traversal and allows dist assets", () => {
  withTempDist((distDir) => {
    const ok = resolveWithinDist(distDir, "./assets/app.js");
    assert.equal(ok, path.resolve(distDir, "assets/app.js"));

    assert.throws(() => resolveWithinDist(distDir, "../secret.js"), /escapes dist directory/i);
    assert.throws(() => resolveWithinDist(distDir, "assets/../../secret.js"), /escapes dist directory/i);
    assert.throws(
      () => resolveWithinDist(distDir, path.resolve(distDir, "..", "outside.js")),
      /escapes dist directory/i
    );
  });
});

test("inlineHtml rejects asset path traversal in link and script tags", () => {
  withTempDist((distDir) => {
    const htmlScript = `<!doctype html><html><head><meta charset="UTF-8" /></head><body><script type="module" src="../secret.js"></script></body></html>`;
    assert.throws(() => inlineHtml(distDir, htmlScript), /escapes dist directory/i);

    const htmlCss = `<!doctype html><html><head><meta charset="UTF-8" /><link rel="stylesheet" href="../secret.css" /></head><body></body></html>`;
    assert.throws(() => inlineHtml(distDir, htmlCss), /escapes dist directory/i);
  });
});

test("inlineHtml escapes script/style breakouts and emits exact SHA-256 CSP without unsafe-inline script-src", () => {
  withTempDist((distDir) => {
    const assetsDir = path.join(distDir, "assets");
    fs.mkdirSync(assetsDir, { recursive: true });

    const rawCss = "body { color: #fff; }\r\n.x::after { content: '</style><script>alert(1)</script>'; }\r\n";
    const rawJs =
      "const a = '</script >';\r\nconst b = '</script\n>';\r\nconst c = '<!-- comment';\r\nconsole.log(a, b, c);\r\n";
    fs.writeFileSync(path.join(assetsDir, "app.css"), rawCss, "utf8");
    fs.writeFileSync(path.join(assetsDir, "app.js"), rawJs, "utf8");

    const html = `<!doctype html>
<html>
  <head>
    <meta charset="UTF-8" />
    <link rel="stylesheet" href="/assets/app.css" />
  </head>
  <body>
    <script type="module" src="/assets/app.js"></script>
  </body>
</html>`;

    const out = inlineHtml(distDir, html);

    // Extract inlined style and script bodies.
    const styleStart = out.indexOf("<style>") + "<style>".length;
    const styleEnd = out.indexOf("</style>", styleStart);
    assert.ok(styleStart > 0 && styleEnd > styleStart);
    const inlinedCss = out.slice(styleStart, styleEnd);

    // Escaped CSS closing style tag.
    assert.doesNotMatch(inlinedCss, /<\/style/i);
    assert.match(inlinedCss, /\\3c \/style/);

    // Extract inlined script body and verify exact SHA-256 hash matches CSP.
    const scriptStart = out.indexOf('<script type="module">') + '<script type="module">'.length;
    const scriptEnd = out.lastIndexOf("</script>");
    assert.ok(scriptStart > 0 && scriptEnd > scriptStart);
    const inlinedBody = out.slice(scriptStart, scriptEnd);
    assert.ok(!inlinedBody.includes("\r"), "expected CRLF normalized to LF in inlined script body");

    // Escaped JS closing script variants and HTML comment open.
    assert.doesNotMatch(inlinedBody, /<\/script\s*>/i);
    assert.doesNotMatch(inlinedBody, /<\/script\n>/i);
    assert.doesNotMatch(inlinedBody, /<!-- comment/);
    assert.match(inlinedBody, /<\\\/script >/);
    assert.match(inlinedBody, /<\\\/script\n>/);
    assert.match(inlinedBody, /<\\!-- comment/);

    const expectedHash = crypto.createHash("sha256").update(inlinedBody, "utf8").digest("base64");
    const cspMatch = out.match(/http-equiv="Content-Security-Policy"\s+content="([^"]+)"/i);
    assert.ok(cspMatch, "expected CSP meta tag");
    const csp = cspMatch[1];

    assert.match(csp, /default-src 'none'/);
    assert.match(csp, /connect-src 'none'/);
    assert.match(csp, /object-src 'none'/);
    assert.match(csp, /base-uri 'none'/);
    assert.match(csp, /form-action 'none'/);

    const scriptSrcMatch = csp.match(/script-src\s+([^;]+)/i);
    assert.ok(scriptSrcMatch, "expected script-src directive");
    const scriptSrc = scriptSrcMatch[1];
    assert.ok(!scriptSrc.includes("'unsafe-inline'"), `script-src must not allow unsafe-inline: ${scriptSrc}`);
    assert.ok(scriptSrc.includes(`'sha256-${expectedHash}'`), `expected hash 'sha256-${expectedHash}' in ${scriptSrc}`);
  });
});
