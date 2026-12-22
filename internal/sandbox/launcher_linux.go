// The launcher of a sandboxed provider: it starts the provider in a sandbox that the kernel keeps.
//
//	pravo __sandbox [flags] -- /path/to/provider [args]
//
// Two modes.
//
// full (the default) is three steps, each a run of this same program:
//
//	stage 1, in the namespaces of pravo: opens one unix socket for every loopback port of this machine that the provider was
//	  granted (--connect), and starts stage 2 in new mount, network, pid, ipc and uts namespaces (and a user namespace when it
//	  is not root).
//	stage 2, process 1 of the new namespaces: brings the loopback interface up, builds a root directory that holds the
//	  grants and nothing else, moves into it, listens on 127.0.0.1 for the proxy and for the granted ports and joins each
//	  connection to its unix socket, gives up every capability, and starts stage 3.
//	stage 3: no_new_privs, no capabilities, a Landlock ruleset, a seccomp filter, and the provider in place of itself.
//
// landlock is stage 3 alone, in the namespaces of pravo: what Landlock and seccomp can do without a namespace. It is here
// to measure what that leaves open.

package sandbox

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/pravo-systems/pravo/internal/env"
)

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

type config struct {
	mode       string
	stage      int
	tmp        string // the private temporary directory of the provider: read and write
	ctl        string // the directory with the socket of the proxy and the bundle of authorities: read
	root       string // an empty directory that becomes the root (full mode)
	proxyPort  int    // full: the port of 127.0.0.1 in the jail that leads to ctl/proxy.sock. landlock: the port of the proxy.
	rx, ro, rw list
	links      list // paths that lead to a grant through a link, and
	targets    list // the real path of each
	connect    list // loopback ports of this machine
	logFile    string
	noSeccomp  bool // for experiments: what Landlock alone leaves open
	noLandlock bool // for experiments
	fakeABI    int  // for experiments: behave as on a kernel with this Landlock ABI
	argv       []string
	flags      []string // the flags of the launcher, without the stage and the provider is still in them
}

func parse(args []string) *config {
	c := &config{}
	fs := flag.NewFlagSet("pravo sandbox", flag.ExitOnError)
	fs.StringVar(&c.mode, "mode", "full", "full or landlock")
	fs.IntVar(&c.stage, "stage", 1, "internal")
	fs.StringVar(&c.tmp, "tmp", "", "private temporary directory (read and write)")
	fs.StringVar(&c.ctl, "ctl", "", "directory with proxy.sock and the bundle of authorities (read)")
	fs.StringVar(&c.root, "root", "", "empty directory that becomes the root (full mode)")
	fs.IntVar(&c.proxyPort, "proxy-port", 0, "port of the proxy as the provider sees it")
	fs.Var(&c.rx, "rx", "grant: read and execute (repeat)")
	fs.Var(&c.ro, "ro", "grant: read (repeat)")
	fs.Var(&c.rw, "rw", "grant: read and write (repeat)")
	fs.Var(&c.links, "link", "a path that leads to a grant through a link (repeat, each with --target)")
	fs.Var(&c.targets, "target", "the real path that the --link before it leads to")
	fs.Var(&c.connect, "connect", "grant: TCP connect to this loopback port of the machine (repeat)")
	fs.StringVar(&c.logFile, "log", "", "file for what went wrong")
	fs.BoolVar(&c.noSeccomp, "no-seccomp", false, "experiment: no seccomp filter")
	fs.BoolVar(&c.noLandlock, "no-landlock", false, "experiment: no Landlock ruleset")
	fs.IntVar(&c.fakeABI, "fake-abi", 0, "experiment: behave as on a kernel with this Landlock ABI")
	_ = fs.Parse(args)
	c.argv = fs.Args()
	// what the next stage is given: these flags, without the stage
	c.flags = args
	if len(args) >= 2 && args[0] == "--stage" {
		c.flags = args[2:]
	}
	return c
}

