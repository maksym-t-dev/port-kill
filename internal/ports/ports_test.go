// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package ports

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/testutil"
	gonet "github.com/shirou/gopsutil/v4/net"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		name     string
		port     uint32
		proc     string
		cmd      string
		isSystem bool
		wantTag  string
		wantCat  Category
	}{
		{
			name:    "nextjs from cmdline",
			port:    3000,
			proc:    "node.exe",
			cmd:     `node D:\app\node_modules\.bin\next dev -p 3000`,
			wantTag: "Next.js",
			wantCat: CategoryWeb,
		},
		{
			name:    "nextjs next-server process title",
			port:    3000,
			proc:    "node",
			cmd:     "next-server (v14.2.0)",
			wantTag: "Next.js",
			wantCat: CategoryWeb,
		},
		{
			name:    "vite from cmdline",
			port:    5173,
			proc:    "node",
			cmd:     "node /srv/node_modules/.bin/vite",
			wantTag: "Vite",
			wantCat: CategoryWeb,
		},
		{
			name:    "vite from quoted windows path",
			port:    5173,
			proc:    "node.exe",
			cmd:     `"C:\Program Files\nodejs\node.exe" "C:\My App\node_modules\.bin\vite.cmd" --host`,
			wantTag: "Vite",
			wantCat: CategoryWeb,
		},
		{
			name:    "django manage.py from cmdline",
			port:    8000,
			proc:    "python3",
			cmd:     "python3 /srv/app/manage.py runserver 0.0.0.0:8000",
			wantTag: "Django",
			wantCat: CategoryWeb,
		},
		{
			name:    "angular scoped package from cmdline",
			port:    4200,
			proc:    "node",
			cmd:     "node /app/node_modules/@angular/cli/bin/ng.js serve",
			wantTag: "Angular",
			wantCat: CategoryWeb,
		},
		{
			name:    "postgres by process",
			port:    5432,
			proc:    "postgres.exe",
			cmd:     "",
			wantTag: "Postgres",
			wantCat: CategoryDB,
		},
		{
			name:    "bun binary exact match",
			port:    4567,
			proc:    "bun.exe",
			cmd:     "bun run server.ts",
			wantTag: "Bun",
			wantCat: CategoryRuntime,
		},
		{
			name:    "vscode binary exact match",
			port:    4567,
			proc:    "Code.exe",
			cmd:     `"C:\Program Files\Microsoft VS Code\Code.exe"`,
			wantTag: "VS Code",
			wantCat: CategoryOther,
		},
		{
			name:    "versioned python binary",
			port:    4567,
			proc:    "python3.12",
			cmd:     "python3.12 server.py",
			wantTag: "Python",
			wantCat: CategoryRuntime,
		},
		{
			name:     "system process overrides",
			port:     445,
			proc:     "System",
			cmd:      "",
			isSystem: true,
			wantTag:  "System",
			wantCat:  CategorySystem,
		},
		{
			name:    "fallback by known dev port",
			port:    8080,
			proc:    "my-server",
			cmd:     "./my-server",
			wantTag: "HTTP Alt",
			wantCat: CategoryWeb,
		},
		// False-positive regression cases:
		{
			name:    "nextcloud must not match next",
			port:    4567,
			proc:    "nextcloud.exe",
			cmd:     `C:\Program Files\Nextcloud\nextcloud.exe --background`,
			wantTag: "",
			wantCat: CategoryOther,
		},
		{
			name:    "next-gen must not match next",
			port:    4567,
			proc:    "node",
			cmd:     "node /srv/next-gen/server.js --next-page 2",
			wantTag: "Node.js",
			wantCat: CategoryRuntime,
		},
		{
			name:    "invite must not match vite",
			port:    4567,
			proc:    "invite-service",
			cmd:     "/opt/invite-service/invite --invite-url https://example.com",
			wantTag: "",
			wantCat: CategoryOther,
		},
		{
			name:    "codec must not match code",
			port:    4567,
			proc:    "codec.exe",
			cmd:     "codec.exe --encode",
			wantTag: "",
			wantCat: CategoryOther,
		},
		{
			name:    "barcode must not match code",
			port:    4567,
			proc:    "barcode",
			cmd:     "/usr/bin/barcode --serve",
			wantTag: "",
			wantCat: CategoryOther,
		},
		{
			name:    "xcode must not match code",
			port:    4567,
			proc:    "Xcode",
			cmd:     "/Applications/Xcode.app/Contents/MacOS/Xcode",
			wantTag: "",
			wantCat: CategoryOther,
		},
		{
			name:    "bundle must not match bun",
			port:    4567,
			proc:    "bundle",
			cmd:     "bundle exec puma",
			wantTag: "",
			wantCat: CategoryOther,
		},
		{
			name:    "ubuntu must not match bun",
			port:    4567,
			proc:    "ubuntu-daemon",
			cmd:     "/usr/bin/ubuntu-daemon --listen",
			wantTag: "",
			wantCat: CategoryOther,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tag, cat := Classify(tc.port, tc.proc, tc.cmd, tc.isSystem)
			if tag != tc.wantTag || cat != tc.wantCat {
				t.Fatalf("Classify(%d, %q, %q, %v) = (%q, %q), want (%q, %q)",
					tc.port, tc.proc, tc.cmd, tc.isSystem, tag, cat, tc.wantTag, tc.wantCat)
			}
		})
	}
}

