package ports

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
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
			name:    "vite from cmdline",
			port:    5173,
			proc:    "node",
			cmd:     "node /srv/node_modules/.bin/vite",
			wantTag: "Vite",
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
	if sys, _ := AssessSafety(int32(os.Getpid()), "portkill", false); !sys {
		t.Fatal("expected self PID to be flagged as protected")
	}
	if sys, _ := AssessSafety(12345, "node.exe", true); !sys {
		t.Fatal("expected accessDenied=true to be flagged as protected")
	}
	if sys, reason := AssessSafety(25000, "node.exe", false); sys {
		t.Fatalf("expected normal dev process not to be system, got reason=%q", reason)
	}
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

	scanner := NewScanner()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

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
