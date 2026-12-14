package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"

	"github.com/pravo-systems/pravo/internal/config"
	"github.com/pravo-systems/pravo/internal/registry"
)

// A policy that names the publisher's key refuses a plan whose lock file names another, and a
// provider that the lock file does not pin counts as having no key.
func TestProviderPinPolicyJudgesTheLockFile(t *testing.T) {
	dir := t.TempDir()
	src := registry.Source{Host: "example.test", Namespace: "x", Type: "fake"}
	write := func(signer string) {
		lock := &Lock{Providers: map[string]*LockEntry{src.String(): {Version: "1.2.3", Hashes: map[string]string{SignerKey: signer, "linux_amd64": "sha256:aa"}}}}
		if err := lock.Write(dir); err != nil {
			t.Fatal(err)
		}
	}
	resolved := map[string]*ResolvedProvider{"fake": {Req: &config.ProviderReq{LocalName: "fake", Source: src}, Version: "1.2.3"}}

	write("SHA256:good")
	text := ProviderPinPolicy("estate", dir, resolved)
	for _, want := range []string{"package estate", `providers: "fake": "1.2.3"`, `signer: "SHA256:good"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("policy lacks %q:\n%s", want, text)
		}
	}
	ctx := cuecontext.New()
	rule := ctx.CompileString(strings.SplitN(text, "rule: ", 2)[1][:strings.LastIndex(strings.SplitN(text, "rule: ", 2)[1], "}\n}")+1])
	if err := rule.Err(); err != nil {
		t.Fatal(err)
	}
	if p := CheckRule(ctx, "provider_pins", strings.SplitN(text, "rule: ", 2)[1][:strings.LastIndex(strings.SplitN(text, "rule: ", 2)[1], "}\n}")+1]); p != nil {
		t.Fatalf("the pin does not fit the plan document: %s", p.Message)
	}

	judge := func(locks map[string]ProviderLockView) error {
		doc := ctx.CompileString("{providers: fake: \"1.2.3\"}")
		for local, l := range locks {
			doc = doc.FillPath(cue.ParsePath("provider_locks."+local+".signer"), l.Signer)
		}
		return rule.Unify(doc).Validate(cue.Concrete(true))
	}
	if err := judge(ProviderLocks(dir, resolved)); err != nil {
		t.Fatalf("the lock file that was pinned is refused: %v", err)
	}
	write("SHA256:other")
	if err := judge(ProviderLocks(dir, resolved)); err == nil {
		t.Fatal("a lock file with another key was let through")
	}
	if err := os.Remove(filepath.Join(dir, LockFileName)); err != nil {
		t.Fatal(err)
	}
	if err := judge(ProviderLocks(dir, resolved)); err == nil {
		t.Fatal("a provider with no lock entry was let through")
	}
}
