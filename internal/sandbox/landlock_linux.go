package sandbox

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func ptr[T any](p *T) unsafe.Pointer { return unsafe.Pointer(p) }

// The rights of Landlock, by the ABI that brought them. A kernel refuses a ruleset that names a right it does not know,
// so the ruleset names the rights of the ABI that the kernel reports and no other.
const (
	fsExecute    = 1 << 0
	fsWriteFile  = 1 << 1
	fsReadFile   = 1 << 2
	fsReadDir    = 1 << 3
	fsRemoveDir  = 1 << 4
	fsRemoveFile = 1 << 5
	fsMakeChar   = 1 << 6
	fsMakeDir    = 1 << 7
	fsMakeReg    = 1 << 8
	fsMakeSock   = 1 << 9
	fsMakeFifo   = 1 << 10
	fsMakeBlock  = 1 << 11
	fsMakeSym    = 1 << 12
	fsRefer      = 1 << 13 // ABI 2, Linux 5.19
	fsTruncate   = 1 << 14 // ABI 3, Linux 6.2
	fsIoctlDev   = 1 << 15 // ABI 5, Linux 6.10

	netBindTCP    = 1 << 0 // ABI 4, Linux 6.7
	netConnectTCP = 1 << 1

	scopeAbstractUnix = 1 << 0 // ABI 6, Linux 6.12
	scopeSignal       = 1 << 1

	ruleNetPort = 2

	restrictLogNewExecOn = 1 << 1 // ABI 7, Linux 6.15: a refusal after the exec is written to the audit log

	fsFile  = fsExecute | fsWriteFile | fsReadFile | fsTruncate | fsIoctlDev // the rights that a rule on a file may name
	fsRead  = fsReadFile | fsReadDir
	fsWrite = fsRead | fsWriteFile | fsTruncate | fsRemoveDir | fsRemoveFile | fsMakeDir | fsMakeReg | fsMakeSock | fsMakeFifo | fsMakeSym | fsRefer
)

type rulesetAttr struct {
	handledFS  uint64
	handledNet uint64
	scoped     uint64
}

type netPortAttr struct {
	allowed uint64
	port    uint64
}

func landlockABI() int {
	v, _, e := syscall.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if e != 0 {
		return 0
	}
	return int(v)
}

// landlock limits the calling thread, and the provider that it becomes, to the grants.
func landlock(c *config) error {
	abi := c.landlockABI()
	if abi < 1 {
		if c.mode == "full" {
			// The namespaces are the wall in full mode, and they stand without Landlock.
			note(c, "this kernel has no Landlock: the sandbox is the namespaces and the seccomp filter alone")
			return nil
		}
		return errors.New("this kernel has no Landlock (Linux 5.13 or newer, with landlock among the security modules)")
	}
	if c.mode == "landlock" && abi < 4 {
		return fmt.Errorf("Landlock ABI %d cannot limit TCP (ABI 4, Linux 6.7): without a network namespace the provider would reach any host", abi)
	}
	attr, size := rulesetFor(abi)
	fd, _, e := syscall.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(ptr(&attr)), size, 0)
	if e != 0 {
		return fmt.Errorf("create ruleset: %w", e)
	}
	ruleset := int(fd)
	defer unix.Close(ruleset)

	if err := addGrants(c, ruleset, attr.handledFS); err != nil {
		return err
	}
	if abi >= 4 {
		if err := addPorts(c, ruleset); err != nil {
			return err
		}
	}
	var flags uintptr
	if abi >= 7 && c.fakeABI == 0 {
		flags = restrictLogNewExecOn
	}
	if _, _, e := syscall.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(ruleset), flags, 0); e != 0 {
		return fmt.Errorf("restrict: %w", e)
	}
	return nil
}

// landlockABI is the ABI that the kernel reports, or the one an experiment asks to behave as.
func (c *config) landlockABI() int {
	abi := landlockABI()
	if c.fakeABI > 0 && c.fakeABI < abi {
		abi = c.fakeABI
	} else if c.fakeABI < 0 {
		abi = 0
	}
	return abi
}

// rulesetFor names the rights of the ABI and no others, and the size of the attributes that the kernel of that ABI takes.
func rulesetFor(abi int) (rulesetAttr, uintptr) {
	attr := rulesetAttr{handledFS: 1<<13 - 1}
	size := unsafe.Sizeof(attr.handledFS)
	if abi >= 2 {
		attr.handledFS |= fsRefer
	}
	if abi >= 3 {
		attr.handledFS |= fsTruncate
	}
	if abi >= 4 {
		attr.handledNet = netBindTCP | netConnectTCP
		size = 16
	}
	if abi >= 5 {
		attr.handledFS |= fsIoctlDev
	}
	if abi >= 6 {
		attr.scoped = scopeAbstractUnix | scopeSignal
		size = 24
	}
	return attr, size
}

// addPath lets the ruleset reach a grant with access, as far as the ABI knows the rights. A path that is not there is
// skipped when it is optional.
func addPath(ruleset int, handled uint64, g grant, access uint64) error {
	path := g.path
	pfd, err := g.open()
	if err != nil {
		if g.optional && refusedBySystem(err) {
			return nil
		}
		return fmt.Errorf("grant %s: %w", path, err)
	}
	defer unix.Close(pfd)
	var st unix.Stat_t
	if err := unix.Fstat(pfd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		access &= fsFile
	}
	rule := unix.LandlockPathBeneathAttr{Allowed_access: access & handled, Parent_fd: int32(pfd)}
	if _, _, e := syscall.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(ptr(&rule)), 0, 0, 0); e != 0 {
		return fmt.Errorf("grant %s: %w", path, e)
	}
	return nil
}

// refusedBySystem reports whether the system refused to open a path, as it does for one that is not there.
func refusedBySystem(err error) bool {
	var e syscall.Errno
	return errors.As(err, &e)
}

// addGrants lets the ruleset reach every grant, and the process entry of the provider.
func addGrants(c *config, ruleset int, handled uint64) error {
	for _, g := range c.grants() {
		var access uint64
		switch g.kind {
		case kindRO, kindDevRO:
			access = fsRead
		case kindRX:
			access = fsRead | fsExecute
		case kindRW:
			access = fsWrite
		case kindDevRW:
			access = fsReadFile | fsWriteFile
		}
		if err := addPath(ruleset, handled, g, access); err != nil {
			return err
		}
	}
	// /proc: in full mode it is the one of the sandbox. Without namespaces it is the one of the machine, and the provider
	// reads its own entry alone (the process keeps its pid when it becomes the provider).
	proc := "/proc"
	if c.mode == "landlock" {
		proc = "/proc/" + strconv.Itoa(os.Getpid())
	}
	return addPath(ruleset, handled, grant{path: proc, optional: true}, fsRead)
}

// addPorts lets the ruleset connect to the proxy and the granted ports, and to no other.
func addPorts(c *config, ruleset int) error {
	ports := []int{c.proxyPort}
	for _, p := range c.connect {
		n, _ := strconv.Atoi(p)
		ports = append(ports, n)
	}
	for _, p := range ports {
		rule := netPortAttr{allowed: netConnectTCP, port: uint64(p)}
		if _, _, e := syscall.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), ruleNetPort, uintptr(ptr(&rule)), 0, 0, 0); e != 0 {
			return fmt.Errorf("connect %d: %w", p, e)
		}
	}
	return nil
}

func note(c *config, msg string) {
	if c.logFile == "" {
		return
	}
	if f, err := os.OpenFile(c.logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.WriteString("pravo sandbox: " + msg + "\n")
		_ = f.Close()
	}
}
