//go:build unix

package localtools

import "syscall"

// nonBlock keeps opening a FIFO or device that replaced a checked path from
// blocking.
const nonBlock = syscall.O_NONBLOCK
