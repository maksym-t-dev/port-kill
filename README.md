# PortKill

A fast, cross-platform CLI & TUI local port and process manager written in Go with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss).

## Features

- **Interactive TUI (`portkill`)** with live auto-refresh, fuzzy filtering (`/`), sorting (`s`), and theme switching (`t`: `tokyo-night`, `catppuccin`, `nord`).
- **Smart Service Detection**: Automatically tags dev servers (`Next.js`, `Vite`, `Astro`, `Django`, `FastAPI`, `Postgres`, `Redis`, `Docker`, `Ollama`, etc.).
- **Instant Kill & Tree-Kill**: Press `x` for immediate termination or `X` to kill the entire process tree (preventing orphaned child processes from `npm run dev` / `concurrently`).
- **Safety Guardrails**: Core OS/system processes (`🔒`) and batch kills ask for confirmation; regular dev servers terminate immediately.
- **Process Inspector (`Tab`)**: View full command line, working directory (`CWD`), parent process (`PPID`), and child process count.
- **Quick CLI Mode**:
  - `portkill 3000` — instantly kill whatever is listening on `:3000`
  - `portkill -t 3000` — tree-kill `:3000` and all its child processes
  - `portkill ls` / `portkill ls --json` — print active ports to stdout

- **Desktop System Tray + Popover (`portkill-tray.exe`)**:
  - Lives quietly in the Windows system tray; open with tray click or `Ctrl+Shift+P` (customizable in Settings).
  - **Dev Ports** tab hides OS background noise and allows instant `Kill` / `Tree-Kill` for user/dev servers.
  - **Advanced** diagnostics tab displays all ports with **read-only protection** (`🔒 Protected OS`) for Windows system processes.
  - **Settings** tab configures global hotkey, theme (`Tokyo Night`, `Catppuccin`, `Nord`), refresh interval, Windows autostart, and Advanced tab visibility.

## Build & Run

```bash
# CLI / TUI
go build -o portkill.exe ./cmd/portkill
./portkill.exe

# Windows System Tray + Popover UI
cd frontend && npm install && npm run build && cd ..
go build -ldflags "-H=windowsgui" -o portkill-tray.exe ./cmd/portkill-tray
./portkill-tray.exe
```

## Run Tests

```bash
go test ./...
```
