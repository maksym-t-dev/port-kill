// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package frontend

import "embed"

//go:embed all:dist
var distFS embed.FS

// IndexHTML holds the built single-file frontend bundle when present in
// frontend/dist/index.html, or a fallback instruction page on clean checkouts
// where the frontend has not been built yet.
var IndexHTML string

const fallbackIndexHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="UTF-8" />
  <meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none';" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>PortKill</title>
  <style>
    body {
      margin: 0;
      padding: 24px;
      font-family: system-ui, -apple-system, Segoe UI, sans-serif;
      background: #1a1b26;
      color: #c0caf5;
      line-height: 1.5;
    }
    h1 {
      font-size: 18px;
      margin: 0 0 12px;
      color: #7aa2f7;
    }
    code {
      display: block;
      padding: 10px 12px;
      border-radius: 6px;
      background: #24283b;
      color: #7dcfff;
      font-family: Consolas, monospace;
      font-size: 13px;
    }
  </style>
</head>
<body>
  <h1>PortKill frontend bundle not built</h1>
  <p>Build the frontend assets and rebuild the tray binary:</p>
  <code>cd frontend &amp;&amp; npm install &amp;&amp; npm run build</code>
</body>
</html>`

func init() {
	if data, err := distFS.ReadFile("dist/index.html"); err == nil && len(data) > 0 {
		IndexHTML = string(data)
		return
	}
	IndexHTML = fallbackIndexHTML
}
