package engine

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/plugin"
	"github.com/pravo-systems/pravo/internal/plugin/netcap"
	"github.com/pravo-systems/pravo/internal/sandbox"
)

// The sandbox of a provider: what it may reach is the $allow of its declaration, and $settings.sandbox (or PRAVO_SANDBOX)
// switches it on.
//
//	on     a provider runs with the files, the variables of the environment and the hosts that its $allow names, and with
//	       nothing else. A provider that cannot be confined is not started.
//	learn  as on, except that every host is let through, and pravo prints the $allow.net that would have let the run through.

// sandboxProxyPort is the port of the loopback of the sandbox that leads to the proxy of pravo.
const sandboxProxyPort = 3128

func (m *Providers) sandboxMode() string {
	mode := m.Env.Get("PRAVO_SANDBOX")
	if mode == "" && m.Root != nil {
		mode = m.Root.Sandbox
	}
	switch mode {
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

// sandboxRun is one provider on its way into a sandbox: the directories it is given, and the proxy that is its only way out.
type sandboxRun struct {
	m       *Providers
	local   string
	mode    string
	pol     sandbox.Policy
	dir     string // the root of the specification
	home    string
	binary  string
	grants  grants
	base    string // the directory that holds the three below
	tmp     string // read and write: the socket of the plugin protocol, and what the provider keeps
	ctl     string // read: the socket of the proxy and the bundle of authorities
	newroot string // the empty directory that becomes the root of the sandbox (Linux)
	bundle  string
	capture *netcap.Capture
	log     string // what the launcher said when the provider did not start
	once    sync.Once
}

// startSandboxed starts the provider confined to its $allow.
func (m *Providers) startSandboxed(key string, rp *ResolvedProvider, mode string) (plugin.Provider, error) {
	local := config.LocalName(key)
	home, _ := m.Env.UserHomeDir()
	r := &sandboxRun{m: m, local: local, mode: mode, pol: m.policyOf(key), home: home}
	if err := r.prepare(rp); err != nil {
		return nil, fmt.Errorf("provider %s: not sandboxed: %w (the sandbox is on, and a provider is not started without one)", local, err)
	}
	argv, extra, err := r.command()
	if err != nil {
		r.done()
		return nil, fmt.Errorf("provider %s: not sandboxed: %w (the sandbox is on, and a provider is not started without one)", local, err)
	}
	p, err := plugin.StartSandboxed(argv, plugin.Logger(m.Env.Get("PRAVO_LOG")), m.Env, extra, r.pol.FilterEnv, r.done)
	if err != nil {
		if r.log != "" {
			err = fmt.Errorf("%w: %s", err, r.log)
		}
		return nil, err
	}
	w, err := plugin.Wrap(p, local, m.recording())
	if err != nil {
		r.done()
		return nil, err
	}
	if _, ok := w.(*plugin.Traced); ok {
		plugin.AttachCapture(w, r.capture)
	}
	return w, nil
}

// prepare makes the directories of the run and the proxy, with the hosts of $allow.net as the only ones it lets through.
func (r *sandboxRun) prepare(rp *ResolvedProvider) error {
	var err error
	if r.dir, err = filepath.Abs(r.m.Root.Dir); err != nil {
		return err
	}
	if r.binary, err = filepath.Abs(rp.Path); err != nil {
		return err
	}
	if rel, err := filepath.Rel(filepath.Dir(r.binary), r.dir); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		return fmt.Errorf("the provider is in %s, which holds the root: a sandboxed provider has a directory of its own", filepath.Dir(r.binary))
	}
	if r.grants, err = r.resolveGrants(); err != nil {
		return err
	}
	if r.base, err = os.MkdirTemp(r.m.Env.Get("PRAVO_SANDBOX_TMP"), "pj"); err != nil {
		return err
	}
	r.base = realOf(r.base)
	r.tmp, r.ctl, r.newroot = filepath.Join(r.base, "t"), filepath.Join(r.base, "c"), filepath.Join(r.base, "r")
	for _, d := range []string{r.tmp, r.ctl, r.newroot} {
		if err := os.Mkdir(d, 0o700); err != nil {
			r.done()
			return err
		}
	}
	if r.capture, err = netcap.New(r.m.Env); err != nil {
		r.done()
		return err
	}
	if r.mode != "learn" {
		r.capture.Allow = r.pol.HostAllowed
	}
	r.capture.OnSealed = func(host string) {
		r.m.Log(fmt.Sprintf("sandbox: provider %s does not trust the certificate of pravo's proxy for %s, so pravo lets these connections through unread: it sees the host and not the requests.", r.local, host))
	}
	r.capture.OnRefuse = func(host, _ string) {
		r.m.Log(fmt.Sprintf("sandbox: provider %s tried to reach %s and was refused. To allow it, add %q to $allow.net of the provider.", r.local, host, host))
	}
	r.bundle = filepath.Join(r.ctl, "ca.pem")
	ca, err := os.ReadFile(r.capture.CAFile())
	if err == nil {
		err = os.WriteFile(r.bundle, ca, 0o644)
	}
	if err != nil {
		r.done()
	}
	return err
}

// command is the command of the launcher that ends with the provider, and the variables the provider is given besides
// the ones that $allow.env lists.
func (r *sandboxRun) command() ([]string, []string, error) {
	switch runtime.GOOS {
	case "linux":
		return r.linuxCommand()
	case "darwin":
		argv, extra := r.darwinCommand()
		return argv, extra, nil
	}
	return nil, nil, fmt.Errorf("this system (%s) has no sandbox that pravo can use", runtime.GOOS)
}

// linuxCommand is pravo started again as the launcher: Landlock and seccomp, and in full mode namespaces, which leave the
// provider the proxy as its only way out.
func (r *sandboxRun) linuxCommand() ([]string, []string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	if err := r.capture.ListenUnix(filepath.Join(r.ctl, "proxy.sock")); err != nil {
		return nil, nil, err
	}
	mode := r.m.Env.Get("PRAVO_SANDBOX_MODE")
	if mode == "" {
		mode = "full"
	}
	port := sandboxProxyPort
	if mode == "landlock" {
		port = r.capture.Port() // no namespace: the provider reaches the proxy on its real port
	}
	argv := []string{exe, "__sandbox", "--mode", mode, "--tmp", r.tmp, "--ctl", r.ctl, "--root", r.newroot, "--proxy-port", strconv.Itoa(port),
		"--log", filepath.Join(r.tmp, "jail.log")}
	for _, g := range []struct {
		flag  string
		paths []string
	}{{"--rx", r.grants.run}, {"--ro", r.grants.read}, {"--rw", r.grants.write}} {
		for _, p := range g.paths {
			argv = append(argv, g.flag, p)
		}
	}
	for _, l := range r.grants.links {
		argv = append(argv, "--link", l[0], "--target", l[1])
	}
	for _, p := range r.pol.Connect {
		argv = append(argv, "--connect", strconv.Itoa(p))
	}
	argv = append(argv, strings.Fields(r.m.Env.Get("PRAVO_SANDBOX_FLAGS"))...) // experiments: --no-seccomp and the like
	argv = append(argv, "--", r.binary)
	return argv, r.providerEnv(port), nil
}

// darwinCommand is the provider under sandbox-exec with one Seatbelt profile for the files and the network.
func (r *sandboxRun) darwinCommand() ([]string, []string) {
	port := r.capture.Port()
	g := sandbox.Grants{
		Run:       r.grants.run,
		Read:      append([]string{r.ctl}, r.grants.read...),
		Write:     append([]string{r.tmp}, r.grants.write...),
		ProxyPort: port, Connect: r.pol.Connect,
	}
	return []string{"/usr/bin/sandbox-exec", "-p", sandbox.SeatbeltProfile(g), r.binary}, r.providerEnv(port)
}

// providerEnv is how the provider finds the proxy and where it may write.
func (r *sandboxRun) providerEnv(port int) []string {
	env := r.capture.EnvAt("127.0.0.1:"+strconv.Itoa(port), r.bundle)
	return append(env, "TMPDIR="+r.tmp, "HOME="+r.tmp, "PLUGIN_UNIX_SOCKET_DIR="+r.tmp)
}

// done runs once, when the provider process is gone, whether it started or not.
func (r *sandboxRun) done() {
	r.once.Do(func() {
		r.log = launcherLog(filepath.Join(r.tmp, "jail.log"))
		if r.capture != nil {
			if r.mode == "learn" {
				r.tellHosts()
			}
			r.capture.Close()
		}
		if r.m.Env.Get("PRAVO_SANDBOX_KEEP") == "" {
			_ = os.RemoveAll(r.base)
		}
	})
}

// tellHosts prints the $allow.net that would have let the run through.
func (r *sandboxRun) tellHosts() {
	seen := r.capture.Seen()
	if len(seen) == 0 {
		return
	}
	sort.Strings(seen)
	q := make([]string, len(seen))
	for i, h := range seen {
		q[i] = strconv.Quote(h)
	}
	r.m.Log(fmt.Sprintf("sandbox: provider %s reached %d hosts: $allow: net: [%s]", r.local, len(seen), strings.Join(q, ", ")))
}

// launcherLog is what the launcher wrote before it gave up. The file is in the directory that the provider may write, so
// it is read only when it is a plain file, and not beyond what a launcher has to say: a link would have pravo read a file
// that the provider may not, and a pipe would hold pravo up.
func launcherLog(path string) string {
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 16<<10))
	return strings.TrimSpace(string(b))
}
