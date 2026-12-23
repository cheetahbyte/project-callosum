package codemode

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// The interpreter can fill a giant allocation while its Go watchdog is
// unscheduled. Bound both address reservations and writable data: the
// Go heap reserves address space before remapping it writable.
// Exclude startup mappings, including race metadata, and leave one
// budget of slack for heap growth and garbage collection.
func boundAllocation(budget int64) error {
	stat, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return err
	}
	fields := strings.Fields(string(stat))
	if len(fields) < 6 {
		return ErrWorker
	}
	if err := capGrowth(syscall.RLIMIT_AS, fields[0], budget); err != nil {
		return err
	}
	return capGrowth(syscall.RLIMIT_DATA, fields[5], budget)
}

func capGrowth(resource int, count string, budget int64) error {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(resource, &limit); err != nil {
		return err
	}
	pages, err := strconv.ParseUint(count, 10, 64)
	if err != nil {
		return err
	}
	pageSize := os.Getpagesize()
	if pageSize <= 0 {
		return ErrWorker
	}
	baseline := pages * uint64(pageSize)
	if budget <= 0 || baseline >= limit.Cur || uint64(budget) >= (limit.Cur-baseline)/2 {
		return nil
	}
	limit.Cur = baseline + 2*uint64(budget)
	return syscall.Setrlimit(resource, &limit)
}
