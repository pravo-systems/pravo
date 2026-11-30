package engine

import (
	"strings"
	"testing"
)


func TestDifferingPathsNamesAttributesNeverValues(t *testing.T) {
	a := []byte(`{"id":"1","arn":"x","tags":{"Name":"a","Env":"p"},"rules":[{"cidr":"1","port":80},{"cidr":"2","port":81}],"empty":[],"n":1.0}`)
	b := []byte(`{"id":"2","arn":"x","tags":{"Name":"b","Env":"p"},"rules":[{"cidr":"1","port":80},{"cidr":"3","port":81}],"empty":null,"n":1,"added":"v"}`)
	got := strings.Join(differingPaths(a, b), ",")
	if want := "added,id,rules[1].cidr,tags.Name"; got != want {
		t.Errorf("paths %q, want %q", got, want)
	}
	if p := differingPaths(a, a); len(p) != 0 {
		t.Errorf("equal records differ in %v", p)
	}
}
