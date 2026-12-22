package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/env"
	"github.com/pravo-systems/pravo/internal/sandbox"
)

// grantsFor resolves the grants of the first of the policies, in a root whose providers have all of them.
func grantsFor(t *testing.T, dir string, pols ...sandbox.Policy) (grants, error) {
	t.Helper()
	root := &config.Root{Dir: dir, ModRoot: dir, StatePath: "pravo.state", Sources: []string{filepath.Join(dir, "main.cue"), filepath.Join(dir, "net", "net.cue")}}
	for i, p := range pols {
		root.ProviderDecls = append(root.ProviderDecls, &config.ProviderDecl{Key: string(rune('a' + i)), Allow: p})
	}
	bin := filepath.Join(filepath.Dir(dir), "providers", "local")
	m := &Providers{Root: root, Env: env.OS(), Resolved: map[string]*ResolvedProvider{"local": {Path: filepath.Join(bin, "provider")}}}
	r := &sandboxRun{m: m, dir: dir, home: filepath.Join(filepath.Dir(dir), "home"), binary: filepath.Join(bin, "provider"), pol: pols[0]}
	return r.resolveGrants()
}

func sandboxRoot(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no sandbox on Windows")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "root")
	for _, d := range []string{"net", "out", "cue.mod", "pravo.state"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A provider that may write what holds its $allow gives itself the rest of the machine on the next run.
func TestAProviderMayNotWriteWhatConfinesIt(t *testing.T) {
	dir := sandboxRoot(t)
	exe, _ := os.Executable()
	for _, p := range []string{".", "..", "/", "~/..", "main.cue", "net", "cue.mod", "cue.mod/gen", ".git", ".git/hooks", "pravo.state", "pravo.state/plans",
		"../providers", "../providers/local", exe} {
		if _, err := grantsFor(t, dir, sandbox.Policy{Write: []string{p}}); err == nil || !strings.Contains(err.Error(), "a directory of its own") {
			t.Errorf("write %q: %v, want it refused", p, err)
		}
	}
	for _, p := range []string{"out", "new.txt", "../elsewhere"} {
		if _, err := grantsFor(t, dir, sandbox.Policy{Write: []string{p}}); err != nil {
			t.Errorf("write %q: %v", p, err)
		}
	}
	if _, err := grantsFor(t, dir, sandbox.Policy{Write: []string{"./made/here/"}}); err != nil {
		t.Error(err)
	}
	if st, err := os.Stat(filepath.Join(dir, "made", "here")); err != nil || !st.IsDir() {
		t.Errorf("a directory with a / at its end is not made: %v", err)
	}
}

// A link that a provider left in its own directory does not turn a grant into another one.
func TestAPlantedLinkDoesNotWidenAGrant(t *testing.T) {
	dir := sandboxRoot(t)
	secret := filepath.Join(filepath.Dir(dir), "secret")
	if err := os.Mkdir(secret, 0o700); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"out/in": secret, "out/up": "../../secret", "out/near": "data", "mine": secret, "hop": "out/in"} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	out := []string{"out"}
	for name, pols := range map[string][]sandbox.Policy{
		"read":                         {{Write: out, Read: []string{"out/in"}}},
		"read below it":                {{Write: out, Read: []string{"out/in/key"}}},
		"run":                          {{Write: out, Run: []string{"out/in"}}},
		"write":                        {{Write: []string{"out", "out/in"}}},
		"a relative link":              {{Write: out, Read: []string{"out/up"}}},
		"of another provider":          {{Read: []string{"out/in"}}, {Write: out}},
		"through a link of the person": {{Read: []string{"hop"}}, {Write: out}},
	} {
		if _, err := grantsFor(t, dir, pols...); err == nil || !strings.Contains(err.Error(), "which a provider may write") {
			t.Errorf("%s: %v, want it refused", name, err)
		}
	}
	// a link that stays in the directory leads nowhere new, and a link of the person is theirs to make
	g, err := grantsFor(t, dir, sandbox.Policy{Write: out, Read: []string{"out/near", "mine"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{secret, filepath.Join(dir, "out", "data")}; strings.Join(g.read, " ") != strings.Join(want, " ") && strings.Join(g.read, " ") != want[1]+" "+want[0] {
		t.Errorf("read %v, want the real paths %v", g.read, want)
	}
	if len(g.links) != 2 {
		t.Errorf("links %v, want the two that were followed", g.links)
	}
}

// Two instances of one provider have an $allow each.
func TestEachInstanceHasItsOwnAllow(t *testing.T) {
	root := &config.Root{ProviderDecls: []*config.ProviderDecl{
		{Key: "local.a", Allow: sandbox.Policy{Net: []string{"a.example"}}},
		{Key: "local.b", Allow: sandbox.Policy{Net: []string{"b.example"}}},
	}}
	var got []string
	m := &Providers{Root: root}
	for _, k := range []string{"local.a", "local.b", "local"} {
		got = append(got, strings.Join(m.policyOf(k).Net, ","))
	}
	if strings.Join(got, "|") != "a.example|b.example|" {
		t.Errorf("policies %q", got)
	}
}

func TestLauncherLogIsAPlainFile(t *testing.T) {
	dir := sandboxRoot(t)
	secret, link, plain := filepath.Join(dir, "secret"), filepath.Join(dir, "link"), filepath.Join(dir, "plain")
	if err := os.WriteFile(secret, []byte("the key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte(" stage 2: no\n"+strings.Repeat("x", 1<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := launcherLog(link); got != "" {
		t.Errorf("a link is followed: %q", got)
	}
	if got := launcherLog(plain); !strings.HasPrefix(got, "stage 2: no") || len(got) > 16<<10 {
		t.Errorf("%d bytes of the log", len(got))
	}
}
