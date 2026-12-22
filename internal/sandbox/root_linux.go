package sandbox

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// loopbackUp brings up the loopback interface of the new network namespace, which is the only interface it has.
func loopbackUp() error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	ifr, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, ifr); err != nil {
		return err
	}
	ifr.SetUint16(ifr.Uint16() | unix.IFF_UP)
	return unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifr)
}

// buildRoot makes the root directory of the jail and moves into it: a tmpfs that holds the grants, each at the path it
// has outside, a /proc of the new pid namespace, four devices and four small files in /etc. Nothing else of the machine
// can be named from inside.
func buildRoot(c *config, cwd string) error {
	root := c.root
	// nothing that is mounted here may show outside
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("making the mounts private: %w", err)
	}
	if err := unix.Mount("tmpfs", root, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "mode=0755,size=4m"); err != nil {
		return fmt.Errorf("tmpfs on %s: %w", root, err)
	}
	for _, g := range c.grants() {
		if err := bind(root, g); err != nil {
			return err
		}
	}
	if err := showLinks(c); err != nil {
		return err
	}
	etc := map[string]string{
		"hosts":         "127.0.0.1 localhost\n::1 localhost\n",
		"resolv.conf":   "", // no resolver: the proxy resolves the names
		"nsswitch.conf": "hosts: files\n",
		"passwd":        fmt.Sprintf("provider:x:%d:%d::%s:/sbin/nologin\n", os.Getuid(), os.Getgid(), c.tmp),
	}
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
		return err
	}
	for name, body := range etc {
		if err := os.WriteFile(filepath.Join(root, "etc", name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	// A path that the jail does not show would answer "no such file", and a provider that is asked to read its own file
	// takes that for "it is gone": plan would then want to make it again. So the top-level directories of the machine
	// are there, empty and closed, and a path outside the grants answers "permission denied", which is an error.
	if ents, err := os.ReadDir("/"); err == nil {
		for _, e := range ents {
			if !e.IsDir() || e.Name() == "proc" || e.Name() == "sys" {
				continue
			}
			if st, err := os.Stat(filepath.Join(root, e.Name())); err == nil && st.IsDir() {
				continue // a grant is in it
			}
			_ = os.Mkdir(filepath.Join(root, e.Name()), 0)
		}
	}
	proc := filepath.Join(root, "proc")
	if err := os.MkdirAll(proc, 0o555); err != nil {
		return err
	}
	// the /proc of the new pid namespace: it lists the processes of the jail and no other, and it is read-only
	if err := unix.Mount("proc", proc, "proc", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC|unix.MS_RDONLY, ""); err != nil {
		return fmt.Errorf("proc: %w", err)
	}
	// the working directory keeps its name, so that a relative path means inside what it means outside
	if cwd != "" {
		if err := os.MkdirAll(filepath.Join(root, cwd), 0o755); err != nil {
			return fmt.Errorf("working directory: %w", err)
		}
		// closed like the rest, unless something that was granted is in it
		if ents, err := os.ReadDir(filepath.Join(root, cwd)); err == nil && len(ents) == 0 {
			if st, err := os.Stat(filepath.Join(root, cwd)); err == nil && st.Mode().Perm() == 0o755 {
				if mounted, _ := isMount(filepath.Join(root, cwd)); !mounted {
					_ = os.Chmod(filepath.Join(root, cwd), 0)
				}
			}
		}
	}
	if err := unix.Mount("", root, "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, ""); err != nil {
		return fmt.Errorf("read-only root: %w", err)
	}
	if err := unix.Chdir(root); err != nil {
		return err
	}
	if err := unix.PivotRoot(".", "."); err != nil {
		return fmt.Errorf("pivot_root: %w", err)
	}
	if err := unix.Unmount(".", unix.MNT_DETACH); err != nil {
		return fmt.Errorf("leaving the old root: %w", err)
	}
	if err := unix.Chdir("/"); err != nil {
		return err
	}
	if cwd != "" {
		_ = unix.Chdir(cwd)
	}
	return nil
}

// bind shows one granted path inside the root, at the path it has outside, with the rights of its kind.
func bind(root string, g grant) error {
	path := g.path
	if !g.real {
		var err error
		if path, err = filepath.EvalSymlinks(path); err != nil {
			if g.optional {
				return nil
			}
			return fmt.Errorf("grant %s: %w", g.path, err)
		}
	}
	src, err := grant{path: path, real: true}.open()
	if err != nil {
		if g.optional && refusedBySystem(err) {
			return nil
		}
		return fmt.Errorf("grant %s: %w", g.path, err)
	}
	defer unix.Close(src)
	var st unix.Stat_t
	if err := unix.Fstat(src, &st); err != nil {
		return fmt.Errorf("grant %s: %w", g.path, err)
	}
	at := []string{path}
	if path != g.path {
		at = append(at, g.path) // a path of the system that is a link is shown under both names
	}
	for _, p := range at {
		dst := filepath.Join(root, p)
		if err := mountPoint(dst, st.Mode&unix.S_IFMT == unix.S_IFDIR); err != nil {
			return fmt.Errorf("grant %s: %w", g.path, err)
		}
		if err := bindAt(fdPath(src), dst, g.kind); err != nil {
			return fmt.Errorf("grant %s: %w", g.path, err)
		}
	}
	return nil
}

// mountPoint makes the empty directory or file that a grant is shown on.
func mountPoint(dst string, dir bool) error {
	if dir {
		return os.MkdirAll(dst, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

// bindAt shows src at dst with the rights of the kind, on dst and on every mount below it.
func bindAt(src, dst string, kind int) error {
	below := false
	if err := unix.Mount(src, dst, "", unix.MS_BIND, ""); err != nil {
		// a directory with mounts below it cannot be shown without them in a user namespace
		if err2 := unix.Mount(src, dst, "", unix.MS_BIND|unix.MS_REC, ""); err2 != nil {
			return fmt.Errorf("bind: %w", err)
		}
		below = true
	}
	device := kind == kindDevRO || kind == kindDevRW
	attr := unix.MountAttr{Attr_set: unix.MOUNT_ATTR_NOSUID}
	if !device {
		attr.Attr_set |= unix.MOUNT_ATTR_NODEV
	}
	if kind != kindRX {
		attr.Attr_set |= unix.MOUNT_ATTR_NOEXEC
	}
	if kind != kindRW && kind != kindDevRW {
		attr.Attr_set |= unix.MOUNT_ATTR_RDONLY
	}
	err := unix.MountSetattr(unix.AT_FDCWD, dst, unix.AT_RECURSIVE, &attr)
	if err == nil {
		return nil
	}
	if below {
		// the older call reaches the mount at the top alone, and the ones below it would stay writable
		return fmt.Errorf("rights of the mounts below it: %w (Linux 5.12 or newer is needed)", err)
	}
	flags := uintptr(unix.MS_BIND | unix.MS_REMOUNT)
	for a, ms := range map[uint64]uintptr{unix.MOUNT_ATTR_NOSUID: unix.MS_NOSUID, unix.MOUNT_ATTR_NODEV: unix.MS_NODEV, unix.MOUNT_ATTR_NOEXEC: unix.MS_NOEXEC, unix.MOUNT_ATTR_RDONLY: unix.MS_RDONLY} {
		if attr.Attr_set&a != 0 {
			flags |= ms
		}
	}
	// what the mount outside forbids stays forbidden: a user namespace may not lift it
	var sfs unix.Statfs_t
	if unix.Statfs(dst, &sfs) == nil {
		for st, ms := range map[int64]uintptr{unix.ST_RDONLY: unix.MS_RDONLY, unix.ST_NOSUID: unix.MS_NOSUID, unix.ST_NODEV: unix.MS_NODEV,
			unix.ST_NOEXEC: unix.MS_NOEXEC, unix.ST_NOATIME: unix.MS_NOATIME, unix.ST_NODIRATIME: unix.MS_NODIRATIME, unix.ST_RELATIME: unix.MS_RELATIME} {
			if int64(sfs.Flags)&st != 0 { //nolint:unconvert // Flags is 32 bits on some architectures
				flags |= ms
			}
		}
		if device {
			flags &^= unix.MS_NODEV
		}
	}
	if err := unix.Mount("", dst, "", flags, ""); err != nil {
		return fmt.Errorf("rights: %w", err)
	}
	return nil
}

// showLinks makes the paths that lead to a grant through a link mean inside what they mean outside.
func showLinks(c *config) error {
	for i, l := range c.links {
		dst := filepath.Join(c.root, l)
		if _, err := os.Lstat(dst); err == nil {
			continue // the link itself is in a grant
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("link %s: %w", l, err)
		}
		if err := os.Symlink(c.targets[i], dst); err != nil {
			return fmt.Errorf("link %s: %w", l, err)
		}
	}
	return nil
}

func listenTCP(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, fmt.Errorf("port %d in the jail: %w", port, err)
	}
	return ln, nil
}

func listenUnix(path string) (net.Listener, error) {
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("socket %s: %w", path, err)
	}
	return ln, nil
}

// relay joins every connection that ln takes to a new connection to addr.
func relay(ln net.Listener, network, addr string) {
	for {
		a, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer a.Close()
			b, err := net.Dial(network, addr)
			if err != nil {
				return
			}
			defer b.Close()
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); pipe(b, a) }()
			go func() { defer wg.Done(); pipe(a, b) }()
			wg.Wait()
		}()
	}
}

