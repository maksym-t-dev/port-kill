package main

import (
	"context"
	"os"

	"portkill/internal/cli"
	"portkill/internal/config"
	"portkill/internal/ports"
	"portkill/internal/process"
	"portkill/internal/tui"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	cfg := config.Load()
	scanner := ports.NewScanner()
	killer := process.NewKiller()

	runner := &cli.Runner{
		Scanner: scanner,
		Killer:  killer,
		Config:  cfg,
		Out:     os.Stdout,
		Err:     os.Stderr,
		In:      os.Stdin,
		LaunchTUI: func(initialFilter string, includeAll bool) error {
			runCfg := cfg
			runCfg.DefaultListenOnly = !includeAll
			app := tui.NewApp(scanner, killer, runCfg, initialFilter)
			prog := tea.NewProgram(app, tea.WithAltScreen())
			_, err := prog.Run()
			return err
		},
	}

	os.Exit(runner.Run(context.Background(), os.Args[1:]))
}
