//go:build linux && !amd64 && !arm64

package sandbox

import "errors"

// seccomp has no filter for this architecture, so a provider is not started: a sandbox without one would leave open
// what Landlock does not cover.
func seccomp() error {
	return errors.New("no seccomp filter for this architecture (amd64 and arm64 have one)")
}
