package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/pravo-systems/pravo/internal/plugin"
	"github.com/pravo-systems/pravo/internal/plugin/netcap"
	"github.com/pravo-systems/pravo/internal/sandbox"
)

// The sandbox of a provider. A prototype: the switch is the variable PRAVO_SANDBOX, and what a provider may reach is the
// $allow of its declaration in the specification.
//
//	PRAVO_SANDBOX=on     a provider runs with the files, the variables of the environment and the hosts that its $allow
//	                     names, and with nothing else. A provider that cannot be sandboxed is not started.
//	PRAVO_SANDBOX=learn  the hosts are not limited, and pravo prints the $allow.net that would have let the run through.
const sandboxProxyPort = 3128

func (m *Providers) sandboxMode() string {
	switch m.Env.Get("PRAVO_SANDBOX") {
	case "", "0", "off":
		return ""
	case "learn":
		return "learn"
	}
	return "on"
}

// policyOf is the $allow of the provider instance key.
func (m *Providers) policyOf(key string) sandbox.Policy {
	if m.Root != nil {
		for _, d := range m.Root.ProviderDecls {
			if d.Key == key {
				return d.Allow
			}
		}
	}
	return sandbox.Policy{}
}

// startSandboxed starts the provider under the launcher: pravo itself, started again as "pravo __sandbox".
func (m *Providers) startSandboxed(local string, rp *ResolvedProvider, mode string) (plugin.Provider, error) {
	fail := func(err error) (plugin.Provider, error) {
		return nil, fmt.Errorf("provider %s: not sandboxed: %w (PRAVO_SANDBOX is set, and a provider is not started without a sandbox)", local, err)
	}
	exe, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	dir, err := filepath.Abs(m.Root.Dir)
	if err != nil {
		return fail(err)
	}
	binary, err := filepath.Abs(rp.Path)
	if err != nil {
		return fail(err)
	}
	if rel, err := filepath.Rel(filepath.Dir(binary), dir); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		return fail(fmt.Errorf("the provider is in %s, which holds the root: a sandboxed provider has a directory of its own", filepath.Dir(binary)))
	}
	pol := m.policyOf(local)
	home := sandbox.Home()

	base, err := os.MkdirTemp(m.Env.Get("PRAVO_SANDBOX_TMP"), "pj")
	if err != nil {
		return fail(err)
	}
	tmp, ctl, newroot := filepath.Join(base, "t"), filepath.Join(base, "c"), filepath.Join(base, "r")
	for _, d := range []string{tmp, ctl, newroot} {
		if err := os.Mkdir(d, 0o700); err != nil {
			os.RemoveAll(base)
			return fail(err)
		}
	}
	capture, err := netcap.New(m.Env)
	if err != nil {
		os.RemoveAll(base)
		return fail(err)
	}
	capture.Allow = func(host string) bool { return mode == "learn" || pol.HostAllowed(host) }
	capture.OnRefuse = func(host, why string) {
		m.Log(fmt.Sprintf("sandbox: provider %s tried to reach %s and was refused. To allow it, add %q to $allow.net of the provider.", local, host, host))
	}
	var jailLog string
	var once sync.Once
	after := func() {
		once.Do(func() {
			if b, err := os.ReadFile(filepath.Join(tmp, "jail.log")); err == nil {
				jailLog = strings.TrimSpace(string(b))
			}
			if mode == "learn" {
				if seen := capture.Seen(); len(seen) > 0 {
					sort.Strings(seen)
					q := make([]string, len(seen))
					for i, h := range seen {
						q[i] = strconv.Quote(h)
					}
					m.Log(fmt.Sprintf("sandbox: provider %s reached %d hosts: $allow: net: [%s]", local, len(seen), strings.Join(q, ", ")))
				}
			}
			capture.Close()
			if m.Env.Get("PRAVO_SANDBOX_KEEP") == "" {
				os.RemoveAll(base)
			}
		})
	}
	bundle := filepath.Join(ctl, "ca.pem")
	if b, err := os.ReadFile(capture.CAFile()); err != nil {
		after()
		return fail(err)
	} else if err := os.WriteFile(bundle, b, 0o644); err != nil {
		after()
		return fail(err)
	}
	if err := capture.ListenUnix(filepath.Join(ctl, "proxy.sock")); err != nil {
		after()
		return fail(err)
	}
	switch runtime.GOOS {
	case "linux":
	case "darwin":
		// Seatbelt: one profile for the files and the network, the provider reaches the proxy on its real port
		g := sandbox.Grants{Run: append([]string{filepath.Dir(binary)}, sandbox.Paths(dir, home, pol.Run)...), Read: append([]string{ctl}, sandbox.Paths(dir, home, pol.Read)...),
			Write: append([]string{tmp}, sandbox.Paths(dir, home, pol.Write)...), ProxyPort: capture.Port(), Connect: pol.Connect}
		argv := []string{"/usr/bin/sandbox-exec", "-p", sandbox.SeatbeltProfile(g), binary}
		extra := append(capture.EnvAt("127.0.0.1:"+strconv.Itoa(capture.Port()), bundle), "TMPDIR="+tmp, "HOME="+tmp, "PLUGIN_UNIX_SOCKET_DIR="+tmp)
		return m.finishSandboxed(local, argv, extra, pol, capture, after, nil)
	default:
		after()
		return fail(fmt.Errorf("this system (%s) has no sandbox that pravo can use", runtime.GOOS))
	}
	jm := m.Env.Get("PRAVO_SANDBOX_MODE")
	if jm == "" {
		jm = "full"
	}
	port := sandboxProxyPort
	if jm == "landlock" {
		port = capture.Port() // no namespace: the provider reaches the proxy on its real port
	}
	argv := []string{exe, "__sandbox", "--mode", jm, "--tmp", tmp, "--ctl", ctl, "--root", newroot, "--proxy-port", strconv.Itoa(port),
		"--log", filepath.Join(tmp, "jail.log"), "--rx", filepath.Dir(binary)}
	for _, p := range sandbox.Paths(dir, home, pol.Run) {
		argv = append(argv, "--rx", p)
	}
	for _, p := range sandbox.Paths(dir, home, pol.Read) {
		argv = append(argv, "--ro", p)
	}
	for _, p := range sandbox.Paths(dir, home, pol.Write) {
		argv = append(argv, "--rw", p)
	}
	for _, p := range pol.Connect {
		argv = append(argv, "--connect", strconv.Itoa(p))
	}
	argv = append(argv, strings.Fields(m.Env.Get("PRAVO_SANDBOX_FLAGS"))...) // experiments: --no-seccomp and the like
	argv = append(argv, "--", binary)
	extra := append(capture.EnvAt("127.0.0.1:"+strconv.Itoa(port), bundle), "TMPDIR="+tmp, "HOME="+tmp, "PLUGIN_UNIX_SOCKET_DIR="+tmp)
	return m.finishSandboxed(local, argv, extra, pol, capture, after, func() string { return jailLog })
}

// finishSandboxed starts the command of the launcher and wraps the provider it brings up.
func (m *Providers) finishSandboxed(local string, argv, extra []string, pol sandbox.Policy, capture *netcap.Capture, after func(), launcherLog func() string) (plugin.Provider, error) {
	p, err := plugin.StartSandboxed(argv, plugin.Logger(m.Env.Get("PRAVO_LOG")), m.Env, extra, pol.FilterEnv, after)
	if err != nil {
		if launcherLog != nil {
			if l := launcherLog(); l != "" {
				err = fmt.Errorf("%w: %s", err, l)
			}
		}
		return nil, err
	}
	w, err := plugin.Wrap(p, local, m.recording())
	if err != nil {
		after()
		return nil, err
	}
	if _, ok := w.(*plugin.Traced); ok {
		plugin.AttachCapture(w, capture)
	}
	return w, nil
}
