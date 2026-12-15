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
	cmd := exec.Command(exe, "__sandbox", "--mode", "landlock", "--tmp", tmp, "--ctl", ctl, "--proxy-port", "1",
		"--rx", filepath.Dir(exe), "--rx", "/lib", "--rx", "/lib64", "--rx", "/usr/lib", "--ro", "/etc/ld.so.cache",
		"--ro", filepath.Join(granted), "--rw", writable, "--", exe, "-test.run=NoSuchTest")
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
