package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
	"github.com/maksym-t-dev/port-kill/internal/tui"
)

const Version = "0.2.0"

var portValueFlags = map[string]bool{
	"p":    true,
	"port": true,
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// reorderFlags moves flag tokens (and their values for valueFlags) ahead of
// positional arguments so Go's flag.FlagSet accepts flags placed after ports
// (e.g. `portkill 3000 -t`, `portkill 3000 8080 -f -y`).
func reorderFlags(args []string, valueFlags map[string]bool) []string {
	var flags []string
	var positionals []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			trimmed := strings.TrimLeft(arg, "-")
			if !strings.Contains(trimmed, "=") && valueFlags[trimmed] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positionals = append(positionals, arg)
	}

	out := make([]string, 0, len(flags)+len(positionals))
	out = append(out, flags...)
	out = append(out, positionals...)
	return out
}

// Runner executes PortKill CLI subcommands or launches the interactive TUI.
type Runner struct {
	Scanner   ports.Scanner
	Killer    process.Killer
	Config    config.Config
	Out       io.Writer
	Err       io.Writer
	In        io.Reader
	LaunchTUI func(initialFilter string, includeAll bool) error
}

// Run parses arguments and executes the corresponding mode, returning an exit code.
func (r *Runner) Run(ctx context.Context, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "help", "-h", "--help":
			r.printUsage()
			return 0
		case "version", "-v", "--version":
			fmt.Fprintf(r.Out, "portkill v%s\n", Version)
			return 0
		case "ls", "list":
			return r.runList(ctx, args[1:])
		case "kill":
			return r.runKill(ctx, args[1:])
		}
		if _, ok := parsePortArg(args[0]); ok {
			return r.runKill(ctx, args)
		}
	}

	fs := flag.NewFlagSet("portkill", flag.ContinueOnError)
	fs.SetOutput(r.Err)
	var (
		portFilter string
		includeAll bool
		showHelp   bool
		showVer    bool
		tree       bool
		force      bool
		yes        bool
	)
	fs.StringVar(&portFilter, "port", "", "initial port or filter query for TUI")
	fs.StringVar(&portFilter, "p", "", "initial port or filter query for TUI")
	fs.BoolVar(&includeAll, "all", !r.Config.DefaultListenOnly, "include non-listening connections")
	fs.BoolVar(&includeAll, "a", !r.Config.DefaultListenOnly, "include non-listening connections")
	fs.BoolVar(&tree, "tree", false, "kill process and child processes")
	fs.BoolVar(&tree, "t", false, "kill process and child processes")
	fs.BoolVar(&force, "force", false, "force kill")
	fs.BoolVar(&force, "f", false, "force kill")
	fs.BoolVar(&yes, "yes", false, "skip confirmation")
	fs.BoolVar(&yes, "y", false, "skip confirmation")
	fs.BoolVar(&showHelp, "help", false, "show help")
	fs.BoolVar(&showHelp, "h", false, "show help")
	fs.BoolVar(&showVer, "version", false, "show version")
	fs.BoolVar(&showVer, "v", false, "show version")

	if err := fs.Parse(reorderFlags(args, portValueFlags)); err != nil {
		return 2
	}
	if showHelp {
		r.printUsage()
		return 0
	}
	if showVer {
		fmt.Fprintf(r.Out, "portkill v%s\n", Version)
		return 0
	}

	// Support `portkill -t 3000`, `portkill -f 3000`, or `portkill -a 3000`.
	rem := fs.Args()
	if tree || force || yes {
		return r.runKill(ctx, args)
	}
	if len(rem) > 0 {
		if _, ok := parsePortArg(rem[0]); ok {
			return r.runKill(ctx, args)
		}
		fmt.Fprintf(r.Err, "unknown command or invalid port: %q\n\n", rem[0])
		r.printUsage()
		return 2
	}

	if r.LaunchTUI == nil {
		fmt.Fprintln(r.Err, "TUI launcher not configured")
		return 1
	}
	if err := r.LaunchTUI(portFilter, includeAll); err != nil {
		fmt.Fprintf(r.Err, "portkill error: %v\n", err)
		return 1
	}
	return 0
}

