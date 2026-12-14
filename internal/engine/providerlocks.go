package engine

import (
	"sort"
	"strconv"
	"strings"
)

// ProviderLockView is what the lock file pins for the version of a provider that a run uses,
// as the document of a plan shows it, so that a policy can pin it.
//
//	signer  the fingerprint of the key that signed the checksum list of the version
//	hashes  the sha256 of the archive of each platform, and the digest of the unpacked
//	        executable under "binary:PLATFORM"
//
// A policy that sets provider_locks.aws.signer to the key of an admin's choice refuses a plan
// whose lock file names another one. That is the guard against a lock file edited in a pull
// request to point at other bytes: the lock file is a file in the repository, and the policy is
// a signed object in the state that an admin approves.
type ProviderLockView struct {
	Signer string            `json:"signer"`
	Hashes map[string]string `json:"hashes,omitempty"`
}

// providerLocks reads the lock file of the root and returns the entry of each provider that
// the run resolved, by local name.
func (e *Engine) providerLocks() map[string]ProviderLockView {
	if e == nil || e.Root == nil || e.Providers == nil {
		return nil
	}
	return ProviderLocks(e.Root.Dir, e.Providers.Resolved)
}

// ProviderLocks is providerLocks for a directory that holds a lock file and the providers
// that were resolved against it.
func ProviderLocks(dir string, resolved map[string]*ResolvedProvider) map[string]ProviderLockView {
	if len(resolved) == 0 {
		return nil
	}
	lock, err := ReadLock(dir)
	if err != nil {
		return nil
	}
	out := map[string]ProviderLockView{}
	for local, rp := range resolved {
		// A provider that the lock file does not pin at this version still has an entry, with an
		// empty signer, so that a rule that names a key refuses it instead of passing unseen.
		v := ProviderLockView{}
		ent, ok := lock.Providers[rp.Req.Source.String()]
		if !ok || ent.Version != rp.Version {
			out[local] = v
			continue
		}
		v.Signer = ent.Hashes[SignerKey]
		for k, h := range ent.Hashes {
			if k == SignerKey {
				continue
			}
			if v.Hashes == nil {
				v.Hashes = map[string]string{}
			}
			v.Hashes[k] = h
		}
		out[local] = v
	}
	return out
}

// ProviderPinPolicy is the text of a policy that pins the lock entry of each provider in use:
// the version and the signing key of the publisher. The hash of an archive is left out because
// it differs between platforms and grows as more are locked; the key and the version are the
// publisher's identity of the release.
func ProviderPinPolicy(pkg, dir string, resolved map[string]*ResolvedProvider) string {
	locks := ProviderLocks(dir, resolved)
	names := make([]string, 0, len(locks))
	for n := range locks {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("package " + pkg + "\n\nimport \"pravo.dev/pravo\"\n\n")
	b.WriteString("// Pins the providers in pravo.lock.cue. Changing the version or the publisher's key in the\n")
	b.WriteString("// lock file makes every plan fail until this policy is changed, which needs an approval.\n")
	b.WriteString("provider_pins: pravo.#Policy & {\n\trule: {\n")
	for _, n := range names {
		l := locks[n]
		if l.Signer == "" {
			continue
		}
		b.WriteString("\t\tproviders: " + strconv.Quote(n) + ": " + strconv.Quote(resolved[n].Version) + "\n")
		b.WriteString("\t\tprovider_locks: " + strconv.Quote(n) + ": signer: " + strconv.Quote(l.Signer) + "\n")
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}
