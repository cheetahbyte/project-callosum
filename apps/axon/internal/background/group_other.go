//go:build !darwin && !linux

package background

// othersInGroup cannot list a process group here, so holders are kept.
func othersInGroup(pgid, holder int) (others, ok bool) { return false, false }