func (r *Runner) runList(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	fs.SetOutput(r.Err)
	var (
		includeAll bool
		asJSON     bool
		filter     string
	)
	fs.BoolVar(&includeAll, "all", false, "include non-listening connections")
	fs.BoolVar(&includeAll, "a", false, "include non-listening connections")
	fs.BoolVar(&asJSON, "json", false, "output as JSON")
	fs.StringVar(&filter, "port", "", "filter by port or query")
	fs.StringVar(&filter, "p", "", "filter by port or query")

	if err := fs.Parse(reorderFlags(args, portValueFlags)); err != nil {
		return 2
	}
	if filter == "" && fs.NArg() > 0 {
		filter = strings.Join(fs.Args(), " ")
	}

	entries, err := r.Scanner.Scan(ctx, ports.ScanOptions{IncludeAll: includeAll})
	if err != nil {
		fmt.Fprintf(r.Err, "scan failed: %v\n", err)
		return 1
	}

	filtered := tui.FilterAndSort(entries, filter, tui.SortPort)
	if asJSON {
		enc := json.NewEncoder(r.Out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(filtered); err != nil {
			fmt.Fprintf(r.Err, "encode json: %v\n", err)
			return 1
		}
		return 0
	}

	if len(filtered) == 0 {
		fmt.Fprintln(r.Out, "No active ports found.")
		return 0
	}

	hasCPUSample := false
	for _, e := range filtered {
		if e.CPUPercent > 0 {
			hasCPUSample = true
			break
		}
	}

	fmt.Fprintf(r.Out, "%-8s %-6s %-8s %-20s %-9s %-7s %s\n", "PORT", "PROTO", "PID", "PROCESS", "MEM", "CPU", "TAG / ADDR")
	for _, e := range filtered {
		tagAddr := e.LocalAddr
		if e.Tag != "" {
			tagAddr = fmt.Sprintf("[%s] %s", e.Tag, e.LocalAddr)
		}
		cpuStr := "-"
		if hasCPUSample {
			cpuStr = fmt.Sprintf("%.1f%%", e.CPUPercent)
		}
		fmt.Fprintf(r.Out, "%-8s %-6s %-8d %-20s %-9s %-7s %s\n",
			fmt.Sprintf(":%d", e.Port),
			e.Protocol,
			e.PID,
			tui.Truncate(e.ProcessName, 20),
			tui.FormatBytes(e.MemoryRSS),
			cpuStr,
			tagAddr,
		)
	}
	return 0
}

func (r *Runner) runKill(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("kill", flag.ContinueOnError)
	fs.SetOutput(r.Err)
	var (
		portFlags  stringSliceFlag
		tree       bool
		force      bool
		yes        bool
		includeAll bool
	)
	fs.Var(&portFlags, "port", "target port to kill")
	fs.Var(&portFlags, "p", "target port to kill")
	fs.BoolVar(&tree, "tree", false, "kill process and all child processes")
	fs.BoolVar(&tree, "t", false, "kill process and all child processes")
	fs.BoolVar(&force, "force", false, "immediately force kill (SIGKILL)")
	fs.BoolVar(&force, "f", false, "immediately force kill (SIGKILL)")
	fs.BoolVar(&yes, "yes", false, "skip confirmation for system processes")
	fs.BoolVar(&yes, "y", false, "skip confirmation for system processes")
	fs.BoolVar(&includeAll, "all", false, "match non-listening connections too")
	fs.BoolVar(&includeAll, "a", false, "match non-listening connections too")

	if err := fs.Parse(reorderFlags(args, portValueFlags)); err != nil {
		return 2
	}

	rawPorts := make([]string, 0, len(portFlags)+fs.NArg())
	rawPorts = append(rawPorts, portFlags...)
	rawPorts = append(rawPorts, fs.Args()...)

	if len(rawPorts) == 0 {
		fmt.Fprintln(r.Err, "usage: portkill [kill] [-t] [-f] [-y] <port> [port...]")
		return 2
	}

	targetPorts := make(map[uint32]bool)
	orderedPorts := make([]uint32, 0, len(rawPorts))
	for _, raw := range rawPorts {
		p, ok := parsePortArg(raw)
		if !ok {
			fmt.Fprintf(r.Err, "invalid port %q (must be 1-65535)\n", raw)
			return 2
		}
		if !targetPorts[p] {
			targetPorts[p] = true
			orderedPorts = append(orderedPorts, p)
		}
	}

	entries, err := r.Scanner.Scan(ctx, ports.ScanOptions{IncludeAll: includeAll})
	if err != nil {
		fmt.Fprintf(r.Err, "scan failed: %v\n", err)
		return 1
	}

	var matched []ports.PortEntry
	seenPID := make(map[int32]bool)
	for _, e := range entries {
		if targetPorts[e.Port] && !seenPID[e.PID] {
			seenPID[e.PID] = true
			matched = append(matched, e)
		}
	}

	if len(matched) == 0 {
		portLabels := make([]string, len(orderedPorts))
		for i, p := range orderedPorts {
			portLabels[i] = fmt.Sprintf(":%d", p)
		}
		fmt.Fprintf(r.Err, "No active process found on %s\n", strings.Join(portLabels, ", "))
		return 1
	}

	var inReader *bufio.Reader
	if r.In != nil {
		inReader = bufio.NewReader(r.In)
	}
	for _, e := range matched {
		if e.IsSystem && r.Config.ConfirmOnSystem && !yes {
			fmt.Fprintf(r.Out, "⚠ %s (PID %d on :%d) is protected (%s). Kill anyway? [y/N]: ",
				e.ProcessName, e.PID, e.Port, e.SystemReason)
			if !readYes(inReader) {
				fmt.Fprintln(r.Out, "Cancelled.")
				return 0
			}
		}
	}

	mode := process.ModeGraceful
	if force {
		mode = process.ModeForce
	}
	if tree {
		mode = process.ModeTree
	}

	exitCode := 0
	for _, e := range matched {
		res := r.Killer.Kill(ctx, e.PID, mode)
		if res.Err != nil {
			fmt.Fprintf(r.Err, "✗ Failed to kill %s (PID %d) on :%d: %v\n", e.ProcessName, e.PID, e.Port, res.Err)
			exitCode = 1
			continue
		}
		extra := ""
		if tree && res.KilledCount > 1 {
			extra = fmt.Sprintf(" (+%d child)", res.KilledCount-1)
		}
		fmt.Fprintf(r.Out, "✓ Killed %s (PID %d) on :%d%s\n", e.ProcessName, e.PID, e.Port, extra)
	}
	return exitCode
}

func readYes(reader *bufio.Reader) bool {
	if reader == nil {
		return false
	}
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

func (r *Runner) printUsage() {
	fmt.Fprintln(r.Out, `PortKill — Fast terminal port & process manager

Usage:
  portkill                      Launch interactive TUI
  portkill -p 3000              Launch TUI pre-filtered to port 3000
  portkill <port> [port...]     Instantly kill process(es) listening on port(s)
  portkill kill [flags] <port>  Kill with flags (-t tree, -f force, -y yes)
  portkill ls [flags]           List active ports (-a all, --json, -p filter)
  portkill version              Show version

TUI Shortcuts:
  ↑/k, ↓/j    Navigate          /           Filter ports/processes
  x           Instant kill      X           Instant tree-kill (with children)
  space       Multi-select      l           Toggle LISTEN / ALL
  s           Cycle sort        tab/enter   Toggle process Inspector
  t           Switch theme      ?           Show all shortcuts`)
}

func parsePortArg(s string) (uint32, bool) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(s), ":")
	if trimmed == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(trimmed, 10, 32)
	if err != nil || v == 0 || v > 65535 {
		return 0, false
	}
	return uint32(v), true
}
