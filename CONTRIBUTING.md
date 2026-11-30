# Contributing to PortKill

Thank you for your interest in contributing to **PortKill**!

## License Policy (Inbound = Outbound)

PortKill is licensed under the **GNU General Public License v3.0 only (`GPL-3.0-only`)**, together with the Section 7 attribution/origin terms and the narrow `WebView2Loader.dll` linking/embedding permission documented in [NOTICE](NOTICE).

By submitting a pull request, patch, or other contribution to this repository, you agree that:

1. Your contribution is your original work (or you have the legal right to submit it).
2. Your contribution will be licensed under **`GPL-3.0-only`** (including the Section 7 terms and `WebView2Loader.dll` additional permission in [NOTICE](NOTICE)).
3. No separate Contributor License Agreement (CLA) is required.

Any new Go or frontend runtime dependencies introduced by a pull request must have licenses compatible with `GPL-3.0-only` (checked automatically in CI).

## Development Setup

### Prerequisites
- **Go 1.26+**
- **Node.js 22+** and `npm` (required to build the embedded Windows Tray Popover UI)

### Running Checks Locally

Run Go static checks, tests, and license compliance verification (`go run ./scripts/licenses --check` validates `SPDX-License-Identifier: GPL-3.0-only` headers across all source files as well as dependency license compatibility):

```bash
go vet ./...
go test -count=1 ./...
go run ./scripts/licenses --check
```

Run frontend checks and build the single-file bundle:

```bash
npm --prefix frontend ci
npm --prefix frontend run typecheck
npm --prefix frontend run build
```

When `frontend/node_modules` is installed, you can also verify runtime npm license notices and generate the third-party license bundle:

```bash
go run ./scripts/licenses --check --require-node-modules --out build/THIRD_PARTY_LICENSES.txt
```

## Pull Request Guidelines

- Keep changes focused and include tests for new behavior or bug fixes.
- Ensure all source files include the `SPDX-License-Identifier: GPL-3.0-only` header (`go run ./scripts/licenses --check`).
- Do not commit compiled binaries or generated artifacts (`frontend/dist/index.html`, `build/`).
- Ensure all CI checks (`frontend`, `go`, `windows-tray-bundle`, and `license-check`) pass cleanly.
