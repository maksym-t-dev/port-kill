// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package testutil

import (
	"math"
	"os"
	"testing"
)

func TestSafePID_RealProcess(t *testing.T) {
	selfPID := int32(os.Getpid())
	seen := make(map[int32]int32, 501)

	for offset := int32(0); offset <= 500; offset++ {
		pid := SafePID(offset)
		if pid <= 4 {
			t.Fatalf("SafePID(%d) = %d, want > 4", offset, pid)
		}
		if pid == selfPID {
			t.Fatalf("SafePID(%d) = %d, collided with os.Getpid()", offset, pid)
		}
		if prevOffset, dup := seen[pid]; dup {
			t.Fatalf("SafePID(%d) = %d duplicated SafePID(%d)", offset, pid, prevOffset)
		}
		seen[pid] = offset
	}
}

func TestSafePID_CollisionAvoidance(t *testing.T) {
	for target := int32(0); target <= 50; target++ {
		collidingSelf := int(testPIDBase + target*2)
		gotTarget := safePID(target, collidingSelf)
		if int(gotTarget) == collidingSelf {
			t.Fatalf("safePID(%d, %d) returned colliding self PID", target, collidingSelf)
		}
		if gotTarget != testPIDBase+target*2+1 {
			t.Fatalf("safePID(%d, %d) = %d, want %d", target, collidingSelf, gotTarget, testPIDBase+target*2+1)
		}

		// Ensure no other offset collides with the shifted PID.
		seen := map[int32]int32{gotTarget: target}
		for other := int32(0); other <= 50; other++ {
			if other == target {
				continue
			}
			pid := safePID(other, collidingSelf)
			if int(pid) == collidingSelf {
				t.Fatalf("safePID(%d, %d) collided with self PID", other, collidingSelf)
			}
			if prev, dup := seen[pid]; dup {
				t.Fatalf("safePID(%d, %d) = %d duplicated offset %d", other, collidingSelf, pid, prev)
			}
			seen[pid] = other
		}
	}
}

func TestSafePID_OutOfRangePanics(t *testing.T) {
	maxOffset := (math.MaxInt32 - testPIDBase - 1) / 2
	for _, bad := range []int32{-1, -100, maxOffset + 1} {
		func(offset int32) {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("expected SafePID(%d) to panic", offset)
				}
			}()
			_ = SafePID(offset)
		}(bad)
	}
}
