//go:build linux && amd64

package sandbox

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// The seccomp filter refuses what Landlock does not cover. It is a list of what is refused, which is the wrong way round
// for a real jail (a new system call is allowed until somebody adds it): the real one would list what a provider needs.
//
// What it refuses, and why each is needed:
//
//	sockets other than unix sockets and TCP over IPv4 or IPv6: Landlock (ABI 7) limits TCP by port and nothing else. UDP
//	  would carry data out in DNS queries, a raw or packet socket would do worse, a netlink socket reads the routes and
//	  the addresses of the machine. MPTCP and SCTP are stream sockets that the TCP rules of Landlock do not see, so the
//	  protocol is checked too.
//	io_uring: it makes sockets and connects without a system call that a filter sees.
//	ptrace, process_vm_readv, process_vm_writev, kcmp, pidfd_getfd: reading and writing another process.
//	mount and its family, pivot_root, chroot, unshare, setns, clone with a new namespace, clone3 (whose flags a filter
//	  cannot read, so it answers "no such call" and the caller falls back to clone): a namespace of its own gives a process
//	  capabilities in it, and with them a larger part of the kernel to attack.
//	bpf, perf_event_open, userfaultfd, the module calls, kexec, keyctl and the keyrings, the clock, reboot, swap, quota,
//	  open_by_handle_at: nothing a provider does, each a known way out or a way to hurt the machine.
//	memfd_create without MFD_NOEXEC_SEAL, and execveat: a program that was never a file. Landlock decides what may be
//	  executed by where the file is, and a file in memory is nowhere.
//	the two ioctls that type into a terminal.
const (
	retAllow = 0x7fff0000
	retErrno = 0x00050000
	retKill  = 0x80000000

	archX8664 = 0xc000003e
)

func stmt(code uint16, k uint32) unix.SockFilter { return unix.SockFilter{Code: code, K: k} }
func jump(code uint16, k uint32, jt, jf uint8) unix.SockFilter {
	return unix.SockFilter{Code: code, Jt: jt, Jf: jf, K: k}
}

const (
	ldAbs = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
	jeq   = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
	jge   = unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K
	jset  = unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K
	and   = unix.BPF_ALU | unix.BPF_AND | unix.BPF_K
	ret   = unix.BPF_RET | unix.BPF_K

	offNr   = 0
	offArch = 4
	offArg0 = 16
	offArg1 = 24
	offArg2 = 32
)

var refused = []uint32{
	unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV, unix.SYS_KCMP, unix.SYS_PIDFD_GETFD,
	unix.SYS_MOUNT, unix.SYS_UMOUNT2, unix.SYS_PIVOT_ROOT, unix.SYS_CHROOT, unix.SYS_MOUNT_SETATTR, unix.SYS_MOVE_MOUNT,
	unix.SYS_OPEN_TREE, unix.SYS_FSOPEN, unix.SYS_FSCONFIG, unix.SYS_FSMOUNT, unix.SYS_FSPICK,
	unix.SYS_UNSHARE, unix.SYS_SETNS,
	unix.SYS_BPF, unix.SYS_PERF_EVENT_OPEN, unix.SYS_USERFAULTFD,
	unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER,
	unix.SYS_INIT_MODULE, unix.SYS_FINIT_MODULE, unix.SYS_DELETE_MODULE, unix.SYS_KEXEC_LOAD, unix.SYS_KEXEC_FILE_LOAD,
	unix.SYS_KEYCTL, unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY,
	unix.SYS_OPEN_BY_HANDLE_AT, unix.SYS_NAME_TO_HANDLE_AT,
	unix.SYS_SWAPON, unix.SYS_SWAPOFF, unix.SYS_REBOOT, unix.SYS_SETHOSTNAME, unix.SYS_SETDOMAINNAME, unix.SYS_ACCT,
	unix.SYS_QUOTACTL, unix.SYS_QUOTACTL_FD, unix.SYS_SYSLOG,
	unix.SYS_SETTIMEOFDAY, unix.SYS_CLOCK_SETTIME, unix.SYS_CLOCK_ADJTIME, unix.SYS_ADJTIMEX,
	unix.SYS_IOPL, unix.SYS_IOPERM, unix.SYS_VHANGUP, unix.SYS_FANOTIFY_INIT,
	unix.SYS_PROCESS_MADVISE, unix.SYS_PROCESS_MRELEASE, unix.SYS_EXECVEAT,
}

