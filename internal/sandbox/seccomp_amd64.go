//go:build linux && amd64

package sandbox

import "golang.org/x/sys/unix"

// auditArch is what the kernel reports for a call made the 64-bit way on this architecture.
const auditArch = 0xc000003e

// archRefused are the calls that only this architecture has.
var archRefused = []uint32{unix.SYS_IOPL, unix.SYS_IOPERM}

// archHead refuses the x32 numbers of x86-64, which are the same calls under other numbers.
func archHead() []unix.SockFilter {
	return []unix.SockFilter{jump(jge, 0x40000000, 0, 1), errno(unix.ENOSYS)}
}
