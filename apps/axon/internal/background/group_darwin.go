package background

import "golang.org/x/sys/unix"

// sZomb is XNU's p_stat of a process that has exited and not been reaped.
const sZomb = 5

// othersInGroup reports whether a live process other than holder is in the
// process group pgid. ok is false when the group could not be listed.
func othersInGroup(pgid, holder int) (others, ok bool) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return false, false
	}
	for _, p := range procs {
		if int(p.Proc.P_pid) != holder && p.Proc.P_stat != sZomb {
			return true, true
		}
	}
	return false, true
}
