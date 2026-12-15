//go:build !linux

package sandbox

import "os"

// Main is the launcher; this system has none, and a provider is not started without one.
func Main(args []string) int {
	os.Stderr.WriteString("pravo sandbox: no launcher on this system\n")
	return 111
}
