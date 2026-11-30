package cli

import (
	"bufio"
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

	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
	"github.com/maksym-t-dev/port-kill/internal/tui"
)

var Version = "0.3.0"

const defaultProbeTimeout = 150 * time.Millisecond

var portValueFlags = map[string]bool{
	"p":    true,
	"port": true,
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
			fmt.Fprintf(r.Out, "portkill v%s\n", Version)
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
		if (e.IsSystem || e.ContainerHost) && r.Config.ConfirmOnSystem && !yes {
			if e.IsSystem {
				fmt.Fprintf(r.Out, "⚠ %s (PID %d on :%d) is protected (%s). Kill anyway? [y/N]: ",
					e.ProcessName, e.PID, e.Port, e.SystemReason)
			} else {
				fmt.Fprintf(r.Out, "⚠ %s (PID %d on :%d) serves Docker containers (killing stops all containers). Kill anyway? [y/N]: ",
					e.ProcessName, e.PID, e.Port)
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

func (r *Runner) runWait(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	fs.SetOutput(r.Err)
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

	if err := fs.Parse(reorderFlags(args, waitValueFlags)); err != nil {
		return 2
	}
	if up && down {
		fmt.Fprintln(r.Err, "cannot specify both --up and --down")
		return 2
	}
	if timeout <= 0 || interval <= 0 {
		fmt.Fprintln(r.Err, "--timeout and --interval must be positive durations")
		return 2
	}

	rawPort, ok := resolveWaitPortArg(portFlag, fs.Args(), r.Err)
	if !ok {
		return 2
	}
	port, ok := parsePortArg(rawPort)
	if !ok {
		fmt.Fprintf(r.Err, "invalid port %q (must be 1-65535)\n", rawPort)
		return 2
	}

	wantUp := !down
	host = strings.TrimSpace(host)
	targetLabel := formatWaitTarget(host, port)

	if ctx.Err() != nil {
		if !quiet {
			fmt.Fprintf(r.Err, "Cancelled waiting for %s: %v\n", targetLabel, ctx.Err())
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
				fmt.Fprintf(r.Err, "Cancelled waiting for %s: %v\n", targetLabel, ctx.Err())
			}
			return 1
		}
		if err != nil {
			if waitCtx.Err() != nil {
				if !quiet {
					fmt.Fprintln(r.Err, waitTimeoutMessage(timeout, targetLabel, wantUp))
				}
				return 124
			}
			if !isNonFatalProbeErr(err) {
				fmt.Fprintf(r.Err, "Probe failed for %s: %v\n", targetLabel, err)
				return 1
			}
			reached = false
		}

		if reached == wantUp {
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
				fmt.Fprintf(r.Err, "Cancelled waiting for %s: %v\n", targetLabel, ctx.Err())
			}
			return 1
		case <-waitCtx.Done():
			timer.Stop()
			if ctx.Err() != nil {
				if !quiet {
					fmt.Fprintf(r.Err, "Cancelled waiting for %s: %v\n", targetLabel, ctx.Err())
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
		if isNonFatalProbeErr(err) {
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
	nonFatalCount := 0
	for range hosts {
		res := <-ch
		if res.up {
			cancel()
			return true, nil
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if isNonFatalProbeErr(res.err) {
			nonFatalCount++
			continue
		}
		if res.err != nil && !isLoopbackUnavailableErr(res.err) && fatalErr == nil {
			fatalErr = res.err
		}
	}
	if nonFatalCount == 0 && fatalErr != nil {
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

func isNonFatalProbeErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	if errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ETIMEDOUT) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNABORTED) {
		return true
	}
	// WSAECONNREFUSED(10061), WSAETIMEDOUT(10060), WSAECONNRESET(10054), WSAECONNABORTED(10053)
	if matchesWindowsErrno(err, 10061, 10060, 10054, 10053) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") || strings.Contains(msg, "actively refused")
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

func (r *Runner) printUsage() {
	fmt.Fprintln(r.Out, `PortKill — Fast terminal port & process manager

Usage:
  portkill                      Launch interactive TUI
  portkill -p 3000              Launch TUI pre-filtered to port 3000
  portkill <port> [port...]     Instantly kill process(es) listening on port(s)
  portkill kill [flags] <port>  Kill with flags (-t tree, -f force, -y yes)
  portkill ls [flags]           List active ports (-a all, --json, -p filter)
  portkill wait [flags] <port>  Wait for port up/down (--up, --down, -t, -i, --host, -q)
  portkill version              Show version

TUI Shortcuts:
  ↑/k, ↓/j    Navigate          /           Filter ports/processes
  x           Instant kill      X           Instant tree-kill (with children)
  o           Open in browser   O           Open working folder
  y           Copy URL          Y           Copy command line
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
