package plugin

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pravo-systems/pravo/internal/env"
)

func TestProviderEnvKeepsTheEnvironmentButNotTheSecretsOfTheIdentity(t *testing.T) {
	env := providerEnv([]string{
		"PATH=/usr/bin", "AWS_ACCESS_KEY_ID=key",
		"PRAVO_IDENTITY={\"v\":1}", "PRAVO_PASSPHRASE=hunter22", "pravo_identity_passphrase=hunter22",
		"PRAVO_IDENTITY_DIR=/home/ada/ids", "PRAVO_ACCESS_DIR=access",
	})
	have := map[string]bool{}
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		have[strings.ToUpper(name)] = true
	}
	for _, want := range []string{"PATH", "AWS_ACCESS_KEY_ID", "PRAVO_IDENTITY_DIR", "PRAVO_ACCESS_DIR", "TF_PLUGIN_MAGIC_COOKIE"} {
		if !have[want] {
			t.Errorf("%s is missing from the environment of a provider", want)
		}
	}
	for _, secret := range []string{"PRAVO_IDENTITY", "PRAVO_PASSPHRASE", "PRAVO_IDENTITY_PASSPHRASE"} {
		if have[secret] {
			t.Errorf("%s reaches a provider", secret)
		}
	}
}

// What providerEnv withholds must not reach the process: go-plugin adds the environment of the
// host unless it is told not to. The "provider" here is a script that writes its environment
// and fails the handshake.
func TestStartedProviderDoesNotReceiveWhatPravoWithholds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script is the provider")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "env.txt")
	script := filepath.Join(dir, "terraform-provider-spy")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nenv > "+out+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PRAVO_PASSPHRASE", "hunter22")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	t.Setenv("PRAVO_CHAT_API_KEY", "chat-key")
	t.Setenv("AWS_ACCESS_KEY_ID", "cloud-key")
	if p, err := Start(script, nil, env.OS()); err == nil {
		p.Close()
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, secret := range []string{"PRAVO_PASSPHRASE=", "SSH_AUTH_SOCK=", "PRAVO_CHAT_API_KEY="} {
		if strings.Contains(got, secret) {
			t.Errorf("%s reaches a provider", secret)
		}
	}
	if !strings.Contains(got, "AWS_ACCESS_KEY_ID=cloud-key") {
		t.Errorf("the credentials of a cloud must reach the provider: %s", got)
	}
}

// A provider is not left to write the trace log of its SDK that nobody reads, unless the log of the providers is
// wanted or the logger was set by the person who runs pravo.
func TestProviderEnvQuietsTheSDKLogs(t *testing.T) {
	has := func(env []string, kv string) bool {
		for _, e := range env {
			if e == kv {
				return true
			}
		}
		return false
	}
	if got := providerEnv([]string{"PATH=/bin"}); !has(got, "TF_LOG_SDK=off") || !has(got, "TF_LOG_SDK_PROTO=off") {
		t.Errorf("not quiet: %v", got)
	}
	if got := providerEnv([]string{"PRAVO_LOG=debug"}); has(got, "TF_LOG_SDK=off") {
		t.Errorf("quiet although the log is wanted: %v", got)
	}
	if got := providerEnv([]string{"TF_LOG=trace"}); has(got, "TF_LOG_SDK=off") {
		t.Errorf("quiet although TF_LOG is set: %v", got)
	}
	got := providerEnv([]string{"TF_LOG_SDK=debug"})
	if has(got, "TF_LOG_SDK=off") || has(got, "TF_LOG_SDK_PROTO=off") {
		t.Errorf("the sub-loggers follow a level that was set: %v", got)
	}
	got = providerEnv([]string{"TF_LOG_SDK_PROTO=trace"})
	if has(got, "TF_LOG_SDK_PROTO=off") || !has(got, "TF_LOG_SDK_MUX=off") {
		t.Errorf("a sub-logger that is set is left, the others are quiet: %v", got)
	}
}

// A sandboxed provider is given the variables that the policy lists and none of the others, whatever the environment of pravo holds.
func TestSandboxedProviderGetsOnlyTheVariablesThePolicyLists(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script is the provider")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "env.txt")
	script := filepath.Join(dir, "terraform-provider-spy")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nenv > "+out+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_PROFILE", "prod")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("GITHUB_TOKEN", "token")
	keep := func(environ []string) []string {
		var out []string
		for _, kv := range environ {
			if strings.HasPrefix(kv, "AWS_PROFILE=") {
				out = append(out, kv)
			}
		}
		return out
	}
	if p, err := StartSandboxed([]string{script}, nil, env.OS(), []string{"EXTRA=1"}, keep, func() {}); err == nil {
		p.Close()
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"AWS_PROFILE=prod", "EXTRA=1", "TF_PLUGIN_MAGIC_COOKIE="} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is missing: %s", want, got)
		}
	}
	for _, not := range []string{"AWS_SECRET_ACCESS_KEY=", "GITHUB_TOKEN="} {
		if strings.Contains(got, not) {
			t.Errorf("%s reaches a sandboxed provider", not)
		}
	}
}
