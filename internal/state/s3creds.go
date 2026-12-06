package state

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// ErrCredentials is wrapped by the errors that say the credentials of the machine are not
// the ones a state needs: they belong to another account, they have expired, or there are
// none. The command exits with its own code, so that a script can tell them from a
// refusal of the bucket.
var ErrCredentials = errors.New("the credentials are not the ones the state needs")

// Identity says who a backend is opened as.
type Identity struct {
	// Account is what $settings.state.account is compared with.
	Account string
	// Name is who, in the words of the backend: "role ReadOnly".
	Name string
	// Source is where the credentials come from: "the shell", "profile acme-prod".
	Source string
	// Renew is the command that signs in again, when the backend knows one.
	Renew string
}

// Identified is what a Backend implements as well when it can say who it is opened as. The
// viewer and pravo environments show it beside the state. A backend decides for itself how
// it finds credentials for the account in the settings.
type Identified interface {
	Identity(ctx context.Context) (Identity, error)
}

// profileOfAccount is a profile of the shared configuration file that signs in to an account.
type profileOfAccount struct{ Name, Account string }

// profilesOfAccount lists, by name, the profiles of the shared configuration file that show
// the account they sign in to: an sso_account_id, an aws_account_id, or a role_arn. The
// credentials file has no such entry, and a profile with none is not found.
func profilesOfAccount(account string) []profileOfAccount {
	path := os.Getenv("AWS_CONFIG_FILE")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		path = filepath.Join(home, ".aws", "config")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []profileOfAccount
	name, found := "", ""
	flush := func() {
		if name != "" && found == account {
			out = append(out, profileOfAccount{name, found})
		}
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[':
			flush()
			name, found = "", ""
			sec := strings.TrimSpace(strings.Trim(line, "[]"))
			if sec == "default" {
				name = "default"
			} else if p, ok := strings.CutPrefix(sec, "profile "); ok {
				name = strings.TrimSpace(p)
			}
		case name != "":
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			switch k {
			case "sso_account_id", "aws_account_id":
				found = v
			case "role_arn":
				// arn:aws:iam::123456789012:role/Name
				if parts := strings.Split(v, ":"); len(parts) >= 5 && found == "" {
					found = parts[4]
				}
			}
		}
	}
	flush()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// renewCommand is the command that signs in again to a profile, from the kind of profile.
func renewCommand(profile string) string {
	return "aws sso login --profile " + profile
}

// callerOf asks STS who the credentials of ac belong to.
func callerOf(ctx context.Context, ac aws.Config) (account, arn string, err error) {
	out, err := sts.NewFromConfig(ac).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", "", err
	}
	return aws.ToString(out.Account), aws.ToString(out.Arn), nil
}

// roleName is the part of an ARN that says who it is: "role ReadOnly", "user ann".
func roleName(arn string) string {
	if i := strings.Index(arn, ":assumed-role/"); i >= 0 {
		rest := strings.SplitN(arn[i+len(":assumed-role/"):], "/", 2)
		return "role " + rest[0]
	}
	if i := strings.LastIndex(arn, ":"); i >= 0 {
		return strings.Replace(arn[i+1:], "/", " ", 1)
	}
	return arn
}

func credError(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrCredentials, fmt.Sprintf(format, a...))
}

// actRefusal is the error of a command that acts when the shell is not in the account of the state.
func actRefusal(want, got string, lookupErr error) error {
	if lookupErr != nil {
		return credError("$settings.state.account is %s, but the account of the credentials could not be checked: sts:GetCallerIdentity failed: %v", want, lookupErr)
	}
	msg := fmt.Sprintf("$settings.state.account is %s, but the credentials belong to account %s: refusing to open the state", want, got)
	if ps := profilesOfAccount(want); len(ps) > 0 {
		msg += fmt.Sprintf("\n  A profile of that account is %s. Run the command as:\n    AWS_PROFILE=%s pravo ...", ps[0].Name, ps[0].Name)
	} else {
		msg += "\n  Nothing in ~/.aws/config signs in to that account on this machine."
	}
	return credError("%s", msg)
}

// chooseCredentials settles which credentials a state is opened with when
// $settings.state.account is set and no profile is named. A command that acts uses the
// shell's credentials, which must be in the account. A command that only looks uses the
// shell's if they are, and otherwise the profiles of the account, in alphabetical order,
// moving on only when the bucket answers AccessDenied; with no profile that works, it
// uses the shell's and lets the bucket decide. It returns the configuration, and who it
// is opened as.
func chooseCredentials(ctx context.Context, cfg S3Config, shell aws.Config, load func(profile string) (aws.Config, error), probe func(context.Context, aws.Config) error) (aws.Config, Identity, error) {
	got, arn, lookupErr := callerOf(ctx, shell)
	inAccount := lookupErr == nil && got == cfg.Account
	shellID := Identity{Account: got, Name: roleName(arn), Source: "the shell"}
	if !cfg.Look {
		if !inAccount {
			return shell, Identity{}, actRefusal(cfg.Account, got, lookupErr)
		}
		return shell, shellID, nil
	}
	type cand struct {
		ac aws.Config
		id Identity
	}
	var cands []cand
	if inAccount {
		cands = append(cands, cand{shell, shellID})
	}
	for _, p := range profilesOfAccount(cfg.Account) {
		ac, err := load(p.Name)
		if err == nil {
			var acct, parn string
			if acct, parn, err = callerOf(ctx, ac); err == nil && acct == cfg.Account {
				cands = append(cands, cand{ac, Identity{Account: acct, Name: roleName(parn), Source: "profile " + p.Name, Renew: renewCommand(p.Name)}})
				continue
			}
		}
	}
	for i, c := range cands {
		if i == len(cands)-1 {
			return c.ac, c.id, nil // the last one is not probed: there is nothing to move on to
		}
		err := probe(ctx, c.ac)
		if err == nil || codeOf(err) != "AccessDenied" {
			return c.ac, c.id, nil
		}
	}
	// Nothing of this account is signed in on this machine: the shell's is offered, and the
	// bucket decides.
	return shell, shellID, nil
}

// probeRead is a read the bucket may refuse: the list of one key under the prefix.
func probeRead(bucket, prefix string, client func(aws.Config) *s3.Client) func(context.Context, aws.Config) error {
	return func(ctx context.Context, ac aws.Config) error {
		in := &s3.ListObjectsV2Input{Bucket: aws.String(bucket), MaxKeys: aws.Int32(1)}
		if prefix != "" {
			in.Prefix = aws.String(prefix + "/")
		}
		_, err := client(ac).ListObjectsV2(ctx, in)
		return err
	}
}
