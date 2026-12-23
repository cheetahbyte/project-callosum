//go:build !linux

package codemode

// Other platforms use the worker's memory watchdog alone.
func boundAllocation(int64) error { return nil }
