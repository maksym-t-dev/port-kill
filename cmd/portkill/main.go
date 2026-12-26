// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/maksym-t-dev/port-kill/internal/cli"
	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/docker"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
	"github.com/maksym-t-dev/port-kill/internal/tui"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	cfg := config.Load()
	scanner := ports.NewScannerWithEnricher(docker.NewClient())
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(runner.Run(ctx, os.Args[1:]))
}
