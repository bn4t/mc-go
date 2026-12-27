//go:build linux || darwin

package server

import (
	"runtime"
	"syscall"
	"testing"
	"time"
)

// Both ends of the loopback connections run in this process. Include
// all its threads and system time, even for short-lived workers.
func capacityProcessUsage(t *testing.T) capacityProcessSample {
	var r syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r); err != nil {
		t.Errorf("process usage: %v", err)
		return capacityProcessSample{}
	}
	peak := uint64(r.Maxrss)
	if runtime.GOOS == "linux" {
		peak *= 1024
	}
	return capacityProcessSample{
		user: time.Duration(r.Utime.Nano()), system: time.Duration(r.Stime.Nano()), highWater: peak, valid: true,
	}
}

func TestCapacityGetrusage(t *testing.T) {
	before := capacityProcessUsage(t)
	after := capacityProcessUsage(t)
	if !before.valid || !after.valid || before.highWater == 0 || after.highWater < before.highWater || after.user < before.user || after.system < before.system {
		t.Fatalf("process samples %v %v", before, after)
	}
}
