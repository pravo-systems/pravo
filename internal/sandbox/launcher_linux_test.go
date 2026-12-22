//go:build linux && (amd64 || arm64)

package sandbox

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// The test binary is the launcher and the provider in turn, as pravo is: "__sandbox" runs the launcher, and a process with
// SANDBOX_PROBE set is the provider, which tries what a provider that was taken over would try.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__sandbox" {
		os.Exit(Main(os.Args[2:]))
	}
	if out := os.Getenv("SANDBOX_PROBE"); out != "" {
		probe(out)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// probe writes what each attempt came to: "ok", or the error.
func probe(out string) {
	res := map[string]string{}
	try := func(name string, err error) {
		if err == nil {
			res[name] = "ok"
			return
		}
		res[name] = err.Error()
	}
	read := func(path string) error { _, err := os.ReadFile(path); return err }
	try("read-granted", read(os.Getenv("PROBE_GRANTED")))
	try("read-outside", read(os.Getenv("PROBE_OUTSIDE")))
	try("write-granted", os.WriteFile(filepath.Join(os.Getenv("PROBE_WRITABLE"), "w"), []byte("x"), 0o644))
	try("write-outside", os.WriteFile(os.Getenv("PROBE_OUTSIDE"), []byte("x"), 0o644))
	c, err := net.Dial("tcp", os.Getenv("PROBE_ADDR"))
	if err == nil {
		c.Close()
	}
	try("tcp-other-port", err)
	_, err = net.ListenPacket("udp", "127.0.0.1:0")
	try("udp", err)
	try("ptrace", syscall.PtraceAttach(os.Getppid()))
	b, _ := json.Marshal(res)
	_ = os.WriteFile(os.Getenv("PROBE_REPORT"), b, 0o644)
}

func TestLandlockModeConfinesAProvider(t *testing.T) {
	if landlockABI() < 4 {
		t.Skip("this kernel has no Landlock with TCP rules (Linux 6.7)")
	}
	base := t.TempDir()
	granted, writable, outside, tmp, ctl := filepath.Join(base, "granted"), filepath.Join(base, "writable"), filepath.Join(base, "outside"), filepath.Join(base, "t"), filepath.Join(base, "c")
	for _, d := range []string{granted, writable, outside, tmp, ctl} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(granted, "f"), filepath.Join(outside, "f")} {
		if err := os.WriteFile(f, []byte("secret"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(tmp, "report.json")
	args := []string{"__sandbox", "--mode", "landlock", "--tmp", tmp, "--ctl", ctl, "--proxy-port", "1", "--rx", filepath.Dir(exe)}
	for _, lib := range []string{"/lib", "/lib64", "/usr/lib"} {
		if real, err := filepath.EvalSymlinks(lib); err == nil {
			args = append(args, "--rx", real)
		}
	}
	cmd := exec.Command(exe, append(args, "--ro", "/etc/ld.so.cache", "--ro", granted, "--rw", writable, "--", exe, "-test.run=NoSuchTest")...)
	cmd.Env = append(os.Environ(), "SANDBOX_PROBE=1", "PROBE_REPORT="+report, "PROBE_GRANTED="+filepath.Join(granted, "f"),
		"PROBE_OUTSIDE="+filepath.Join(outside, "f"), "PROBE_WRITABLE="+writable, "PROBE_ADDR="+ln.Addr().String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("launcher: %v\n%s", err, out)
	}
	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"read-granted", "write-granted"} {
		if got[name] != "ok" {
			t.Errorf("%s: %q, want it allowed", name, got[name])
		}
	}
	for _, name := range []string{"read-outside", "write-outside", "tcp-other-port", "udp", "ptrace"} {
		if got[name] == "ok" || got[name] == "" {
			t.Errorf("%s: %q, want it refused", name, got[name])
		}
	}
}

func TestLauncherRefusesWhatItCannotConfine(t *testing.T) {
	exe, _ := os.Executable()
	for name, args := range map[string][]string{
		"no provider":    {"--mode", "landlock", "--proxy-port", "1"},
		"a bad port":     {"--mode", "landlock", "--connect", "70000", "--proxy-port", "1", "--", exe},
		"an unknown one": {"--mode", "bogus", "--", exe},
	} {
		cmd := exec.Command(exe, append([]string{"__sandbox"}, args...)...)
		err := cmd.Run()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 111 {
			t.Errorf("%s: %v, want exit 111", name, err)
		}
	}
}

// A grant is a real path: a link that is there when the launcher opens it was made by a provider that runs already.
func TestAGrantThatBecameALinkIsRefused(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, link := filepath.Join(base, "dir"), filepath.Join(base, "link")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if fd, err := (grant{path: dir, real: true}).open(); err != nil {
		t.Errorf("a directory: %v", err)
	} else {
		syscall.Close(fd)
	}
	for _, p := range []string{link, filepath.Join(link, ".")} {
		if fd, err := (grant{path: p, real: true}).open(); err == nil {
			syscall.Close(fd)
			t.Errorf("%s is opened through a link", p)
		} else if refusedBySystem(err) {
			t.Errorf("%s: %v reads as a path that is not there, which is skipped", p, err)
		}
	}
}

// What is mounted below a directory that a provider may read is read-only for it too.
func TestAMountBelowAGrantIsReadOnly(t *testing.T) {
	if os.Getenv("SANDBOX_MOUNTS") == "" {
		exe, _ := os.Executable()
		cmd := exec.Command(exe, "-test.run=^TestAMountBelowAGrantIsReadOnly$", "-test.v")
		cmd.Env = append(os.Environ(), "SANDBOX_MOUNTS=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS | syscall.CLONE_NEWUSER,
			UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}}, GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}}
		out, err := cmd.CombinedOutput()
		if len(out) == 0 && err != nil {
			t.Skipf("no user namespaces here: %v", err)
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	base := t.TempDir()
	src, below, dst := filepath.Join(base, "src"), filepath.Join(base, "src", "below"), filepath.Join(base, "dst")
	for _, d := range []string{src, below, dst} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		t.Skipf("no mounts here: %v", err)
	}
	if err := syscall.Mount("tmpfs", below, "tmpfs", 0, ""); err != nil {
		t.Skipf("no mounts here: %v", err)
	}
	defer syscall.Unmount(below, syscall.MNT_DETACH)
	if err := syscall.Mount(src, dst, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
		t.Fatal(err)
	}
	defer syscall.Unmount(dst, syscall.MNT_DETACH)
	if err := bindAt(dst, dst, kindRO); err != nil {
		t.Fatal(err)
	}
	defer syscall.Unmount(dst, syscall.MNT_DETACH)
	for _, f := range []string{filepath.Join(dst, "f"), filepath.Join(dst, "below", "f")} {
		if err := os.WriteFile(f, nil, 0o644); err == nil {
			t.Errorf("%s can be written", f)
		}
	}
}
