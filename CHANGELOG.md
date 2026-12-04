# Changelog

All notable changes to PortKill are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.2.2] - 2026-12-04

### Fixed
- Added ad-hoc `codesign --force --deep --sign -` and strict verification to `PortKill.app` bundles in `.github/workflows/release.yml` so macOS accepts the `.app` bundle after standard Gatekeeper approval without manual `codesign`.

## [0.2.1] - 2026-12-04

### Added
- Packaged macOS `PortKill.app` bundles (`PortKill_<version>_darwin_arm64.zip` and `PortKill_<version>_darwin_amd64.zip`) in GitHub Releases, featuring `LSUIElement` menu bar launch without a Terminal window, bundled `portkill` CLI/TUI for `TUI ↗`, and a high-resolution `AppIcon.icns` generated via `scripts/appicon` and `tray.GeneratePNGSize`.

## [0.2.0] - 2026-12-04

### Added
- Prebuilt macOS Menu Bar + Popover UI (`portkill-tray` for `darwin/amd64` and `darwin/arm64`) packaged alongside `portkill` in `portkill_*_darwin_*.tar.gz` release archives via native `macos-latest` CGO builds in `.github/workflows/release.yml`.
- Added `macos-tray-bundle` CI verification job in `.github/workflows/ci.yml` to build and test `portkill-tray` for both Apple Silicon (`arm64`) and Intel (`amd64`) with the embedded frontend bundle.

### Changed
- Updated `README.md` platform support and release artifact documentation to reflect prebuilt macOS Menu Bar + Popover UI availability.

## [0.1.2] - 2026-12-04

### Changed
- Replaced the static Settings footer with a sticky unsaved-changes action bar (`Cancel` / `Save`) that appears only when settings differ from the saved configuration.

## [0.1.1] - 2026-12-04

### Added
- Native macOS Menu Bar UI (`cmd/portkill-tray/main_darwin.go` and `internal/desktop/*_darwin.*`) with Cocoa popover, hotkey, autostart, and single-instance support.
- Popover pin, collapse, and header drag-to-reposition controls across the frontend UI and desktop tray hosts (`StartDrag`, `SetCollapsed`, `SetPinned`).
- Security policy and SignPath Foundation code-signing documentation (`SECURITY.md` and `README.md` Security & Contact section).

### Changed
- Widened the desktop popover from `440px` to `520px` (`520x580` expanded, `50px` collapsed height) and preserved user-dragged top-left window positioning across collapse/expand transitions on Windows.

## [0.1.0] - 2026-12-04

### Added
- Relevance-ranked, field-aware search across Go (`internal/ports`) and the Windows Popover (`frontend/src/utils/search.ts`), supporting strict port prefix (`:3000`, `port:3000`), `host:port`, and whitelisted field prefixes (`pid:`, `proc:`, `tag:`, `container:`, `cmd:`, `addr:`).
- Explicit match-reason badges (`[PID]`, `[Cmd]`, `[Addr]`, etc. in TUI; `matched PID`, `matched Cmd`, etc. in Popover), relevance-first TUI sorting while searching, CLI `-f`/`--filter` aliases with actionable `portkill ls -a` empty-state hints, and sanitized `hidden_items` + **Switch to Advanced** discovery banner in Popover `Dev Ports`.
- `portkill wait` subcommand with `--up`/`--down`, `--timeout`, `-i`/`--interval`, `--host`, and `-q`/`--quiet` flags, returning exit code `124` on timeout and distinguishing `ECONNREFUSED`/`WSAECONNREFUSED` from probe timeouts.
- `portkill ls --show-secrets` flag to opt into unmasked process command lines (command-line secrets, tokens, and passwords are masked as `***` by default across CLI, TUI, and Windows Popover).
- Docker Engine container enrichment over Unix sockets and Windows Named Pipes, featuring a non-blocking cache, single-flight deduplication, exponential backoff, `SECURITY_SQOS_PRESENT | SECURITY_IDENTIFICATION` pipe flags, and local-only `npipe` validation.
- Kubernetes `kubectl port-forward` detection (`k8s: <target> (<ns>)`) without exposing sensitive command-line flags.
- Interactive TUI quick actions (`o` open local URL, `O` open process CWD folder, `y` copy URL, `Y` copy masked command line with TTY-gated OSC 52 fallback) and Windows Tray Popover quick actions (`Open`, `Folder`, `Copy URL`, `Copy Cmd`, `Copy PID`).
- `internal/buildinfo` package powering the `portkill version` banner, Popover About section, and `GPL-3.0-only` license notices in TUI Help and Popover Settings.
- GoReleaser v2 configuration (`.goreleaser.yaml`) and split least-privilege GitHub Actions release workflow (`.github/workflows/release.yml`) with pinned 40-character action commit SHAs.
- Legal and compliance infrastructure: `GPL-3.0-only` license (`LICENSE`), `NOTICE` (GPL-3.0 Section 7 attribution/origin terms plus narrow permission for bundling `WebView2Loader.dll`), `CONTRIBUTING.md`, SPDX license headers across all source files, and automated compliance/notice generation via `scripts/licenses` (`THIRD_PARTY_LICENSES.txt`).

### Security
- Added `internal/sanitize` to strip ANSI/VT escape sequences, C0/C1/DEL control characters, and Unicode bidi overrides across CLI, TUI, Docker metadata, and Bridge DTOs, alongside default secret masking in command lines.
- Enforced fail-closed `CreateTime` PID-reuse verification in `Bridge.KillPort` and `process.SafeKiller`, descendant `CreateTime` filtering, protected-child skipping during tree kills, and 3-argument `KillPort(pid, tree, confirmSensitive)` server-side confirmation for shared container host daemons.
- Hardened local integration surfaces with strict `Bridge.OpenURL`/`OpenFolder` allowlists, UNC/bundle/argument-injection guards in `internal/opener`, atomic `0o600`/`0o700` `config.Save` with a 1 MiB load limit, production CSP in the embedded WebView2 bundle, `RegisterWindowMessageW` with executable image verification in `NotifyExistingInstance`, and safe autostart quoting plus `wt.exe --` terminal launching.

### Changed
- Redrew original SVG UI icons (`RefreshIcon`, `GearIcon`, `CopyIcon`), added a 300ms click-to-arm `Confirm?` cooldown, applied `inert`/`aria-hidden` to collapsed inspector panels, and disabled drag-and-drop navigation in WebView2.
- Added `.gitattributes` to enforce LF line-ending normalization across the repository.

### Fixed
- Fixed CLI `reorderFlags` handling around `--` argument separators and ensured subcommand `--help` exits with code `0`.
- Added TUI `scanSeq` sequencing to drop stale out-of-order scan snapshots.
