//go:build linux && arm64

package sandbox

import "golang.org/x/sys/unix"

// auditArch is what the kernel reports for a call made the 64-bit way on this architecture.
const auditArch = 0xc00000b7

// archRefused are the calls that only this architecture has: none.
var archRefused []uint32

// archHead is empty: arm64 has no second numbering of the 64-bit calls.
func archHead() []unix.SockFilter { return nil }
