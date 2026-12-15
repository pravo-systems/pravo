package sandbox

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFilterEnvKeepsOnlyWhatIsListed(t *testing.T) {
	environ := []string{"PATH=/usr/bin", "AWS_PROFILE=prod", "AWS_SECRET_ACCESS_KEY=x", "GITHUB_TOKEN=y", "LANG=C", "TF_LOG=off", "MY_DB_PASSWORD=z"}
	got := Policy{Env: []string{"AWS_PROFILE", "AWS_SECRET*"}}.FilterEnv(environ)
	want := []string{"AWS_PROFILE=prod", "AWS_SECRET_ACCESS_KEY=x", "LANG=C", "TF_LOG=off"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := (Policy{}).FilterEnv(environ); !reflect.DeepEqual(got, []string{"LANG=C", "TF_LOG=off"}) {
		t.Fatalf("an empty policy gave %v", got)
	}
}

func TestHostAllowed(t *testing.T) {
	p := Policy{Net: []string{"api.github.com", "*.amazonaws.com", "localhost:4566"}}
	for host, want := range map[string]bool{"api.github.com": true, "s3.eu-north-1.amazonaws.com": true, "amazonaws.com": false,
		"evil.example": false, "localhost:4566": true, "s3.amazonaws.com:8443": false} {
		if got := p.HostAllowed(host); got != want {
			t.Errorf("%s: got %v, want %v", host, got, want)
		}
	}
}

func TestPathsExpandHomeAndRelative(t *testing.T) {
	base := t.TempDir()
	dir, home, ssl := filepath.Join(base, "root"), filepath.Join(base, "home"), filepath.Join(base, "etc", "ssl")
	got := Paths(dir, home, []string{"~/.aws", ".", "out", ssl, "~/.aws"})
	want := []string{ssl, filepath.Join(home, ".aws"), dir, filepath.Join(dir, "out")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSeatbeltProfileGrantsOnlyWhatIsListed(t *testing.T) {
	p := SeatbeltProfile(Grants{Run: []string{"/p/aws"}, Read: []string{"/Users/me/.aws"}, Write: []string{"/work/out"}, ProxyPort: 3128, Connect: []int{4566}})
	for _, want := range []string{"(deny default)", `(allow process-exec (subpath "/p/aws"))`, `(allow file-read* (subpath "/Users/me/.aws"))`,
		`(allow file-read* file-write* (subpath "/work/out"))`, `(remote ip "localhost:3128")`, `(remote ip "localhost:4566")`} {
		if !strings.Contains(p, want) {
			t.Errorf("profile lacks %s", want)
		}
	}
	if strings.Contains(p, "(allow network*)") || strings.Contains(p, "(allow file-read*)") {
		t.Error("the profile allows more than it should")
	}
}
