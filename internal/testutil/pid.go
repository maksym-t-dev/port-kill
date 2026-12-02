// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package testutil

import (
	"math"
	"os"
)

const testPIDBase int32 = 5_000_000

// SafePID returns a deterministic, non-system (> 4), non-self (!= os.Getpid())
// int32 PID for tests. Each non-negative offset maps to a disjoint pair
// {base + 2*offset, base + 2*offset + 1}, guaranteeing uniqueness across offsets
// even if os.Getpid() collides with one candidate.
func SafePID(offset int32) int32 {
	return safePID(offset, os.Getpid())
}

func safePID(offset int32, selfPID int) int32 {
	if offset < 0 || offset > (math.MaxInt32-testPIDBase-1)/2 {
		panic("testutil.SafePID: offset out of range")
	}
	pid := testPIDBase + offset*2
	if int(pid) == selfPID {
		pid++
	}
	return pid
}
