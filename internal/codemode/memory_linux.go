package codemode

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// The interpreter can fill a giant allocation while its Go watchdog is
// unscheduled. Linux charges writable anonymous mappings to RLIMIT_DATA
// before touching pages. Exclude startup mappings (including race runtime
// metadata), and leave one budget of slack for Go's heap growth and GC.
func boundAllocation(budget int64) error {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_DATA, &limit); err != nil {
		return err
	}
	stat, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return err
	}
	fields := strings.Fields(string(stat))
	if len(fields) < 6 {
		return ErrWorker
	}
	pages, err := strconv.ParseUint(fields[5], 10, 64)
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
	return syscall.Setrlimit(syscall.RLIMIT_DATA, &limit)
}
