package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pravo-systems/pravo/internal/protect"
	"github.com/pravo-systems/pravo/internal/sandbox"
)

// grants are the files that a sandboxed provider is given, each at its real path.
type grants struct {
	run, read, write []string
	links            [][2]string // a path as $allow or pravo names it, and the real path it leads to
}

// resolveGrants follows the links in the paths of $allow and refuses a grant with which a provider could give itself more
// than $allow lists: by writing the specification that holds it, or by leaving a link where the next run looks for a grant.
func (r *sandboxRun) resolveGrants() (grants, error) {
	var g grants
	writable := r.writable()
	add := func(list *[]string, key, p string) error {
		to, via := realPath(p)
		for _, l := range via {
			for _, w := range writable {
				if isWithin(l, w) && l != w && !isWithin(to, w) {
					return fmt.Errorf("$allow.%s: %s goes through the link %s to %s, and the link is in %s, which a provider may write", key, p, l, to, w)
				}
			}
		}
		if to != p {
			g.links = append(g.links, [2]string{p, to})
		}
		*list = append(*list, to)
		return nil
	}
	if err := add(&g.run, "run", filepath.Dir(r.binary)); err != nil {
		return g, err
	}
	for _, k := range []struct {
		key string
		in  []string
		to  *[]string
	}{{"run", r.pol.Run, &g.run}, {"read", r.pol.Read, &g.read}, {"write", r.pol.Write, &g.write}} {
		for _, p := range sandbox.Paths(r.dir, r.home, k.in) {
			if err := add(k.to, k.key, p); err != nil {
				return g, err
			}
		}
	}
	for _, w := range g.write {
		if err := r.mayWrite(w); err != nil {
			return g, err
		}
	}
	// "out/" is a directory, and the provider cannot make it: what is above it is not its to write
	for _, p := range r.pol.Write {
		if strings.HasSuffix(p, "/") {
			for _, abs := range sandbox.Paths(r.dir, r.home, []string{p}) {
				if err := os.MkdirAll(realOf(abs), 0o755); err != nil {
					return g, fmt.Errorf("$allow.write: %w", err)
				}
			}
		}
	}
	return g, nil
}

// writable is every path that a provider of the root may write, not this one alone.
func (r *sandboxRun) writable() []string {
	var out []string
	for _, d := range r.m.Root.ProviderDecls {
		for _, p := range sandbox.Paths(r.dir, r.home, d.Allow.Write) {
			out = append(out, realOf(p))
		}
	}
	return out
}

// mayWrite refuses to let a provider write what decides what it may do: the specification, its lock file and its modules,
// the state, the keys of the person, and the programs that pravo starts.
func (r *sandboxRun) mayWrite(w string) error {
	root := r.m.Root
	mod := root.ModRoot
	if mod == "" {
		mod = r.dir
	}
	type kept struct{ path, what string }
	keep := []kept{
		{r.dir, "the specification"}, {filepath.Join(r.dir, ".git"), "the repository"},
		{mod, "the module of the specification"}, {filepath.Join(mod, "cue.mod"), "the modules of the specification"}, {filepath.Join(mod, ".git"), "the repository"},
	}
	for _, rp := range r.m.Resolved {
		if rp.Path != "" {
			keep = append(keep, kept{filepath.Dir(rp.Path), "a provider"})
		}
	}
	if dir, err := protect.ConfigDir(r.m.Env); err == nil {
		keep = append(keep, kept{dir, "the keys of pravo"})
	}
	for _, f := range root.Sources {
		keep = append(keep, kept{f, "the specification"})
	}
	if !root.State.Remote() && root.StatePath != "" {
		keep = append(keep, kept{under(r.dir, root.StatePath), "the state"})
	}
	if root.AccessDir != "" {
		keep = append(keep, kept{under(r.dir, root.AccessDir), "the list of who may read the state"})
	}
	if exe, err := os.Executable(); err == nil {
		keep = append(keep, kept{exe, "pravo itself"})
	}
	for _, k := range keep {
		at := realOf(k.path)
		// Below the root and the module a directory may be given; below the others nothing may.
		if isWithin(at, w) || (isWithin(w, at) && at != realOf(r.dir) && at != realOf(mod)) {
			return fmt.Errorf("$allow.write: %s would let the provider change %s (%s), and with it what it may do. Give it a directory of its own, such as \"./out/\"", w, k.what, k.path)
		}
	}
	return nil
}

// realOf is the path that realPath finds.
func realOf(p string) string {
	to, _ := realPath(p)
	return to
}

func under(dir, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}

// isWithin reports whether p is dir or below it. Both are clean and absolute.
func isWithin(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// realPath follows every link of an absolute path, and returns the real path and the real place of each link it went
// through. What does not exist is kept as it is written.
func realPath(p string) (string, []string) {
	const sep = string(filepath.Separator)
	vol := filepath.VolumeName(p)
	cur, rest := vol+sep, strings.Split(strings.Trim(p[len(vol):], sep), sep)
	var links []string
	for len(rest) > 0 {
		next := filepath.Join(cur, rest[0])
		rest = rest[1:]
		st, err := os.Lstat(next)
		if err != nil {
			return filepath.Join(append([]string{next}, rest...)...), links
		}
		if st.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		to, err := os.Readlink(next)
		if links = append(links, next); err != nil || len(links) > 64 {
			return filepath.Join(append([]string{next}, rest...)...), links
		}
		if filepath.IsAbs(to) {
			vol = filepath.VolumeName(to)
			cur, to = vol+sep, to[len(vol):]
		}
		// ".." is taken after the links before it are followed, as the system takes it
		rest = append(strings.Split(strings.Trim(to, sep), sep), rest...)
	}
	return cur, links
}