func pipe(dst, src net.Conn) {
	_, _ = io.Copy(dst, src)
	if cw, ok := dst.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

// The capabilities, from the first to the last that this kernel knows.
func lastCap() int {
	b, err := os.ReadFile("/proc/sys/kernel/cap_last_cap")
	n := 0
	if err == nil {
		_, _ = fmt.Sscanf(string(b), "%d", &n)
	}
	if n == 0 {
		n = 40
	}
	return n
}

// dropThisThread gives up every capability of the calling thread, the ones an exec could bring back included.
func dropThisThread() {
	for i := 0; i <= lastCap(); i++ {
		_ = unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(i), 0, 0, 0)
	}
	_ = unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0)
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	_ = unix.Capset(&hdr, &data[0])
}

// dropAllThreads does the same for every thread of this process, sets no_new_privs, and makes the process one that
// another process of the same user cannot read or trace.
func dropAllThreads() error {
	last := lastCap()
	if _, _, e := syscall.AllThreadsSyscall(syscall.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0); e != 0 {
		return e
	}
	for i := 0; i <= last; i++ {
		_, _, _ = syscall.AllThreadsSyscall(syscall.SYS_PRCTL, unix.PR_CAPBSET_DROP, uintptr(i), 0)
	}
	_, _, _ = syscall.AllThreadsSyscall(syscall.SYS_PRCTL, unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0)
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if _, _, e := syscall.AllThreadsSyscall(syscall.SYS_CAPSET, uintptr(ptr(&hdr)), uintptr(ptr(&data[0])), 0); e != 0 {
		return e
	}
	if _, _, e := syscall.AllThreadsSyscall(syscall.SYS_PRCTL, unix.PR_SET_DUMPABLE, 0, 0); e != 0 {
		return e
	}
	return nil
}

// isMount reports whether path is a mount point: its device differs from the one of its parent.
func isMount(path string) (bool, error) {
	var a, b unix.Stat_t
	if err := unix.Stat(path, &a); err != nil {
		return false, err
	}
	if err := unix.Stat(filepath.Dir(path), &b); err != nil {
		return false, err
	}
	return a.Dev != b.Dev, nil
}
