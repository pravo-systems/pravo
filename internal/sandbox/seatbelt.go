package sandbox

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Grants is what a provider may touch, as absolute paths, and the one TCP port it may connect to.
type Grants struct {
	Run, Read, Write []string
	ProxyPort        int   // the proxy of pravo on the loopback address
	Connect          []int // loopback ports of this machine
}

// SeatbeltProfile is the profile of macOS's sandbox (sandbox-exec -p PROFILE -- provider) that gives a provider what
// Grants lists. Seatbelt filters by path and by remote address, so one profile covers the files and the network, and it
// refuses pathname unix sockets too, which Landlock does not. Run on a Mac (macOS, Apple silicon) on 2026-12-15:
// it needed the unix-socket bind and the resolved links below; with them the getting-started example plans and applies.
func SeatbeltProfile(g Grants) string {
	// Seatbelt matches the real path: /var is a link to /private/var, so a grant is written with its links resolved
	q := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p) + `"`
	}
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("(version 1)")
	w("(deny default)")
	w(";; a Go program needs these of the system, and no more")
	w("(allow process-fork)")
	w("(allow signal (target self))")
	w("(allow sysctl-read)")
	w("(allow mach-lookup (global-name \"com.apple.system.opendirectoryd.libinfo\") (global-name \"com.apple.SystemConfiguration.configd\") (global-name \"com.apple.trustd\") (global-name \"com.apple.system.logger\"))")
	w("(allow file-read* (literal \"/\") (subpath \"/usr/lib\") (subpath \"/System/Library\") (subpath \"/private/var/db/timezone\") (literal \"/var\") (literal \"/tmp\") (literal \"/etc\") (literal \"/dev/null\") (literal \"/dev/urandom\") (literal \"/private/etc/hosts\") (literal \"/private/etc/resolv.conf\"))")
	w("(allow file-write* (literal \"/dev/null\"))")
	w(";; what the specification grants")
	sorted := func(in []string) []string { out := append([]string(nil), in...); sort.Strings(out); return out }
	for _, p := range sorted(g.Run) {
		w("(allow process-exec (subpath %s))", q(p))
		w("(allow file-read* (subpath %s))", q(p))
	}
	for _, p := range sorted(g.Read) {
		w("(allow file-read* (subpath %s))", q(p))
	}
	for _, p := range sorted(g.Write) {
		w("(allow file-read* file-write* (subpath %s))", q(p))
		w("(allow network-bind (local unix-socket (subpath %s)))", q(p)) // go-plugin's socket
	}
	w(";; the network: the proxy of pravo and the ports that were granted, on this machine only")
	w("(allow network-outbound (remote ip \"localhost:%d\"))", g.ProxyPort)
	ports := append([]int(nil), g.Connect...)
	sort.Ints(ports)
	for _, p := range ports {
		w("(allow network-outbound (remote ip \"localhost:%d\"))", p)
	}
	w("(allow network-bind (local ip \"localhost:*\"))")
	w("(allow network-inbound (local ip \"localhost:*\"))")
	return b.String()
}
