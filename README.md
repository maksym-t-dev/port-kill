# PortKill

A fast, cross-platform CLI & TUI local port and process manager written in Go with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss), plus a native Windows System Tray + Popover UI.

## Features

- **Interactive TUI (`portkill`)** with live auto-refresh, live substring filtering (`/`), sorting (`s`), and persistent theme switching (`t`: `tokyo-night`, `catppuccin`, `nord`).
- **Smart Service Detection**: Automatically tags dev servers (`Next.js`, `Vite`, `Astro`, `Django`, `FastAPI`, `Postgres`, `Redis`, `Docker`, `Ollama`, etc.) with boundary-aware matching.
- **Instant Kill & Tree-Kill**: Press `x` for immediate termination or `X` to kill the entire process tree (preventing orphaned child processes from `npm run dev` / `concurrently`).
- **Safety Guardrails**: Core OS/system processes (`🔒`) and batch kills require confirmation; regular dev servers terminate immediately; sensitive dev workloads (databases, containers, IDEs) use 2-step click-to-arm protection in the Popover UI.
- **Process Inspector (`Tab`)**: View full command line, working directory (`CWD`), parent process (`PPID`), and recursive descendant count.
- **Quick CLI Mode**:
  - `portkill 3000` — instantly kill whatever is listening on `:3000`
  - `portkill 3000 -t` / `portkill -t 3000` — tree-kill `:3000` and all its child processes
  - `portkill -p 3000 -p 8080 -t` / `portkill kill 3000 -f -y` — target multiple ports with force/skip-confirm flags
  - `portkill ls` / `portkill ls -a` / `portkill ls --json` — list active ports (`-a` includes non-listening sockets)
  - `portkill version` — print CLI version (`v0.2.0`)
- **Windows System Tray + Popover (`portkill-tray.exe`)**:
  - Lives quietly in the Windows system tray with zero local HTTP server (embedded WebView2 + native Go RPC bridge).
  - Open via tray click, re-launching `portkill-tray.exe`, or global hotkey `Ctrl+Alt+Shift+P` (customizable or disableable in Settings).
  - **Dev Ports** tab hides Windows OS background noise and allows fast `Kill` / `Tree` actions.
  - **Advanced** diagnostics tab displays all sockets with **read-only protection** (`🔒 Protected OS`) for Windows system processes.
  - **Settings** tab configures global hotkey, theme (`Tokyo Night`, `Catppuccin`, `Nord`), refresh interval, Windows autostart, and Advanced tab visibility.

## Install

### CLI / TUI (`go install` — Windows, macOS, Linux)

```bash
go install github.com/maksym-t-dev/port-kill/cmd/portkill@latest
```

## Build & Run from Source

### CLI / TUI (Windows, macOS, Linux)

```bash
# Linux / macOS
go build -o portkill ./cmd/portkill
./portkill

# Windows
go build -o portkill.exe ./cmd/portkill
.\portkill.exe
```

### Windows System Tray + Popover UI

> **Requirement:** Microsoft Edge WebView2 Runtime (pre-installed on Windows 11 and most Windows 10 systems).

```bash
# 1. Build the embedded single-file frontend bundle
cd frontend && npm install && npm run build && cd ..

# 2. Build the GUI tray binary
go build -ldflags "-H=windowsgui" -o portkill-tray.exe ./cmd/portkill-tray
.\portkill-tray.exe
```

## Configuration

PortKill stores user settings in your OS config directory (`%AppData%\portkill\config.json` on Windows, `~/.config/portkill/config.json` on Linux, `~/Library/Application Support/portkill/config.json` on macOS):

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

Set `"hotkey": "none"` (or `""` / `"off"` / `"disabled"`) to disable the global shortcut.

## Development & Tests

Go tests work directly on a fresh clone across Windows, Linux, and macOS (even before building `frontend/dist/index.html`):

```bash
go test ./...
go vet ./...

# Frontend typecheck & bundle build
cd frontend && npm ci && npm run typecheck && npm run build
```

## Demo Recording

A [VHS](https://github.com/charmbracelet/vhs) script is included at [demo/portkill.tape](demo/portkill.tape):

```bash
vhs demo/portkill.tape
```

## License

[MIT](LICENSE)
