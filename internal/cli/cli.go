// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/buildinfo"
	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
	"github.com/maksym-t-dev/port-kill/internal/sanitize"
	"github.com/maksym-t-dev/port-kill/internal/tui"
)

const defaultProbeTimeout = 150 * time.Millisecond

var portValueFlags = map[string]bool{
	"p":    true,
	"port": true,
}

var listValueFlags = map[string]bool{
	"p":      true,
	"port":   true,
	"f":      true,
	"filter": true,
}

var waitValueFlags = map[string]bool{
	"p":        true,
	"port":     true,
	"t":        true,
	"timeout":  true,
	"i":        true,
	"interval": true,
	"host":     true,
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
	var rest []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = args[i:]
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			trimmed := strings.TrimLeft(arg, "-")
			if !strings.Contains(trimmed, "=") && valueFlags[trimmed] && i+1 < len(args) && args[i+1] != "--" {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positionals = append(positionals, arg)
	}

	out := make([]string, 0, len(flags)+len(positionals)+len(rest))
	out = append(out, flags...)
	out = append(out, positionals...)
	out = append(out, rest...)
	return out
}

func (r *Runner) parseSubcommandFlags(fs *flag.FlagSet, args []string, valueFlags map[string]bool) (int, bool) {
	var buf bytes.Buffer
	fs.SetOutput(&buf)
	err := fs.Parse(reorderFlags(args, valueFlags))
	if err == nil {
		return 0, true
	}
	if errors.Is(err, flag.ErrHelp) {
		if r.Out != nil {
			_, _ = r.Out.Write(buf.Bytes())
		}
		return 0, false
	}
	if r.Err != nil {
		_, _ = r.Err.Write(buf.Bytes())
	}
	return 2, false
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
	WaitProbe func(ctx context.Context, host string, port uint32) (bool, error)
}

// Run parses arguments and executes the corresponding mode, returning an exit code.
func (r *Runner) Run(ctx context.Context, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "help", "-h", "--help":
			r.printUsage()
			return 0
		case "version", "-v", "--version":
			r.printVersion()
			return 0
		case "ls", "list":
			return r.runList(ctx, args[1:])
		case "kill":
			return r.runKill(ctx, args[1:])
		case "wait":
			return r.runWait(ctx, args[1:])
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
		r.printVersion()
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
		fmt.Fprintf(r.Err, "unknown command or invalid port: %q\n\n", sanitize.Text(rem[0]))
		r.printUsage()
		return 2
	}

	if r.LaunchTUI == nil {
		fmt.Fprintln(r.Err, "TUI launcher not configured")
		return 1
	}
	if err := r.LaunchTUI(portFilter, includeAll); err != nil {
		fmt.Fprintf(r.Err, "portkill error: %s\n", sanitize.Text(err.Error()))
		return 1
	}
	return 0
}