const cloneNewNS = unix.CLONE_NEWNS | unix.CLONE_NEWCGROUP | unix.CLONE_NEWUTS | unix.CLONE_NEWIPC | unix.CLONE_NEWUSER | unix.CLONE_NEWPID | unix.CLONE_NEWNET

func errno(e syscall.Errno) unix.SockFilter { return stmt(ret, retErrno|uint32(e)) }

func filter() []unix.SockFilter {
	p := []unix.SockFilter{
		// a call made the 32-bit way has other numbers: the process is killed
		stmt(ldAbs, offArch),
		jump(jeq, archX8664, 1, 0),
		stmt(ret, retKill),
		stmt(ldAbs, offNr),
		// the x32 numbers
		jump(jge, 0x40000000, 0, 1),
		errno(unix.ENOSYS),
	}
	for _, nr := range refused {
		p = append(p, jump(jeq, nr, 0, 1), errno(unix.EPERM))
	}
	// clone3: its flags are behind a pointer
	p = append(p, jump(jeq, unix.SYS_CLONE3, 0, 1), errno(unix.ENOSYS))
	// clone: not with a new namespace
	p = append(p,
		jump(jeq, unix.SYS_CLONE, 0, 4),
		stmt(ldAbs, offArg0),
		jump(jset, cloneNewNS, 0, 1),
		errno(unix.EPERM),
		stmt(ret, retAllow),
	)
	// memfd_create: only one that can never be executed
	p = append(p,
		jump(jeq, unix.SYS_MEMFD_CREATE, 0, 4),
		stmt(ldAbs, offArg1),
		jump(jset, unix.MFD_NOEXEC_SEAL, 1, 0),
		errno(unix.EPERM),
		stmt(ret, retAllow),
	)
	// ioctl: not the two that type into a terminal
	p = append(p,
		jump(jeq, unix.SYS_IOCTL, 0, 5),
		stmt(ldAbs, offArg1),
		jump(jeq, unix.TIOCSTI, 1, 0),
		jump(jeq, unix.TIOCLINUX, 0, 1),
		errno(unix.EPERM),
		stmt(ret, retAllow),
	)
	// socket: a unix socket of any type, or TCP over IPv4 or IPv6
	p = append(p,
		jump(jeq, unix.SYS_SOCKET, 0, 15),
		stmt(ldAbs, offArg0),
		jump(jeq, unix.AF_UNIX, 0, 1),
		stmt(ret, retAllow),
		jump(jeq, unix.AF_INET, 2, 0),
		jump(jeq, unix.AF_INET6, 1, 0),
		errno(unix.EAFNOSUPPORT),
		stmt(ldAbs, offArg1),
		stmt(and, 0xf), // without SOCK_NONBLOCK and SOCK_CLOEXEC
		jump(jeq, unix.SOCK_STREAM, 1, 0),
		errno(unix.EACCES),
		stmt(ldAbs, offArg2),
		jump(jeq, 0, 1, 0),
		jump(jeq, unix.IPPROTO_TCP, 0, 1),
		stmt(ret, retAllow),
		errno(unix.EPROTONOSUPPORT),
	)
	p = append(p, stmt(ret, retAllow))
	return p
}

// seccomp puts the filter on the calling thread. no_new_privs is set before.
func seccomp() error {
	f := filter()
	prog := unix.SockFprog{Len: uint16(len(f)), Filter: &f[0]}
	_, _, e := syscall.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(ptr(&prog)))
	if e != 0 {
		return e
	}
	return nil
}