// Main is the launcher: pravo runs it as "pravo __sandbox [flags] -- provider". It does not return unless the provider
// could not be started; the exit code says so.
func Main(args []string) int {
	// Every step that changes what this process may do changes one thread. The main goroutine keeps the first thread,
	// and it is the one that becomes the provider.
	runtime.LockOSThread()
	c := parse(args)
	if len(c.argv) == 0 {
		fatal(c, errors.New("no provider to start"))
	}
	for _, p := range c.connect {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			fatal(c, fmt.Errorf("--connect %q is not a port", p))
		}
	}
	if len(c.links) != len(c.targets) {
		fatal(c, errors.New("every --link needs a --target"))
	}
	var err error
	switch {
	case c.mode == "landlock":
		err = stage3(c)
	case c.mode != "full":
		err = fmt.Errorf("unknown mode %q", c.mode)
	case c.stage == 1:
		err = stage1(c)
	case c.stage == 2:
		err = stage2(c)
	case c.stage == 3:
		err = stage3(c)
	default:
		err = fmt.Errorf("unknown stage %d", c.stage)
	}
	if err != nil {
		fatal(c, err)
	}
	return 0
}

// fatal says why the jail could not be made, and the provider is not started: a jail that cannot be made is never a
// reason to run without one.
func fatal(c *config, err error) {
	msg := fmt.Sprintf("pravo sandbox: stage %d: %v\n", c.stage, err)
	os.Stderr.WriteString(msg)
	if c.logFile != "" {
		if f, e := os.OpenFile(c.logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); e == nil {
			_, _ = f.WriteString(msg)
			_ = f.Close()
		}
	}
	os.Exit(111)
}

// stage1 runs where pravo runs. It is the only part of the jail that can reach the loopback ports of the machine, and it
// reaches the ones that were granted and no other.
func stage1(c *config) error {
	if c.tmp == "" || c.ctl == "" || c.root == "" || c.proxyPort == 0 {
		return errors.New("full mode needs --tmp, --ctl, --root and --proxy-port")
	}
	for _, p := range c.connect {
		port := p
		ln, err := listenUnix(filepath.Join(c.ctl, "port-"+port+".sock"))
		if err != nil {
			return err
		}
		go relay(ln, "tcp", "127.0.0.1:"+port)
	}
	// this program again: the next stage of the launcher
	cmd := exec.Command("/proc/self/exe", append([]string{"__sandbox", "--stage", "2"}, c.flags...)...) //nolint:gosec // this program again
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	attr := &syscall.SysProcAttr{
		Pdeathsig:  syscall.SIGKILL,
		Cloneflags: syscall.CLONE_NEWNS | syscall.CLONE_NEWNET | syscall.CLONE_NEWPID | syscall.CLONE_NEWIPC | syscall.CLONE_NEWUTS,
	}
	if uid, gid := os.Geteuid(), os.Getegid(); uid != 0 {
		// Not root: the namespaces need a user namespace. The user is itself in it, and the capabilities that stage 2
		// needs to build the root are in force in that namespace alone.
		attr.Cloneflags |= syscall.CLONE_NEWUSER
		attr.UidMappings = []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}}
		attr.GidMappings = []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}}
		attr.GidMappingsEnableSetgroups = false
		attr.AmbientCaps = []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_NET_ADMIN, unix.CAP_SETPCAP, unix.CAP_NET_BIND_SERVICE}
	}
	cmd.SysProcAttr = attr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("new namespaces: %w", err)
	}
	// A signal that would end this process ends the jail: stage 2 is process 1 of its namespace, and nothing in the
	// namespace outlives it.
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT)
	go func() {
		<-sig
		_ = cmd.Process.Kill()
	}()
	err := cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			os.Exit(128 + int(ws.Signal()))
		}
		os.Exit(ee.ExitCode())
	}
	if err != nil {
		return err
	}
	os.Exit(0)
	return nil
}

// stage2 is process 1 of the new namespaces.
func stage2(c *config) error {
	cwd, _ := os.Getwd()
	if err := loopbackUp(); err != nil {
		return fmt.Errorf("loopback: %w", err)
	}
	_ = unix.Sethostname([]byte("pravo sandbox"))
	if err := buildRoot(c, cwd); err != nil {
		return err
	}
	ln, err := listenTCP(c.proxyPort)
	if err != nil {
		return err
	}
	go relay(ln, "unix", filepath.Join(c.ctl, "proxy.sock"))
	for _, p := range c.connect {
		n, _ := strconv.Atoi(p)
		if n == c.proxyPort {
			return fmt.Errorf("--connect %d is the port of the proxy", n)
		}
		ln, err := listenTCP(n)
		if err != nil {
			return err
		}
		go relay(ln, "unix", filepath.Join(c.ctl, "port-"+p+".sock"))
	}
	// This process stays, as the parent of the provider and as what joins its connections to the sockets. It needs no
	// capability for either, and the provider must find nothing to gain in it.
	if err := dropAllThreads(); err != nil {
		if errors.Is(err, syscall.ENOTSUP) {
			err = errors.New("this build of pravo was made with cgo, and a process that uses cgo cannot change all its threads at once; use a release build (CGO_ENABLED=0)")
		}
		return fmt.Errorf("giving up the capabilities: %w", err)
	}
	args := append([]string{"pravo", "__sandbox", "--stage", "3"}, c.flags...)
	pid, err := syscall.ForkExec("/proc/self/exe", args, &syscall.ProcAttr{ //nolint:gosec // this program again
		Env:   env.OS().Environ(),
		Files: []uintptr{0, 1, 2},
		Sys:   &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL},
	})
	if err != nil {
		return fmt.Errorf("stage 3: %w", err)
	}
	for {
		var ws syscall.WaitStatus
		got, err := syscall.Wait4(-1, &ws, 0, nil)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if got != pid {
			continue // an orphan of the provider, which process 1 inherits
		}
		if ws.Signaled() {
			os.Exit(128 + int(ws.Signal()))
		}
		os.Exit(ws.ExitStatus())
	}
}

