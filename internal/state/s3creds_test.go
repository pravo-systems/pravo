package state

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

var credKey = regexp.MustCompile(`Credential=([A-Z0-9]+)/`)

// credRig stands in for STS and S3 with credentials that tell the accounts apart: the
// account of an access key is accounts[key], and a key in denied is refused by the bucket.
type credRig struct {
	url string
	// configFile is the shared configuration file of the rig.
	configFile string
	mu         sync.Mutex
	// listed are the keys that listed the bucket, in order.
	listed []string
}

func newCredRig(t *testing.T, accounts map[string]string, denied map[string]bool, config string) *credRig {
	t.Helper()
	r := &credRig{}
	keyOf := func(req *http.Request) string {
		m := credKey.FindStringSubmatch(req.Header.Get("Authorization"))
		if m == nil {
			return ""
		}
		return m[1]
	}
	sts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		io.Copy(io.Discard, req.Body)
		acct, ok := accounts[keyOf(req)]
		w.Header().Set("Content-Type", "text/xml")
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `<ErrorResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><Error><Type>Sender</Type><Code>ExpiredToken</Code><Message>expired</Message></Error><RequestId>r</RequestId></ErrorResponse>`)
			return
		}
		io.WriteString(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult>`+
			`<Arn>arn:aws:sts::`+acct+`:assumed-role/Role`+keyOf(req)+`/s</Arn><UserId>AIDAFAKE</UserId><Account>`+acct+`</Account>`+
			`</GetCallerIdentityResult><ResponseMetadata><RequestId>r</RequestId></ResponseMetadata></GetCallerIdentityResponse>`)
	}))
	t.Cleanup(sts.Close)
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		k := keyOf(req)
		w.Header().Set("Content-Type", "application/xml")
		if denied[k] {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>no</Message><RequestId>r</RequestId></Error>`)
			return
		}
		r.mu.Lock()
		r.listed = append(r.listed, k)
		r.mu.Unlock()
		io.WriteString(w, `<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>`)
	}))
	t.Cleanup(s3.Close)
	r.url = s3.URL
	cfg := filepath.Join(t.TempDir(), "config")
	r.configFile = cfg
	if err := os.WriteFile(cfg, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_ENDPOINT_URL_STS", sts.URL)
	t.Setenv("AWS_CONFIG_FILE", cfg) // the SDK loads a profile from it
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/nonexistent")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	return r
}

func (r *credRig) open(t *testing.T, look bool) (*S3Backend, error) {
	t.Helper()
	b, err := NewS3Backend(context.Background(), S3Config{Bucket: "state", Region: "us-east-1", Endpoint: r.url, PathStyle: true,
		AccessKey: "SHELLKEY", SecretKey: "s", Account: "222222222222", Look: look, ConfigFile: r.configFile})
	return b, err
}

const twoProfiles = `
[profile zeta-prod]
aws_account_id = 222222222222
aws_access_key_id = ZETAKEY
aws_secret_access_key = s

[profile acme-prod]
aws_account_id = 222222222222
aws_access_key_id = ACMEKEY
aws_secret_access_key = s

[profile acme-staging]
aws_account_id = 111111111111
aws_access_key_id = STAGINGKEY
aws_secret_access_key = s
`

var accts = map[string]string{"SHELLKEY": "111111111111", "ACMEKEY": "222222222222", "ZETAKEY": "222222222222", "STAGINGKEY": "111111111111"}

func TestProfilesOfAccountReadsTheConfigFile(t *testing.T) {
	r := newCredRig(t, accts, nil, `
[default]
sso_account_id = 222222222222
[profile role]
role_arn = arn:aws:iam::222222222222:role/ReadOnly
[profile other]
sso_account_id = 111111111111
[profile plain]
region = eu-north-1
[sso-session x]
sso_account_id = 222222222222
`)
	var got []string
	for _, p := range profilesOfAccount(r.configFile, "222222222222") {
		got = append(got, p.Name)
	}
	if strings.Join(got, ",") != "default,role" {
		t.Errorf("profiles %v", got)
	}
}

