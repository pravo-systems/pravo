//go:build darwin

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// catUnder executes /bin/cat of a file under the profile and reports whether it succeeded.
func catUnder(t *testing.T, profile, file string) bool {
	t.Helper()
	return exec.Command("/usr/bin/sandbox-exec", "-p", profile, "/bin/cat", file).Run() == nil
}

func TestSeatbeltGrants(t *testing.T) {
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
		t.Skip("no sandbox-exec")
	}
	base := t.TempDir() // under /var/folders: a symlinked path
	granted, outside := filepath.Join(base, "granted"), filepath.Join(base, "outside")
	for _, d := range []string{granted, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	profile := SeatbeltProfile(Grants{Run: []string{"/bin"}, Read: []string{granted}, ProxyPort: 1})
	if !catUnder(t, profile, filepath.Join(granted, "f")) {
		t.Error("a file in a granted path (given through a symlink) must be readable")
	}
	if catUnder(t, profile, filepath.Join(outside, "f")) {
		t.Error("a file outside the grants must not be readable")
	}
}