func TestAssessSafety(t *testing.T) {
	if sys, _ := AssessSafety(0, "System Idle", false); !sys {
		t.Fatal("expected PID 0 to be flagged as system")
	}
	if sys, reason := AssessSafety(int32(os.Getpid()), "portkill", false); !sys || reason != "PortKill (self)" {
		t.Fatalf("expected self PID to be flagged as protected with reason %q, got sys=%v reason=%q", "PortKill (self)", sys, reason)
	}
	if sys, reason := AssessSafety(testutil.SafePID(1), "node.exe", true); !sys || reason == "PortKill (self)" {
		t.Fatalf("expected accessDenied=true to be flagged as protected, got sys=%v reason=%q", sys, reason)
	}
	if sys, reason := AssessSafety(testutil.SafePID(2), "node.exe", false); sys {
		t.Fatalf("expected normal dev process not to be system, got reason=%q", reason)
	}
}

func TestAssessSafetyCoreProcesses(t *testing.T) {
	winProcs := []string{
		"Registry",
		"MsMpEng.exe",
		"sihost.exe",
		"taskhostw.exe",
		"fontdrvhost.exe",
		"Memory Compression",
		"spoolsv.exe",
		"WUDFHost.exe",
		"vmmem",
		"vmmemwsl",
		"conhost.exe",
		"wmiprvse.exe",
		`C:\Windows\System32\svchost.exe`,
		"lsass.exe",
		"trustedinstaller.exe",
		"wslservice.exe",
	}
	winPID := testutil.SafePID(3)
	for _, proc := range winProcs {
		if sys, reason := assessSafetyForOS("windows", winPID, proc, "", false); !sys || reason == "" || reason == "PortKill (self)" {
			t.Errorf("expected Windows core process %q to be protected, got sys=%v reason=%q", proc, sys, reason)
		}
	}
	if sys, _ := assessSafetyForOS("windows", 4, "anything", "", false); !sys {
		t.Error("expected Windows PID 4 to be protected")
	}

	unixProcs := []string{
		"WindowServer",
		"loginwindow",
		"ControlCenter",
		"identityservicesd",
		"rapportd",
		"sharingd",
		"dbus-daemon",
		"mDNSResponder",
		"systemd-journald",
		"systemd-udevd",
		"kernel_task",
		"containerd",
		"Xorg",
		"Xwayland",
		"pipewire",
		"/sbin/init",
		"/usr/lib/systemd/systemd",
		"tccd",
		"syspolicyd",
		"endpointsecurityd",
	}
	unixPID := testutil.SafePID(4)
	for _, proc := range unixProcs {
		if sys, reason := assessSafetyForOS("darwin", unixPID, proc, "", false); !sys || reason == "" || reason == "PortKill (self)" {
			t.Errorf("expected Unix/macOS core process %q to be protected, got sys=%v reason=%q", proc, sys, reason)
		}
	}
	for _, sysExe := range []string{
		"/System/Library/CoreServices/ControlCenter.app/Contents/MacOS/ControlCenter",
		"/system/library/CoreServices/ControlCenter.app/Contents/MacOS/ControlCenter",
		"/System/Applications/Safari.app/Contents/MacOS/Safari",
		"/System/Cryptexes/App/usr/bin/helper",
		"/System/Library/PrivateFrameworks/ReplicatorCore.framework/Support/replicatord",
		"/System/Volumes/Preboot/Cryptexes/OS/System/Library/Frameworks/WebKit.framework/Versions/A/XPCServices/com.apple.WebKit.Networking.xpc/Contents/MacOS/com.apple.WebKit.Networking",
		"/usr/libexec/rapportd",
		"/usr/sbin/mDNSResponder",
	} {
		if sys, reason := assessSafetyForOS("darwin", unixPID, "custom-apple-helper", sysExe, false); !sys || reason == "" {
			t.Errorf("expected macOS system path %q to be protected, got sys=%v reason=%q", sysExe, sys, reason)
		}
	}
	for _, userExe := range []string{
		"/opt/homebrew/bin/node",
		"/usr/bin/python3",
		"/Applications/Docker.app/Contents/MacOS/Docker",
		"/System/Library/../tmp/foo",
		"/System/Library/../../Users/dev/bin/app",
	} {
		if sys, reason := assessSafetyForOS("darwin", unixPID, "node", userExe, false); sys {
			t.Errorf("expected user executable %q not to be protected, got reason=%q", userExe, reason)
		}
	}
	if sys, _ := assessSafetyForOS("linux", 1, "anything", "", false); !sys {
		t.Error("expected Unix PID 1 to be protected")
	}
	if !IsContainerHostName(`C:\Program Files\Docker\Docker\resources\com.docker.backend.exe`) {
		t.Error("expected com.docker.backend.exe path to match IsContainerHostName")
	}
	if IsContainerHostName("vpnkit") || IsContainerHostName("docker-proxy") {
		t.Error("vpnkit/docker-proxy must not match IsContainerHostName")
	}
	for _, runtimeName := range []string{"orbstack", "podman", "limactl", "colima", "gvproxy", "rootlesskit"} {
		if !IsContainerHostName(runtimeName) {
			t.Errorf("expected %q to match IsContainerHostName", runtimeName)
		}
	}
}