// A command that acts never uses a profile: the shell is in another account, so it refuses
// with the code of credentials, and names the profile to run with.
func TestActRefusesWithTheProfileToUse(t *testing.T) {
	r := newCredRig(t, accts, nil, twoProfiles)
	_, err := r.open(t, false)
	if !errors.Is(err, ErrCredentials) {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(err.Error(), "AWS_PROFILE=acme-prod") {
		t.Errorf("no profile named: %v", err)
	}
	if len(r.listed) != 0 {
		t.Errorf("the bucket was reached: %v", r.listed)
	}
}

// Looking uses the first profile of the account in alphabetical order, and says so.
func TestLookUsesAProfileOfTheAccount(t *testing.T) {
	r := newCredRig(t, accts, nil, twoProfiles)
	b, err := r.open(t, true)
	if err != nil {
		t.Fatal(err)
	}
	id, err := b.Identity(context.Background())
	if err != nil || id.Source != "profile acme-prod" || id.Account != "222222222222" {
		t.Errorf("identity %+v, %v", id, err)
	}
	if _, err := b.List(context.Background(), "rec"); err != nil {
		t.Fatal(err)
	}
	for _, k := range r.listed {
		if k != "ACMEKEY" {
			t.Errorf("key %s reached the bucket", k)
		}
	}
}

// A profile the bucket refuses with AccessDenied is passed over for the next one.
func TestLookMovesOnOnAccessDenied(t *testing.T) {
	r := newCredRig(t, accts, map[string]bool{"ACMEKEY": true}, twoProfiles)
	b, err := r.open(t, true)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := b.Identity(context.Background()); id.Source != "profile zeta-prod" {
		t.Errorf("opened as %+v", id)
	}
}

// With no profile of the account, the shell's credentials are offered and the bucket decides.
func TestLookWithoutAProfileOffersTheShells(t *testing.T) {
	r := newCredRig(t, accts, nil, "[profile acme-staging]\naws_account_id = 111111111111\naws_access_key_id = STAGINGKEY\naws_secret_access_key = s\n")
	b, err := r.open(t, true)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := b.Identity(context.Background()); id.Source != "the shell" {
		t.Errorf("opened as %+v", id)
	}
	if _, err := b.List(context.Background(), "rec"); err != nil {
		t.Fatal(err)
	}
	if len(r.listed) != 1 || r.listed[0] != "SHELLKEY" {
		t.Errorf("listed by %v", r.listed)
	}
}

// The shell in the account is tried first; on AccessDenied the profiles follow.
func TestLookShellFirstThenProfiles(t *testing.T) {
	r := newCredRig(t, map[string]string{"SHELLKEY": "222222222222", "ACMEKEY": "222222222222"}, map[string]bool{"SHELLKEY": true}, twoProfiles)
	b, err := r.open(t, true)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := b.Identity(context.Background()); id.Source != "profile acme-prod" {
		t.Errorf("opened as %+v", id)
	}
}

// A profile whose sign-in has expired is passed over.
func TestLookSkipsAnExpiredProfile(t *testing.T) {
	acc := map[string]string{"SHELLKEY": "111111111111", "ZETAKEY": "222222222222"} // ACMEKEY unknown to STS
	r := newCredRig(t, acc, nil, twoProfiles)
	b, err := r.open(t, true)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := b.Identity(context.Background()); id.Source != "profile zeta-prod" {
		t.Errorf("opened as %+v", id)
	}
}

// Pinned credentials are used as they are, and only checked.
func TestPinnedIgnoresProfilesOfTheAccount(t *testing.T) {
	r := newCredRig(t, accts, nil, twoProfiles)
	_, err := NewS3Backend(context.Background(), S3Config{Bucket: "state", Region: "us-east-1", Endpoint: r.url, PathStyle: true,
		AccessKey: "SHELLKEY", SecretKey: "s", Account: "222222222222", Look: true, Pinned: true})
	if !errors.Is(err, ErrCredentials) {
		t.Fatalf("%v", err)
	}
}