// stage3 gives up what the provider must not have and becomes the provider.
func stage3(c *config) error {
	if c.mode == "landlock" && c.proxyPort == 0 {
		return errors.New("landlock mode needs --proxy-port")
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	dropThisThread()
	if !c.noLandlock {
		if err := landlock(c); err != nil {
			return fmt.Errorf("landlock: %w", err)
		}
	}
	if !c.noSeccomp {
		if err := seccomp(); err != nil {
			return fmt.Errorf("seccomp: %w", err)
		}
	}
	path := c.argv[0]
	if err := syscall.Exec(path, c.argv, env.OS().Environ()); err != nil { //nolint:gosec // the provider that pravo chose is what this launcher exists to start
		return fmt.Errorf("exec %s: %w", path, err)
	}
	return nil
}

// A grant is a path and what may be done there.
type grant struct {
	path     string
	kind     int
	optional bool // a file of the system that may not be there
	real     bool // the path has no link in it, and is refused if it has one when it is opened
}

const (
	kindRO = iota
	kindRX
	kindRW
	kindDevRO // a device: read
	kindDevRW // a device: read and write
)

// grants is everything the provider may touch, parents before children.
func (c *config) grants() []grant {
	var g []grant
	put := func(followed bool, kind int, optional bool, paths ...string) {
		for _, p := range paths {
			if p != "" {
				g = append(g, grant{filepath.Clean(p), kind, optional, followed})
			}
		}
	}
	// pravo followed the links of these before it started the launcher, and judged where they lead. A link that is there
	// now was made since, by a provider that runs already.
	add := func(kind int, optional bool, paths ...string) { put(true, kind, optional, paths...) }
	system := func(kind int, optional bool, paths ...string) { put(false, kind, optional, paths...) }
	// the provider itself: the first --rx is its directory, which pravo passes
	if len(c.rx) > 0 {
		add(kindRX, false, c.rx[0])
		add(kindRX, true, c.rx[1:]...)
	}
	// what the specification grants may be a file that this machine does not have, such as ~/.aws/credentials on a
	// runner: there is nothing there to protect or to read
	add(kindRO, true, c.ro...)
	add(kindRW, true, c.rw...)
	add(kindRW, false, c.tmp)
	add(kindRO, false, c.ctl)
	system(kindDevRW, false, "/dev/null")
	system(kindDevRW, true, "/dev/zero")
	system(kindDevRO, true, "/dev/urandom", "/dev/random")
	// what is public on every machine and a provider may read
	system(kindRO, true, "/usr/share/zoneinfo", "/etc/localtime")
	if c.mode == "landlock" {
		// In the namespaces of pravo the files of the system are the real ones. In full mode the jail has its own.
		system(kindRO, true, "/etc/hosts", "/etc/resolv.conf", "/etc/nsswitch.conf", "/etc/passwd", "/etc/group")
	}
	sort.SliceStable(g, func(i, j int) bool { return g[i].path < g[j].path })
	return g
}

// open opens the path of a grant for a mount or a rule, and refuses a link in a path that must not have one.
func (g grant) open() (int, error) {
	fd, err := unix.Open(g.path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil || !g.real {
		return fd, err
	}
	if now, err := os.Readlink(fdPath(fd)); err != nil || now != g.path {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("%s leads to %s since pravo looked at it", g.path, now)
	}
	return fd, nil
}

func fdPath(fd int) string { return "/proc/self/fd/" + strconv.Itoa(fd) }
