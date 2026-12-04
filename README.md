# PortKill

[![CI](https://github.com/maksym-t-dev/port-kill/actions/workflows/ci.yml/badge.svg)](https://github.com/maksym-t-dev/port-kill/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/maksym-t-dev/port-kill)](https://github.com/maksym-t-dev/port-kill/releases)
![Go Version](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)
![Platforms](https://img.shields.io/badge/Platforms-Windows%20%7C%20macOS%20%7C%20Linux-555555)
[![License: GPL-3.0-only](https://img.shields.io/badge/License-GPL--3.0--only-blue.svg)](LICENSE)

**PortKill** is a fast, local port and process manager written in Go. Find what is occupying `:3000`, inspect the process command line and child tree, and terminate it cleanly — from a one-liner CLI, an interactive terminal UI ([Bubble Tea](https://github.com/charmbracelet/bubbletea) + [Lip Gloss](https://github.com/charmbracelet/lipgloss)), or a native Windows System Tray popover.

---

## Platform Support

| Interface | Binary | Windows | macOS | Linux |
|---|---|:---:|:---:|:---:|
| **Quick CLI** (`portkill 3000`, `ls`) | `portkill` | Yes | Yes | Yes |
| **Interactive TUI** (`portkill`) | `portkill` | Yes | Yes | Yes |
| **Tray / Menu Bar + Popover UI** | `portkill-tray` | Yes | Yes | — |

---

## Features

- **Quick CLI Mode** — kill processes by port (`portkill 3000`, `portkill 3000 8080`, `portkill :3000`), tree-kill with children (`-t`), force-kill (`-f`), wait for a port (`portkill wait 3000`), or list active sockets (`portkill ls`, `portkill ls --json`).
- **Interactive TUI (`portkill`)** — live auto-refresh, relevance-ranked field-aware filtering (`/`), multi-select (`Space`), sorting (`s`), process Inspector (`Tab`/`Enter`), quick actions (`o` open URL, `O` open CWD, `y` copy URL, `Y` copy cmdline), and persistent themes (`t`: `tokyo-night`, `catppuccin`, `nord`).
- **Smart Service, Docker & Kubernetes Detection** — automatically tags common local stacks (`Next.js`, `Vite`, `Astro`, `Angular`, `Django`, `FastAPI`, `Flask`, `Node.js`, `Bun`, `Deno`, `Nginx`, `Caddy`, `Postgres`, `MySQL`, `Redis`, `MongoDB`, `Docker`, `Ollama`, `VS Code`, etc.), enriches published Docker ports via the local Docker Engine socket/pipe (`Docker: <container>` with container image/ID, non-blocking cache & backoff), and parses `kubectl port-forward` targets (`k8s: <target> (<ns>)`) without exposing secret flags.
- **Instant Kill & Tree-Kill** — kill a single process (`x`) or recursively terminate its entire descendant tree (`X` / `-t`) so wrappers like `npm run dev`, `pnpm`, or `concurrently` leave no orphan processes behind.
  - On **macOS / Linux**, standard kill sends graceful `SIGTERM` first and escalates to `SIGKILL` after 600 ms if the process does not exit (`-f` sends `SIGKILL` immediately).
  - On **Windows**, termination uses `TerminateProcess`.
- **Layered Safety Guardrails**:
  - **TUI:** core OS/system processes (`🔒`), shared Docker host daemons (`com.docker.backend`, `wslrelay`, etc.), and multi-select batch kills ask for confirmation (`confirm_on_system`, `confirm_on_batch`); single dev servers terminate immediately.
  - **CLI:** system processes and shared Docker host daemons prompt for confirmation unless `-y` is passed; regular dev ports terminate immediately (including multi-port commands like `portkill 3000 8080`).
  - **Windows Popover UI:** core OS/system processes are strictly **read-only** (`🔒 Protected OS`) and blocked on the Go backend (including PID reuse checks via `CreateTime`); sensitive dev workloads (databases, containers, shared Docker host daemons, IDEs) use 2-step click-to-arm confirmation (`Kill` → `Confirm?`).
- **Desktop Tray / Menu Bar + Popover (`portkill-tray` / `portkill-tray.exe`)** — runs quietly in the Windows System Tray (embedded WebView2) or macOS Menu Bar (embedded WKWebView) with zero local HTTP server and a native Go RPC bridge. Open via tray/menu bar click, re-launching `portkill-tray`, or global hotkey `Ctrl+Alt+Shift+P` (customizable or disableable in Settings).

---

## Installation

### Prerequisites

- **CLI / TUI (all OS):** [Go 1.26+](https://go.dev/dl/)
- **Windows System Tray + Popover (Windows only):**
  - [Go 1.26+](https://go.dev/dl/)
  - [Node.js 22+](https://nodejs.org/) (with `npm`) to build the embedded UI bundle
  - [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/en-us/microsoft-edge/webview2/) (pre-installed on Windows 11 and most Windows 10 installations)

---

### Option 1: Prebuilt Release Binaries (Recommended)

Download ready-to-run archives from [**GitHub Releases**](https://github.com/maksym-t-dev/port-kill/releases) (built automatically via GoReleaser; see [CHANGELOG.md](CHANGELOG.md) for release notes):
- **Windows (`portkill_*_windows_*.zip`)** — includes both `portkill.exe` and `portkill-tray.exe` with the embedded Popover UI bundle pre-built.
- **macOS App Bundle (`PortKill_*_darwin_*.zip`)** — ready-to-launch `PortKill.app` (Menu Bar + Popover UI + bundled `portkill` CLI/TUI); drag to `/Applications`. *(First launch of an unsigned download: run `xattr -dr com.apple.quarantine /Applications/PortKill.app` or allow via **System Settings → Privacy & Security → Open Anyway**.)*
- **macOS CLI/Tray Archive (`portkill_*_darwin_*.tar.gz`)** — standalone `portkill` and `portkill-tray` binaries.
- **Linux (`portkill_*_linux_*.tar.gz`)** — includes the `portkill` CLI/TUI binary.

---

### Option 2: Quick Install CLI & TUI (`go install` — Windows, macOS, Linux)

```bash
go install github.com/maksym-t-dev/port-kill/cmd/portkill@latest
```

> **Note:** `go install` installs the `portkill` CLI/TUI binary into `$(go env GOPATH)/bin`.
> If `portkill` is not found in your terminal, add Go's `bin` directory to your `PATH`:
>
> - **macOS (`~/.zshrc`) / Linux (`~/.bashrc` or `~/.zshrc`):**
>   ```bash
>   export PATH="$(go env GOPATH)/bin:$PATH"
>   ```
> - **Windows (PowerShell — current user):**
>   ```powershell
>   $goBin = Join-Path (go env GOPATH) "bin"
>   [Environment]::SetEnvironmentVariable("Path", "$env:Path;$goBin", "User")
>   ```
>   *(Restart your terminal after updating `PATH`.)*
>
> **Tray / Menu Bar note:** Do **not** install `cmd/portkill-tray` via `go install` — the compiled frontend bundle (`frontend/dist/index.html`) is not committed to Git, so install `portkill-tray` / `portkill-tray.exe` from GitHub Releases or build it from source (see below).

---

### Option 3: Build from Source

#### macOS & Linux (CLI + TUI)

```bash
git clone https://github.com/maksym-t-dev/port-kill.git
cd port-kill
go build -o portkill ./cmd/portkill
./portkill
```

To install system-wide (optional):

```bash
sudo mv portkill /usr/local/bin/portkill
```

#### macOS (Menu Bar + Popover UI)

Requires Xcode Command Line Tools (`clang`) and Node.js 22+:

```bash
npm --prefix frontend ci
npm --prefix frontend run build
CGO_ENABLED=1 go build -o portkill-tray ./cmd/portkill-tray
./portkill-tray
```

*(Keep `portkill` in the same folder as `portkill-tray` or in your `PATH` so the **TUI ↗** button can launch it.)*

#### Windows (CLI + TUI + System Tray Popover)

Commands below work in **Windows PowerShell 5.1**, **PowerShell 7 (`pwsh`)**, and **Command Prompt**:

```powershell
git clone https://github.com/maksym-t-dev/port-kill.git
cd port-kill

# 1. Build the CLI / TUI binary
go build -o portkill.exe ./cmd/portkill

# 2. Build the embedded single-file frontend bundle for the Tray Popover
npm --prefix frontend install
npm --prefix frontend run build

# 3. Build the Windows System Tray GUI binary (no console window)
go build -ldflags "-H=windowsgui" -o portkill-tray.exe ./cmd/portkill-tray
```

Run either binary:

```powershell
.\portkill.exe          # Interactive TUI
.\portkill-tray.exe     # System Tray + Popover UI
```

> **Tip:** Keep `portkill.exe` in the **same folder** as `portkill-tray.exe` (or in your `PATH`) so the **TUI ↗** button in the Popover and **Open Terminal TUI** in the tray menu can launch it.

---

## Usage

### CLI Quick Reference

```bash
# Launch interactive TUI
portkill
portkill -p 3000                 # Open TUI pre-filtered to "3000" (does NOT kill)
portkill -p node -a              # Open TUI filtered to "node", including non-listening sockets

# Instantly kill processes listening on port(s)
portkill 3000                    # Kill process on :3000
portkill :3000                   # Leading colon is also accepted
portkill 3000 8080               # Kill multiple ports
portkill 3000 -t                 # Tree-kill :3000 and all child processes (flags work before or after ports)
portkill -p 3000 -p 8080 -t      # Explicit -p/--port flags combined with kill flags (-t, -f, -y)
portkill kill 3000 -f -y         # Force-kill and skip confirmation prompts
portkill kill 3000 -a            # Also match non-listening sockets on :3000

# Wait for a port to start listening or become free (lightweight TCP probe)
portkill wait 3000                              # Wait until localhost:3000 is accepting connections (default: 30s)
portkill wait 3000 --down --timeout 10s         # Wait until :3000 stops listening (exit code 124 on timeout)
portkill wait -p 5432 --host 127.0.0.1 -i 250ms -q

# List active ports
portkill ls                      # Table of listening ports
portkill ls 5173                 # Relevance-ranked filter by port, process name, or tag
portkill ls -f :3000             # Strict port-only prefix filter (:3000, :3001, ... — never PID/cmdline)
portkill ls -p node -a           # Filter + include all socket states (ESTABLISHED, CONNECTED, etc.)
portkill ls --json               # Machine-readable JSON output (alias: portkill list; secret flags/tokens masked)
portkill ls --json --show-secrets # Include unmasked secret values, tokens, and passwords in command lines

# Help & version
portkill --help
portkill wait --help             # Show wait subcommand flags and defaults
portkill version                 # Prints version, copyright, license, and source URL
```

> **Important distinction:** `portkill -p 3000` (without `-t`, `-f`, or `-y`) launches the **TUI** pre-filtered to `3000`. To kill via `-p`, combine it with a kill flag (`portkill -p 3000 -t`) or use `portkill kill -p 3000` / `portkill 3000`.
>
> **Secret masking:** By default, `portkill ls`, `portkill ls --json`, the TUI Inspector / `Y`, and the Windows Popover mask secret values, tokens, and passwords in process command lines (`***`). Pass `--show-secrets` to `portkill ls` (for example, `portkill ls --show-secrets` or `portkill ls --json --show-secrets`) when unmasked command lines are required.

### Search & Filter Syntax

Search works consistently across `portkill ls` (`-f` / `--filter` / `-p`), the Interactive TUI (`/`), and the Windows Popover search bar:

- **Relevance ranking:** bare queries (such as `3000`) rank **exact port** first, then **port prefix** (`3001`), **tag / process / container**, **PID**, and finally **command line / address / port substring**. In the TUI, relevance takes priority over the active sort column while a search query is non-empty.
- **Match-reason badges:** weaker non-port hits are labeled explicitly (`[PID]`, `[Cmd]`, `[Addr]`, `[Tag]`, `[Proc]`, `[Ctr]` in TUI; `matched PID`, `matched Cmd`, etc. in the Popover) so you immediately see why a row matched.
- **Explicit prefixes:**
  - `:3000` or `port:3000` — strict port-only exact/prefix match (never matches PID, command line, or address).
  - `127.0.0.1:3000`, `localhost:3000`, `*:3000`, `[::1]:3000` — exact local address + port match.
  - `pid:`, `proc:`, `tag:`, `container:`, `cmd:`, `addr:` — restrict matching to a single field.
- **Hidden-port hints:** when a searched port is hidden by the active view filter, PortKill surfaces an actionable hint — a **Switch to Advanced** banner in Popover `Dev Ports` (for protected OS or non-listening sockets), a `press 'l' for ALL` hint in TUI `LISTEN` mode, and `portkill ls -a -p <port>` in human-readable CLI output.

### Interactive TUI Keyboard Shortcuts

| Key | Action |
|---|---|
| `↑` / `k`, `↓` / `j` | Move selection up / down |
| `g` / `Home`, `G` / `End` | Jump to top / bottom of list |
| `/` | Relevance-ranked filter (`:3000`, `port:`, `pid:`, `proc:`, `tag:`, `cmd:`, `addr:`, `container:`) |
| `Esc` | Clear filter / clear selection / close modal |
| `x` / `Delete` | Kill selected process(es) (`SIGTERM`→`SIGKILL` on Unix, immediate on Windows) |
| `X` | Tree-kill selected process(es) and all descendants |
| `Space` | Toggle row in multi-select batch |
| `c` | Clear multi-select |
| `l` | Toggle `LISTEN` only vs `ALL` connections |
| `s` | Cycle sort order (Port / CPU / Memory / PID) |
| `Tab` / `Enter` | Toggle Process Inspector panel (`Cmdline` with secrets masked, `CWD`, `PPID`, children, Docker container) |
| `o` / `O` | Open local `http(s)://...` URL in default browser / open process `CWD` folder |
| `y` / `Y` | Copy local URL / copy masked command line (OS clipboard with OSC 52 fallback) |
| `r` | Force immediate refresh |
| `t` | Cycle theme (`tokyo-night` → `catppuccin` → `nord`) and save to config |
| `?` | Show full help overlay |
| `q` / `Ctrl+C` | Quit |

### Windows System Tray & Popover UI

- **Open / toggle:** click the tray icon, press `Ctrl+Alt+Shift+P`, or re-launch `portkill-tray.exe` (activates the running instance).
- **Tabs:**
  - **Dev Ports** — hides OS background noise; 1-click `Kill` / `Tree` for regular dev servers and 2-step `Confirm?` click-to-arm protection for databases, containers, shared Docker host daemons, and IDEs. Searching for a hidden OS or non-listening port displays an info banner with a one-click **Switch to Advanced** button.
  - **Advanced** — shows all active sockets with strict read-only protection (`🔒 Protected OS`) for Windows system processes.
  - **Settings** — configure global hotkey, theme, refresh interval, Windows autostart, and Advanced tab visibility.
- **Popover inspector & shortcuts:** `/` focuses search, `Esc` clears search or hides the popover, `Enter` / `Space` expands row details (masked command line, `Container` metadata + quick action buttons: `Open`, `Folder`, `Copy URL`, `Copy Cmd`, `Copy PID`).

---

## Configuration

PortKill saves user settings automatically when you switch themes (`t`) in the TUI or save Settings in the Windows Tray. You can also edit `config.json` manually:

- **Windows:** `%AppData%\portkill\config.json`
- **macOS:** `~/Library/Application Support/portkill/config.json`
- **Linux:** `$XDG_CONFIG_HOME/portkill/config.json` (defaults to `~/.config/portkill/config.json`)

Default configuration:

```json
{
  "refresh_interval_ms": 1500,
  "default_listen_only": true,
  "theme": "tokyo-night",
  "favorite_ports": [3000, 3001, 4200, 5173, 8000, 8080, 5432, 6379],
  "confirm_on_system": true,
  "confirm_on_batch": true,
  "hotkey": "Ctrl+Alt+Shift+P",
  "show_advanced_tab": true
}
```

| Field | Scope | Notes |
|---|---|---|
| `refresh_interval_ms` | TUI & Tray | Auto-refresh interval in milliseconds (values `< 500` reset to `1500` on load; UI settings and runtime polling clamp to `>= 500`). |
| `default_listen_only` | TUI | Start TUI showing only listening sockets (`true`) or all connections (`false`). |
| `theme` | TUI & Tray | `"tokyo-night"`, `"catppuccin"`, or `"nord"`. |
| `favorite_ports` | TUI & Tray | Ports highlighted with a star (`★`). |
| `confirm_on_system` | CLI & TUI | Prompt before terminating system/protected processes or shared Docker host daemons. |
| `confirm_on_batch` | TUI | Prompt before terminating multiple rows selected with `Space`. |
| `hotkey` | Windows Tray | Global shortcut (e.g. `"Ctrl+Alt+Shift+P"`). Set `""`, `"none"`, `"off"`, or `"disabled"` to disable. |
| `show_advanced_tab` | Windows Tray | Show or hide the `Advanced` diagnostics tab in the Popover UI. |

> **Windows Autostart:** Managed separately from `config.json` via the Windows Registry key `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` (`PortKillTray`) and toggled in the Tray **Settings** tab or tray context menu.

---

## Troubleshooting

- **`portkill: command not found` after `go install`**
  Make sure `$(go env GOPATH)/bin` is in your `PATH` and restart your shell (see [Option 2](#option-2-quick-install-cli--tui-go-install--windows-macos-linux)).
- **`permission denied` or missing process command lines (`Cmd`)**
  Inspecting or terminating processes owned by other users / elevated services requires elevated privileges: run with `sudo portkill` on macOS/Linux, or **Run as Administrator** on Windows.
- **Global hotkey conflicts or fails to register (Windows Tray)**
  Open the **Settings** tab in the Popover and pick another shortcut (or `None / Disabled`), or set `"hotkey": "none"` in `%AppData%\portkill\config.json`.
- **`Could not launch PortKill TUI` when clicking `TUI ↗`**
  Place `portkill.exe` in the same directory as `portkill-tray.exe`, or ensure `portkill.exe` is available on your `PATH`.
- **Blank or missing Popover UI on older Windows 10 systems**
  Install the [Microsoft Edge WebView2 Evergreen Runtime](https://developer.microsoft.com/en-us/microsoft-edge/webview2/).

---

## Development & Tests

Go tests and builds work directly on a fresh clone across Windows, macOS, and Linux — even before building `frontend/dist/index.html`:

```bash
go vet ./...
go test -count=1 ./...
go build ./...
```

Frontend typecheck and single-file bundle build:

```bash
npm --prefix frontend ci
npm --prefix frontend run typecheck
npm --prefix frontend run build
```

### Demo Recording

A [VHS](https://github.com/charmbracelet/vhs) tape script is included at [demo/portkill.tape](demo/portkill.tape). It requires `vhs`, PowerShell 7 (`pwsh`), `python` (to spin up a temporary test listener on `:3000`), and `portkill` on your `PATH`:

```bash
vhs demo/portkill.tape
```

---

## License

PortKill (CLI, TUI, Windows System Tray, and embedded frontend) is licensed under the **GNU General Public License v3.0 only (`GPL-3.0-only`)** — see [LICENSE](LICENSE).

Additional attribution and origin terms under GPL-3.0 Section 7, along with the narrow permission for bundling the BSD-3-Clause Microsoft WebView2 SDK loader (`WebView2Loader.dll`) in Windows tray binaries, are documented in [NOTICE](NOTICE). Official binary release archives bundle `THIRD_PARTY_LICENSES.txt`, which covers third-party Go modules, the Go Standard Library, the Microsoft WebView2 SDK, and frontend runtime packages. Compiled binaries and UI overlays display `No warranty. Redistributable under GPL-3.0-only.`

Contributions are accepted under the same license policy — see [CONTRIBUTING.md](CONTRIBUTING.md).

---

## Security & Contact

- **Security vulnerabilities, direct contact & Code Signing Policy:** See [SECURITY.md](SECURITY.md) (includes maintainer contact email and vulnerability reporting instructions).
- **Bugs & feature requests:** Open a [GitHub Issue](https://github.com/maksym-t-dev/port-kill/issues).

Free code signing provided by [SignPath.io](https://signpath.io/), certificate by [SignPath Foundation](https://signpath.org/).