func (r *Runner) runList(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	var (
		includeAll  bool
		asJSON      bool
		showSecrets bool
		filter      string
	)
	fs.BoolVar(&includeAll, "all", false, "include non-listening connections")
	fs.BoolVar(&includeAll, "a", false, "include non-listening connections")
	fs.BoolVar(&asJSON, "json", false, "output as JSON")
	fs.BoolVar(&showSecrets, "show-secrets", false, "include unmasked secrets in command lines")
	fs.StringVar(&filter, "port", "", "filter by port or query")
	fs.StringVar(&filter, "p", "", "filter by port or query")
	fs.StringVar(&filter, "filter", "", "filter by port or query")
	fs.StringVar(&filter, "f", "", "filter by port or query")

	if code, ok := r.parseSubcommandFlags(fs, args, listValueFlags); !ok {
		return code
	}
	if filter == "" && fs.NArg() > 0 {
		filter = strings.Join(fs.Args(), " ")
	}

	entries, err := r.Scanner.Scan(ctx, ports.ScanOptions{IncludeAll: includeAll})
	if err != nil {
		fmt.Fprintf(r.Err, "scan failed: %s\n", sanitize.Text(err.Error()))
		return 1
	}

	prepared := sanitizeListEntries(entries, showSecrets, !asJSON)
	filtered := tui.FilterAndSort(prepared, filter, tui.SortPort)
	if asJSON {
		enc := json.NewEncoder(r.Out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(filtered); err != nil {
			fmt.Fprintf(r.Err, "encode json: %s\n", sanitize.Text(err.Error()))
			return 1
		}
		return 0
	}

	if len(filtered) == 0 {
		trimmedFilter := strings.TrimSpace(filter)
		switch {
		case trimmedFilter != "" && !includeAll:
			if port, ok := ports.ParseSearchPort(trimmedFilter); ok {
				fmt.Fprintf(r.Out, "No listening processes found on :%d (try 'portkill ls -a -p %d').\n", port, port)
			} else {
				fmt.Fprintf(r.Out, "No active listening ports matched %q (try 'portkill ls -a' or ':port').\n", sanitize.Text(trimmedFilter))
			}
		case trimmedFilter != "" && includeAll:
			fmt.Fprintf(r.Out, "No sockets matched %q.\n", sanitize.Text(trimmedFilter))
		default:
			fmt.Fprintln(r.Out, "No active ports found.")
		}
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

func sanitizeListEntries(entries []ports.PortEntry, showSecrets, stripANSI bool) []ports.PortEntry {
	out := make([]ports.PortEntry, len(entries))
	copy(out, entries)
	for i := range out {
		if !showSecrets {
			out[i].Cmdline = sanitize.MaskSecrets(out[i].Cmdline)
		}
		if stripANSI {
			out[i].Protocol = ports.Protocol(sanitize.Text(string(out[i].Protocol)))
			out[i].Family = sanitize.Text(out[i].Family)
			out[i].LocalAddr = sanitize.Text(out[i].LocalAddr)
			out[i].RemoteAddr = sanitize.Text(out[i].RemoteAddr)
			out[i].Status = sanitize.Text(out[i].Status)
			out[i].ParentName = sanitize.Text(out[i].ParentName)
			out[i].ProcessName = sanitize.Text(out[i].ProcessName)
			out[i].Cmdline = sanitize.Text(out[i].Cmdline)
			out[i].Exe = sanitize.Text(out[i].Exe)
			out[i].Cwd = sanitize.Text(out[i].Cwd)
			out[i].Username = sanitize.Text(out[i].Username)
			out[i].Tag = sanitize.Text(out[i].Tag)
			out[i].SystemReason = sanitize.Text(out[i].SystemReason)
			out[i].ContainerID = sanitize.Text(out[i].ContainerID)
			out[i].ContainerName = sanitize.Text(out[i].ContainerName)
			out[i].ContainerImage = sanitize.Text(out[i].ContainerImage)
		}
	}
	return out
}

func (r *Runner) runKill(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("kill", flag.ContinueOnError)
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

	if code, ok := r.parseSubcommandFlags(fs, args, portValueFlags); !ok {
		return code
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
			fmt.Fprintf(r.Err, "invalid port %q (must be 1-65535)\n", sanitize.Text(raw))
			return 2
		}
		if !targetPorts[p] {
			targetPorts[p] = true
			orderedPorts = append(orderedPorts, p)
		}
	}

	entries, err := r.Scanner.Scan(ctx, ports.ScanOptions{IncludeAll: includeAll})
	if err != nil {
		fmt.Fprintf(r.Err, "scan failed: %s\n", sanitize.Text(err.Error()))
		return 1
	}

	var matched []ports.PortEntry
	idxByPID := make(map[int32]int)
	for _, e := range entries {
		if !targetPorts[e.Port] {
			continue
		}
		if idx, exists := idxByPID[e.PID]; exists {
			cur := &matched[idx]
			cur.IsSystem = cur.IsSystem || e.IsSystem
			cur.ContainerHost = cur.ContainerHost || e.ContainerHost
			cur.AccessDenied = cur.AccessDenied || e.AccessDenied
			if cur.SystemReason == "" && e.SystemReason != "" {
				cur.SystemReason = e.SystemReason
			}
			if cur.CreateTime <= 0 && e.CreateTime > 0 {
				cur.CreateTime = e.CreateTime
			}
			continue
		}
		idxByPID[e.PID] = len(matched)
		matched = append(matched, e)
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
		if (e.IsSystem || e.ContainerHost) && r.Config.ConfirmOnSystem && !yes {
			procName := sanitize.Text(e.ProcessName)
			sysReason := sanitize.Text(e.SystemReason)
			if e.IsSystem {
				fmt.Fprintf(r.Out, "⚠ %s (PID %d on :%d) is protected (%s). Kill anyway? [y/N]: ",
					procName, e.PID, e.Port, sysReason)
			} else {
				fmt.Fprintf(r.Out, "⚠ %s (PID %d on :%d) serves Docker containers (killing stops all containers). Kill anyway? [y/N]: ",
					procName, e.PID, e.Port)
			}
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
		procName := sanitize.Text(e.ProcessName)
		var res process.KillResult
		if sk, ok := r.Killer.(process.SafeKiller); ok {
			res = sk.KillWithOptions(ctx, e.PID, process.KillOptions{
				Mode:               mode,
				ExpectedCreateTime: e.CreateTime,
			})
		} else {
			res = r.Killer.Kill(ctx, e.PID, mode)
		}
		if res.Err != nil {
			fmt.Fprintf(r.Err, "✗ Failed to kill %s (PID %d) on :%d: %s\n", procName, e.PID, e.Port, sanitize.Text(res.Err.Error()))
			exitCode = 1
			continue
		}
		extra := ""
		if tree && res.KilledCount > 1 {
			extra = fmt.Sprintf(" (+%d child)", res.KilledCount-1)
		}
		fmt.Fprintf(r.Out, "✓ Killed %s (PID %d) on :%d%s\n", procName, e.PID, e.Port, extra)
	}
	return exitCode
}

func (r *Runner) runWait(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	var (
		up       bool
		down     bool
		timeout  time.Duration
		interval time.Duration
		host     string
		portFlag string
		quiet    bool
	)
	fs.BoolVar(&up, "up", false, "wait until port accepts connections (default)")
	fs.BoolVar(&down, "down", false, "wait until port stops accepting connections")
	fs.DurationVar(&timeout, "timeout", 30*time.Second, "maximum time to wait")
	fs.DurationVar(&timeout, "t", 30*time.Second, "maximum time to wait")
	fs.DurationVar(&interval, "interval", 250*time.Millisecond, "probe polling interval")
	fs.DurationVar(&interval, "i", 250*time.Millisecond, "probe polling interval")
	fs.StringVar(&host, "host", "", "target host to probe (defaults to 127.0.0.1 and ::1)")
	fs.StringVar(&portFlag, "port", "", "target port to wait on")
	fs.StringVar(&portFlag, "p", "", "target port to wait on")
	fs.BoolVar(&quiet, "quiet", false, "suppress status and timeout output")
	fs.BoolVar(&quiet, "q", false, "suppress status and timeout output")

	if code, ok := r.parseSubcommandFlags(fs, args, waitValueFlags); !ok {
		return code
	}
	if up && down {
		fmt.Fprintln(r.Err, "cannot specify both --up and --down")
		return 2
	}
	if timeout <= 0 || interval <= 0 {
		fmt.Fprintln(r.Err, "--timeout and --interval must be positive durations")
		return 2
	}
	if interval < time.Millisecond {
		interval = time.Millisecond
	}

	rawPort, ok := resolveWaitPortArg(portFlag, fs.Args(), r.Err)
	if !ok {
		return 2
	}
	port, ok := parsePortArg(rawPort)
	if !ok {
		fmt.Fprintf(r.Err, "invalid port %q (must be 1-65535)\n", sanitize.Text(rawPort))
		return 2
	}

	wantUp := !down
	host = strings.TrimSpace(host)
	targetLabel := sanitize.Text(formatWaitTarget(host, port))

	if ctx.Err() != nil {
		if !quiet {
			fmt.Fprintf(r.Err, "Cancelled waiting for %s: %s\n", targetLabel, sanitize.Text(ctx.Err().Error()))
		}
		return 1
	}

	probe := r.WaitProbe
	if probe == nil {
		probe = defaultTCPProbe
	}

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		reached, err := probe(waitCtx, host, port)
		if ctx.Err() != nil {
			if !quiet {
				fmt.Fprintf(r.Err, "Cancelled waiting for %s: %s\n", targetLabel, sanitize.Text(ctx.Err().Error()))
			}
			return 1
		}

		confirmedDown := false
		if err != nil {
			if waitCtx.Err() != nil {
				if !quiet {
					fmt.Fprintln(r.Err, waitTimeoutMessage(timeout, targetLabel, wantUp))
				}
				return 124
			}
			if !isNonFatalProbeErr(err) {
				fmt.Fprintf(r.Err, "Probe failed for %s: %s\n", targetLabel, sanitize.Text(err.Error()))
				return 1
			}
			if !wantUp && isConnRefusedErr(err) {
				confirmedDown = true
			}
			reached = false
		} else if !reached {
			confirmedDown = true
		}

		if (wantUp && reached) || (!wantUp && confirmedDown) {
			if !quiet {
				if wantUp {
					fmt.Fprintf(r.Out, "✓ Port %s is up\n", targetLabel)
				} else {
					fmt.Fprintf(r.Out, "✓ Port %s is down\n", targetLabel)
				}
			}
			return 0
		}

		if waitCtx.Err() != nil {
			if !quiet {
				fmt.Fprintln(r.Err, waitTimeoutMessage(timeout, targetLabel, wantUp))
			}
			return 124
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			if !quiet {
				fmt.Fprintf(r.Err, "Cancelled waiting for %s: %s\n", targetLabel, sanitize.Text(ctx.Err().Error()))
			}
			return 1
		case <-waitCtx.Done():
			timer.Stop()
			if ctx.Err() != nil {
				if !quiet {
					fmt.Fprintf(r.Err, "Cancelled waiting for %s: %s\n", targetLabel, sanitize.Text(ctx.Err().Error()))
				}
				return 1
			}
			if !quiet {
				fmt.Fprintln(r.Err, waitTimeoutMessage(timeout, targetLabel, wantUp))
			}
			return 124
		case <-timer.C:
		}
	}
}

func resolveWaitPortArg(portFlag string, positional []string, errOut io.Writer) (string, bool) {
	portFlag = strings.TrimSpace(portFlag)
	if portFlag != "" && len(positional) > 0 {
		fmt.Fprintln(errOut, "specify the target port either with -p/--port or as a positional argument, not both")
		return "", false
	}
	if len(positional) > 1 {
		fmt.Fprintln(errOut, "usage: portkill wait [flags] <port>")
		return "", false
	}
	if portFlag != "" {
		return portFlag, true
	}
	if len(positional) == 1 {
		return positional[0], true
	}
	fmt.Fprintln(errOut, "usage: portkill wait [flags] <port>")
	return "", false
}

func formatWaitTarget(host string, port uint32) string {
	if host == "" {
		return fmt.Sprintf(":%d", port)
	}
	unbracketed := strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	return net.JoinHostPort(unbracketed, strconv.FormatUint(uint64(port), 10))
}

func waitTimeoutMessage(timeout time.Duration, target string, wantUp bool) string {
	if wantUp {
		return fmt.Sprintf("Timed out after %s waiting for %s to come up", timeout, target)
	}
	return fmt.Sprintf("Timed out after %s waiting for %s to go down", timeout, target)
}

func defaultTCPProbe(ctx context.Context, host string, port uint32) (bool, error) {
	trimmed := strings.TrimSpace(host)
	portStr := strconv.FormatUint(uint64(port), 10)

	if trimmed != "" {
		unbracketed := strings.TrimPrefix(strings.TrimSuffix(trimmed, "]"), "[")
		up, err := probeTCPHost(ctx, unbracketed, portStr, defaultProbeTimeout)
		if up {
			return true, nil
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if isConnRefusedErr(err) {
			return false, nil
		}
		return false, err
	}

	hosts := []string{"127.0.0.1", "::1"}
	probeCtx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
	defer cancel()

	type probeResult struct {
		up  bool
		err error
	}
	ch := make(chan probeResult, len(hosts))
	for _, h := range hosts {
		go func(target string) {
			up, err := probeTCPHost(probeCtx, target, portStr, defaultProbeTimeout)
			ch <- probeResult{up: up, err: err}
		}(h)
	}

	var fatalErr error
	var transientErr error
	refusedCount := 0
	for range hosts {
		res := <-ch
		if res.up {
			cancel()
			return true, nil
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if isConnRefusedErr(res.err) {
			refusedCount++
			continue
		}
		if isNonFatalProbeErr(res.err) {
			if transientErr == nil {
				transientErr = res.err
			}
			continue
		}
		if res.err != nil && !isLoopbackUnavailableErr(res.err) && fatalErr == nil {
			fatalErr = res.err
		}
	}
	if transientErr != nil {
		return false, transientErr
	}
	if refusedCount == 0 && fatalErr != nil {
		return false, fatalErr
	}
	return false, nil
}

func probeTCPHost(ctx context.Context, host, portStr string, timeout time.Duration) (bool, error) {
	dialer := net.Dialer{Timeout: timeout}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := dialer.DialContext(probeCtx, "tcp", net.JoinHostPort(host, portStr))
	if err == nil {
		_ = conn.Close()
		return true, nil
	}
	return false, err
}

func isConnRefusedErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	// WSAECONNREFUSED(10061)
	if matchesWindowsErrno(err, 10061) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") || strings.Contains(msg, "actively refused")
}

func isNonFatalProbeErr(err error) bool {
	if err == nil {
		return false
	}
	if isConnRefusedErr(err) {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	if errors.Is(err, syscall.ETIMEDOUT) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	// WSAETIMEDOUT(10060), WSAECONNRESET(10054), WSAECONNABORTED(10053)
	return matchesWindowsErrno(err, 10060, 10054, 10053)
}

func isLoopbackUnavailableErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EADDRNOTAVAIL) ||
		errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.EAFNOSUPPORT) {
		return true
	}
	// WSAEADDRNOTAVAIL(10049), WSAENETUNREACH(10051), WSAEHOSTUNREACH(10065), WSAEAFNOSUPPORT(10047)
	return matchesWindowsErrno(err, 10049, 10051, 10065, 10047)
}

func matchesWindowsErrno(err error, codes ...syscall.Errno) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	for _, code := range codes {
		if errno == code {
			return true
		}
	}
	return false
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

func (r *Runner) printVersion() {
	fmt.Fprintln(r.Out, buildinfo.VersionText("portkill"))
}

func (r *Runner) printUsage() {
	fmt.Fprintf(r.Out, `PortKill — Fast terminal port & process manager

Usage:
  portkill                      Launch interactive TUI
  portkill -p 3000              Launch TUI pre-filtered to port 3000
  portkill <port> [port...]     Instantly kill process(es) listening on port(s)
  portkill kill [flags] <port>  Kill with flags (-t tree, -f force, -y yes)
  portkill ls [flags]           List active ports (-a all, --json, -p/-f filter, --show-secrets)
                                Filter syntax: :3000, port:, pid:, proc:, tag:, cmd:, addr:, container:
  portkill wait [flags] <port>  Wait for port up/down (--up, --down, -t, -i, --host, -q)
  portkill version              Show version

TUI Shortcuts:
  ↑/k, ↓/j    Navigate          /           Filter ports/processes
  x           Instant kill      X           Instant tree-kill (with children)
  o           Open in browser   O           Open working folder
  y           Copy URL          Y           Copy command line
  space       Multi-select      l           Toggle LISTEN / ALL
  s           Cycle sort        tab/enter   Toggle process Inspector
  t           Switch theme      ?           Show all shortcuts

License: %s • %s
`, buildinfo.License, buildinfo.SourceURL)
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
