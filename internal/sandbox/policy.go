// Package sandbox runs a provider with the least access that the specification grants it, with the primitives of the
// operating system and nothing else: Landlock, seccomp and namespaces on Linux, Seatbelt on macOS. A prototype.
package sandbox

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Policy is what a provider may reach, as the $allow of its declaration spells it out. Everything that is not named is
// refused: the environment, the files, the hosts.
type Policy struct {
	// Env lists the variables of the environment that the provider is given. A trailing * stands for any run of
	// characters, so AWS_* gives every variable of the AWS SDK.
	Env []string `json:"env,omitempty"`
	// Read and Write are files and directories; ~ is the home directory of the person who runs pravo. A provider may
	// write where it may read: the directory is then read and write.
	Read  []string `json:"read,omitempty"`
	Write []string `json:"write,omitempty"`
	// Run lists directories whose programs the provider may start.
	Run []string `json:"run,omitempty"`
	// Net lists the hosts the provider may reach over the network, as the proxy of pravo sees them: a name for port 443,
	// name:port for any other. *.example.com stands for every name below example.com.
	Net []string `json:"net,omitempty"`
	// Connect lists ports of the loopback interface of this machine, such as an emulator of a cloud on localhost.
	Connect []int `json:"connect,omitempty"`
}

// baseEnv is what every provider is given besides what it lists: how to print, and the level of its own log.
var baseEnv = []string{"LANG", "LC_*", "TZ", "TF_LOG*", "TF_PLUGIN_MAGIC_COOKIE", "PLUGIN_*"}

// FilterEnv returns the variables of environ that the policy names, and those every provider is given. It is the one
// part of the sandbox that needs nothing from the operating system, so it holds everywhere.
func (p Policy) FilterEnv(environ []string) []string {
	var out []string
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if matchAny(baseEnv, name) || matchAny(p.Env, name) {
			out = append(out, kv)
		}
	}
	return out
}

func matchAny(patterns []string, name string) bool {
	for _, pat := range patterns {
		if match(pat, name) {
			return true
		}
	}
	return false
}

// match is a name against a pattern whose only wildcard is a trailing *.
func match(pat, name string) bool {
	if strings.HasSuffix(pat, "*") {
		return strings.HasPrefix(name, strings.TrimSuffix(pat, "*"))
	}
	return pat == name
}

// Paths expands ~ and makes every path absolute, relative to dir, and drops duplicates.
func Paths(dir, home string, in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range in {
		switch {
		case p == "~":
			p = home
		case strings.HasPrefix(p, "~/"):
			p = filepath.Join(home, p[2:])
		case !filepath.IsAbs(p):
			p = filepath.Join(dir, p)
		}
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// Home is the home directory of the person who runs pravo.
func Home() string {
	h, _ := os.UserHomeDir()
	return h
}

// HostAllowed reports whether host, as the proxy writes it, is among the Net entries of the policy.
func (p Policy) HostAllowed(host string) bool {
	for _, n := range p.Net {
		if n == host {
			return true
		}
		if strings.HasPrefix(n, "*.") && strings.HasSuffix(host, n[1:]) && !strings.Contains(host, ":") {
			return true
		}
	}
	return false
}
