package main

import (
	"fmt"
	"testing"

	"golang.org/x/sys/unix"
)

func ptySlave(t *testing.T, master int) string {
	t.Helper()
	for _, request := range []uint{unix.TIOCPTYGRANT, unix.TIOCPTYUNLK} {
		if err := unix.IoctlSetInt(master, request, 0); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err := unix.Fstat(master, &st); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(st.Rdev)))
}