func TestDetectAccessDenied(t *testing.T) {
	tests := []struct {
		name    string
		ctErr   error
		nameErr error
		cmdErr  error
		exeErr  error
		cmdline string
		exe     string
		want    bool
	}{
		{
			name:  "createTime access is denied",
			ctErr: errors.New("Access is denied."),
			want:  true,
		},
		{
			name:   "cmdline access is denied even when name succeeds",
			cmdErr: errors.New("Access is denied."),
			exe:    `C:\Windows\System32\svchost.exe`,
			want:   true,
		},
		{
			name:    "exe os.ErrPermission even when name succeeds",
			exeErr:  os.ErrPermission,
			cmdline: "some-daemon",
			want:    true,
		},
		{
			name:   "cmdline operation not permitted",
			cmdErr: errors.New("operation not permitted"),
			want:   true,
		},
		{
			name:    "normal process with empty cmdline and no errors is not accessDenied",
			cmdline: "",
			exe:     "",
			want:    false,
		},
		{
			name:   "non-permission cmdline error with valid name is not accessDenied",
			cmdErr: errors.New("not implemented"),
			want:   false,
		},
		{
			name:    "name and cmdline both fail falls back to accessDenied",
			nameErr: errors.New("lookup failed"),
			cmdErr:  errors.New("lookup failed"),
			want:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectAccessDenied(tc.ctErr, tc.nameErr, tc.cmdErr, tc.exeErr, tc.cmdline, tc.exe); got != tc.want {
				t.Fatalf("detectAccessDenied() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNormalizeSocketStatusUDP(t *testing.T) {
	tests := []struct {
		name      string
		proto     Protocol
		rawStatus string
		raddr     gonet.Addr
		want      string
	}{
		{
			name:      "udp empty status with empty remote is LISTEN",
			proto:     ProtoUDP,
			rawStatus: "",
			raddr:     gonet.Addr{IP: "", Port: 0},
			want:      "LISTEN",
		},
		{
			name:      "udp empty status with wildcard IPv4 remote is LISTEN",
			proto:     ProtoUDP,
			rawStatus: "",
			raddr:     gonet.Addr{IP: "0.0.0.0", Port: 0},
			want:      "LISTEN",
		},
		{
			name:      "udp NONE status with wildcard IPv6 remote is LISTEN",
			proto:     ProtoUDP,
			rawStatus: "NONE",
			raddr:     gonet.Addr{IP: "::", Port: 0},
			want:      "LISTEN",
		},
		{
			name:      "udp empty status with remote IP and port is CONNECTED",
			proto:     ProtoUDP,
			rawStatus: "",
			raddr:     gonet.Addr{IP: "8.8.8.8", Port: 53},
			want:      "CONNECTED",
		},
		{
			name:      "udp empty status with remote port only is CONNECTED",
			proto:     ProtoUDP,
			rawStatus: "",
			raddr:     gonet.Addr{IP: "0.0.0.0", Port: 443},
			want:      "CONNECTED",
		},
		{
			name:      "udp empty status with non-wildcard remote IP is CONNECTED",
			proto:     ProtoUDP,
			rawStatus: "",
			raddr:     gonet.Addr{IP: "10.0.0.1", Port: 0},
			want:      "CONNECTED",
		},
		{
			name:      "tcp status is preserved",
			proto:     ProtoTCP,
			rawStatus: "ESTABLISHED",
			raddr:     gonet.Addr{IP: "127.0.0.1", Port: 5432},
			want:      "ESTABLISHED",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeSocketStatus(tc.proto, tc.rawStatus, tc.raddr); got != tc.want {
				t.Fatalf("normalizeSocketStatus(%s, %q, %+v) = %q, want %q",
					tc.proto, tc.rawStatus, tc.raddr, got, tc.want)
			}
		})
	}
}

func TestCollectDescendantPIDsRecursiveAndCycleSafe(t *testing.T) {
	t.Run("recursive subtree count", func(t *testing.T) {
		tree := map[int32][]int32{
			100: {200, 201},
			200: {300, 301},
			301: {400},
		}
		got := collectDescendantPIDs(100, tree)
		if len(got) != 5 {
			t.Fatalf("expected 5 descendants, got %d (%v)", len(got), got)
		}
	})

	t.Run("cycle protection", func(t *testing.T) {
		tree := map[int32][]int32{
			100: {100, 200, 200},
			200: {300, 100},
			300: {200, 0, -5},
		}
		got := collectDescendantPIDs(100, tree)
		if len(got) != 2 {
			t.Fatalf("expected 2 unique descendants despite cycles, got %d (%v)", len(got), got)
		}
	})

	t.Run("no children", func(t *testing.T) {
		got := collectDescendantPIDs(999, map[int32][]int32{})
		if len(got) != 0 {
			t.Fatalf("expected 0 descendants, got %d (%v)", len(got), got)
		}
	})
}

func TestPortEntryMatchesQuery(t *testing.T) {
	entry := PortEntry{
		Port:        3000,
		PID:         18420,
		ProcessName: "node.exe",
		Tag:         "Next.js",
		Cmdline:     "node next dev -p 3000",
		LocalAddr:   "127.0.0.1",
	}

	for _, q := range []string{"", "3000", ":3000", "next", "NODE", "18420", "127.0"} {
		if !entry.MatchesQuery(q) {
			t.Errorf("expected MatchesQuery(%q) to be true", q)
		}
	}
	if entry.MatchesQuery("postgres") {
		t.Error("expected MatchesQuery(\"postgres\") to be false")
	}
}

func TestGopsutilScannerDetectsLocalListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	targetPort := uint32(tcpAddr.Port)
	selfPID := int32(os.Getpid())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rawConns, rawErr := gonet.ConnectionsWithContext(ctx, "inet")
	if rawErr != nil {
		t.Fatalf("gopsutil ConnectionsWithContext failed: %v", rawErr)
	}
	if len(rawConns) == 0 {
		t.Skip("skipping: gopsutil returned 0 network connections despite active local listener (restricted Windows sandbox)")
	}

	scanner := NewScanner()
	entries, err := scanner.Scan(ctx, ScanOptions{IncludeAll: false})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	found := false
	for _, e := range entries {
		if e.Port == targetPort && e.PID == selfPID && e.Protocol == ProtoTCP {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected scanner to detect listener on 127.0.0.1:%d (PID %d), got %d entries",
			targetPort, selfPID, len(entries))
	}
}

func matchQueryEntries() map[string]PortEntry {
	return map[string]PortEntry{
		"A": {Port: 3000, PID: 18420, ProcessName: "node.exe", Tag: "Next.js", Cmdline: "node next dev -p 3000", LocalAddr: "127.0.0.1"},
		"B": {Port: 30001, PID: 4100, ProcessName: "node.exe", LocalAddr: "127.0.0.1"},
		"C": {Port: 5173, PID: 13000, ProcessName: "vite", Cmdline: "node vite --proxy http://localhost:3000", LocalAddr: "0.0.0.0"},
		"D": {Port: 8080, PID: 3000, ProcessName: "python", Cmdline: "python -m http.server", LocalAddr: "127.0.0.1"},
		"E": {Port: 5432, PID: 7000, ProcessName: "com.docker.backend.exe", ContainerName: "pg", ContainerImage: "postgres:16-alpine", ContainerID: "abc123def456", LocalAddr: "127.0.0.1"},
	}
}

func TestPortEntryMatchQueryRanked(t *testing.T) {
	entries := matchQueryEntries()
	none := MatchResult{}
	r := func(tier int, f MatchField) MatchResult { return MatchResult{Matched: true, Tier: tier, Field: f} }
	all0 := r(0, MatchNone)

	tests := []struct {
		query string
		want  map[string]MatchResult // missing key => expect no match
	}{
		{":3000", map[string]MatchResult{"A": r(1, MatchPortExact), "B": r(2, MatchPortPref)}},
		{"port:3000", map[string]MatchResult{"A": r(1, MatchPortExact), "B": r(2, MatchPortPref)}},
		{":300", map[string]MatchResult{"A": r(2, MatchPortPref), "B": r(2, MatchPortPref)}},
		{":", map[string]MatchResult{"A": all0, "B": all0, "C": all0, "D": all0, "E": all0}},
		{"port:", map[string]MatchResult{"A": all0, "B": all0, "C": all0, "D": all0, "E": all0}},
		{"3000", map[string]MatchResult{"A": r(1, MatchPortExact), "B": r(2, MatchPortPref), "C": r(4, MatchPID), "D": r(4, MatchPID)}},
		{"pid:3000", map[string]MatchResult{"D": r(4, MatchPID)}},
		{"pid:abc", map[string]MatchResult{}},
		{"proc:node", map[string]MatchResult{"A": r(3, MatchProcess), "B": r(3, MatchProcess)}},
		{"proc:vite", map[string]MatchResult{"C": r(3, MatchProcess)}},
		{"cmd:proxy", map[string]MatchResult{"C": r(5, MatchCmdline)}},
		{"tag:next", map[string]MatchResult{"A": r(3, MatchTag)}},
		{"addr:127", map[string]MatchResult{"A": r(5, MatchAddr), "B": r(5, MatchAddr), "D": r(5, MatchAddr), "E": r(5, MatchAddr)}},
		{"container:postgres", map[string]MatchResult{"E": r(3, MatchContainer)}},
		{"127.0.0.1:3000", map[string]MatchResult{"A": r(1, MatchPortExact)}},
		{"localhost:3000", map[string]MatchResult{"A": r(1, MatchPortExact)}},
		{"*:5173", map[string]MatchResult{"C": r(1, MatchPortExact)}},
		{"postgres:16", map[string]MatchResult{"E": r(3, MatchContainer)}},
		{"mongo:7", map[string]MatchResult{}},
		{"vite", map[string]MatchResult{"C": r(3, MatchProcess)}},
		{"next", map[string]MatchResult{"A": r(3, MatchTag)}},
		{"18420", map[string]MatchResult{"A": r(4, MatchPID)}},
		{"127.0", map[string]MatchResult{"A": r(5, MatchAddr), "B": r(5, MatchAddr), "D": r(5, MatchAddr), "E": r(5, MatchAddr)}},
		{"  NODE ", map[string]MatchResult{"A": r(3, MatchProcess), "B": r(3, MatchProcess), "C": r(5, MatchCmdline)}},
		{"abc123", map[string]MatchResult{"E": r(5, MatchContainer)}},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			for name, entry := range entries {
				want, ok := tt.want[name]
				if !ok {
					want = none
				}
				got := entry.MatchQuery(tt.query)
				if got != want {
					t.Errorf("entry %s MatchQuery(%q) = %+v, want %+v", name, tt.query, got, want)
				}
				if entry.MatchesQuery(tt.query) != got.Matched {
					t.Errorf("entry %s MatchesQuery(%q) disagrees with MatchQuery", name, tt.query)
				}
			}
		})
	}
}

func TestParseSearchPort(t *testing.T) {
	tests := []struct {
		query string
		port  uint32
		ok    bool
	}{
		{":3000", 3000, true},
		{"port:8080", 8080, true},
		{"PORT:8080", 8080, true},
		{" 3000 ", 3000, true},
		{"3000", 3000, true},
		{"65535", 65535, true},
		{"0", 0, false},
		{"70000", 0, false},
		{"abc", 0, false},
		{":abc", 0, false},
		{"pid:1", 0, false},
		{"", 0, false},
	}
	for _, tt := range tests {
		port, ok := ParseSearchPort(tt.query)
		if port != tt.port || ok != tt.ok {
			t.Errorf("ParseSearchPort(%q) = (%d, %v), want (%d, %v)", tt.query, port, ok, tt.port, tt.ok)
		}
	}
}
