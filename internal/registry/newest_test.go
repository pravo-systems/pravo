package registry

import (
	"testing"

	"github.com/hashicorp/go-version"
)

func TestNewestLeavesPreReleasesToThoseWhoAskForThem(t *testing.T) {
	infos := []VersionInfo{{Version: "3.6.0"}, {Version: "3.5.1"}, {Version: "4.0.0-beta1"}}
	cases := []struct{ constraint, want string }{
		{"", "3.6.0"},                     // not pinned: the newest release, not the beta
		{">= 3.0", "3.6.0"},               // a range does not name one either
		{">= 4.0.0-beta1", "4.0.0-beta1"}, // asked for by name
		{"~> 3.5", "3.6.0"},
	}
	for _, c := range cases {
		var cons version.Constraints
		if c.constraint != "" {
			var err error
			if cons, err = version.NewConstraint(c.constraint); err != nil {
				t.Fatal(err)
			}
		}
		if got := newest(infos, cons, c.constraint, Platform{}); got != c.want {
			t.Errorf("constraint %q: got %q, want %q", c.constraint, got, c.want)
		}
	}
	only := []VersionInfo{{Version: "1.0.0-rc1"}}
	if got := newest(only, nil, "", Platform{}); got != "1.0.0-rc1" {
		t.Errorf("a provider that has only a pre-release is not left without one: got %q", got)
	}
}
