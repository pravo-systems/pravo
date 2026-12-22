---
title: Settings
description: The $settings block. It sets where the state lives, where its readers file is and the default refresh age, and nothing else.
order: 21
group: Language
normalize:
  - pattern: '(?m)^Downloading .*\n'
    replace: ''
---

`$settings` is the one top-level field that pravo reads for itself, besides [`$environments`](spec-environments.md). It takes four keys. Any other key is an error.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `state.path` | string | `pravo.state` | Directory of the local state, relative to the root. |
| `state.backend` | `"local"`, `"s3"` or `"http"` | `"local"` | Where the state is kept. A `bucket` without a `backend` selects `"s3"`. |
| `state.bucket` and the other S3 keys | string, bool | none | The S3 backend. See [S3 keys](#s3-keys). |
| `state.url` and the other HTTP keys | string | none | The http backend. See [HTTP keys](#http-keys). |
| `access.dir` | string | `.pravo/access` | Directory of the readers file of the state, relative to the root. See [access](#access). |
| `refresh` | `"always"`, `"never"` or a duration | `"always"` | The default [refresh age](glossary.md#refresh-age) of every resource. |
| `sandbox` | `"off"`, `"on"` or `"learn"` | `"off"` | Whether providers run in a [sandbox](spec-providers.md#limit-what-a-provider-can-reach). |

Write the block as `pravo.#Settings & {...}`. The schema comes from the generated `pravo.dev/pravo` package. It lets editors complete the keys, and CUE rejects a misspelt key or a value of the wrong type. Work in an empty directory.

```cue file=main.cue
package demo

import "pravo.dev/pravo"

$environments: pravo.#Environments & {
	dev: {$default: true}
	staging: {}
	prod: {}
}

$settings: pravo.#Settings & {
	state: path: "state/\($environment.$name)"
	refresh: "1h"
}
```

```sh run
pravo init
pravo eval -e '$settings.state.path'
pravo eval --env prod -e '$settings.state.path'
pravo eval -e '$settings.refresh'
```

```text out
Configuration does not load yet; generating schemas for the declared providers first.
Created cue.mod/module.cue
Providers:

pravo has been initialised. Run "pravo plan" to see what it would do.
"state/dev"
"state/prod"
"1h"
```

The block is read once for each environment, so the state path follows `--env`. [Environments](spec-environments.md) describes `$environments`. A setting can also depend on a tag of your own. When the tag has no default and no `-t` gives it, the path is not concrete, and pravo says so:

```cue file=main.cue
package demo

import "pravo.dev/pravo"

env: "dev" | "staging" | "prod" @tag(env)

$settings: pravo.#Settings & {state: path: "state/\(env)"}
```

```sh run exit=6
pravo validate
```

```text out
Error: $settings.state.path is not concrete: $settings.state.path: non-concrete value string
(if it depends on a tagged field such as env, pass -t env=...)
```

A tag that gives a bucket works the same way. When no `-t` gives it, the error names the tag and how to pass it. A default on the tag, as in `string | *"dev-state" @tag(state_bucket)`, is the value when no `-t` is given.

```cue file=main.cue
package demo

import "pravo.dev/pravo"

_env: state_bucket: string @tag(state_bucket)

$settings: pravo.#Settings & {state: pravo.#S3State & {backend: "s3", bucket: _env.state_bucket, prefix: "demo", region: "us-east-1"}}
```

```sh run exit=6
pravo validate
```

```text out
Error: $settings.state.bucket is not set: it comes from @tag(state_bucket); pass -t state_bucket=...
```

The block can read an environment variable too. A [`pravo.#Env`](spec-env.md#env) is filled in before the block is read, with the variable when it is set and with its `default` when it is not, so one specification can keep its state where a variable says. The block reads the `name` and the `default` of a `pravo.#Env` as strings, which may interpolate the value of another `pravo.#Env`, as in `name: "BUCKET_\(stage.value)"`. A function of an imported package cannot be read there. A `pravo.#SecretEnv` is not read into the block. A variable that is not set and has no default leaves the setting not concrete, and the error names the variable.

```cue file=main.cue
package demo

import "pravo.dev/pravo"

stateDir: pravo.#Env & {name: "DEMO_STATE_DIR", default: "state/dev"}

$settings: pravo.#Settings & {state: path: stateDir.value}

where: pravo.#Output & {value: stateDir.value}
```

```sh run
pravo apply > /dev/null
DEMO_STATE_DIR=state/prod pravo apply > /dev/null
ls state
```

```text out
dev
prod
```

## state

`state.path` is the directory of the state. A command that writes the state creates the directory when it does not exist. A command that only reads it, such as `eval`, `output` or `pravo state list`, reads an empty state and creates nothing. A path that names a file is an error, and pravo changes nothing. The layout is in [State format](state-format.md).

The block is typed by backend. `path` belongs to the local backend. The S3 keys belong to `s3`, and the HTTP keys to `http`. Mixing them is an error when the root is evaluated.

```cue file=main.cue
package demo

import "pravo.dev/pravo"

$settings: pravo.#Settings & {
	state: {backend: "s3", bucket: "infra-state", path: "x"}
}
```

```sh run exit=6
pravo validate
```

```text out
Error: evaluating .:
$settings.state: 4 errors in empty disjunction:
$settings.state.backend: 2 errors in empty disjunction:
$settings.state.backend: conflicting values "http" and "s3":
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:273:10
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:329:17
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:332:32
    ./main.cue:5:12
    ./main.cue:6:19
$settings.state.backend: conflicting values "local" and "s3":
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:273:10
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:329:33
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:356:12
    ./main.cue:5:12
    ./main.cue:6:19
$settings.state.path: field not allowed:
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:333:2
    ./main.cue:6:48
```

The same mistakes without the schema are reported in pravo's words:

```cue file=main.cue
package demo

$settings: state: {backend: "local", bucket: "infra-state"}
```

```sh run exit=6
pravo validate
```

```text out
Error: $settings.state.bucket belongs to the s3 backend: set backend: "s3", or remove it
```

### S3 keys

The graph can live in an S3 bucket or in any store that speaks the S3 API. The layout is the same, with objects in place of files.

| Key | Meaning |
|---|---|
| `backend` | `"s3"`. Required for these keys, unless `bucket` is set. |
| `bucket` | Bucket name. Required. The bucket must exist. |
| `prefix` | Key prefix under which the graph lives. Several roots can share a bucket. Default: the bucket root. |
| `region` | Region to sign for. Default: the AWS configuration, then `us-east-1`. |
| `endpoint` | Service URL of an S3-compatible store. Implies path-style addressing. |
| `path_style` | Forces path-style addressing: `host/bucket/key`. |
| `profile` | A profile of the shared AWS configuration to open the bucket with, in place of `AWS_PROFILE`. With `$environments`, each environment can name its own, so that a run reads the state of another environment with that environment's credentials. |
| `role_arn` | An IAM role to assume to open the bucket, as an ARN. The role is assumed with the credentials of the `profile` or of the AWS chain, and renewed before it expires. With `$environments`, each environment can name its own. |
| `external_id`, `session_name` | The external ID that the trust policy of the role asks for, and the name of the role session, which shows in CloudTrail (default `pravo`). Both need `role_arn`. |
| `account` | A 12-digit AWS account ID that the credentials must belong to. Before the state is opened, pravo calls `sts:GetCallerIdentity` with the credentials it resolved, after any `role_arn`, and stops if the account is another, or if the call fails. The error names both accounts. Nothing reaches the bucket first. The check guards against a profile or an environment that points at the wrong account. A command that only looks at a state may find credentials of that account: when the shell is in another one, it uses a profile of `~/.aws/config` that shows the account; a command that acts never does, and stops with exit code 8 naming the profile to use. See [8: credentials](exit-codes.md#8-credentials). |
| `snapshot` | `false` keeps pravo from reading the state through `snapshot.json`, an object that holds a copy of every resource, which makes opening a state with thousands of resources one read and a listing. Default: `true`. See [State format](state-format.md). |
| `access_key`, `secret_key` | Static credentials, used when both are set. They are stored in the configuration. |

Without static credentials, pravo uses the AWS credential chain: environment variables, the shared files, then an instance or task role. A lock is an object created with a conditional write. See [State format](state-format.md#locks-and-reservations).

```cue file=main.cue
package demo

import "pravo.dev/pravo"

$settings: pravo.#Settings & {
	state: {
		backend:    "s3"
		bucket:     "infra-state"
		prefix:     "teams/platform/app"
		endpoint:   "https://minio.internal:9000"
		path_style: true
	}
}
```

```sh run
pravo validate
```

```text out
Success! 0 resources, 0 data sources, 0 ephemeral, 0 function calls, 0 outputs across 0 providers.
```

`pravo validate` does not open the state. Commands that read or write it, such as `plan` and `eval`, connect to the bucket.

### HTTP keys

The graph can live on a server that speaks pravo's object protocol over HTTP: one object for each key under a URL, with entity tags and conditional writes. The layout is the same as in a bucket. [HTTP state servers](http-stores.md) describes the protocol.

| Key | Meaning |
|---|---|
| `backend` | `"http"`. Required for these keys. |
| `url` | The base URL of the state, such as `https://state.example.com/team/app`. It must be an `http` or `https` URL with no user name, query or fragment. Required. |
| `token` | A bearer token. Default: the environment variable `PRAVO_STATE_TOKEN`, when `username` is not set. |
| `token_env` | The name of the environment variable that holds the bearer token, in place of `PRAVO_STATE_TOKEN`. A variable that is not set is an error. With `$environments`, each environment can name its own. It cannot be given with `token`. |
| `username`, `password` | Basic authentication, used when there is no token. |

A token or password in the specification is stored in the configuration. Prefer `PRAVO_STATE_TOKEN`, or `token_env`, which names a variable and holds no secret.

```cue file=main.cue
package demo

import "pravo.dev/pravo"

$settings: pravo.#Settings & {
	state: {
		backend: "http"
		url:     "https://state.example.com/teams/platform/app"
	}
}
```

```sh run
pravo validate
```

```text out
Success! 0 resources, 0 data sources, 0 ephemeral, 0 function calls, 0 outputs across 0 providers.
```

Any other `backend` value is rejected:

```cue file=main.cue
package demo

$settings: state: backend: "gcs"
```

```sh run exit=6
pravo validate
```

```text out
Error: $settings.state.backend: unknown backend "gcs" (want local, s3 or http)
```

## access

`access.dir` is the directory of the readers file of the state, `readers.txt`, relative to the root. It decides who may read a sealed state and which role each reader has ([pravo protect](protect.md)). Without it, pravo looks in `.pravo/access` of the root and of each parent directory up to the one that holds `.git`. `--access-dir` and `PRAVO_ACCESS_DIR` take precedence over it.

With `$environments`, give each environment a directory of its own, and a writer of staging is not a writer of prod:

```cue file=main.cue
package demo

import "pravo.dev/pravo"

$environments: pravo.#Environments & {
	staging: {$default: true}
	prod: {$after: "staging"}
}

$settings: pravo.#Settings & {
	state: path: "state/\($environment.$name)"
	access: dir: ".pravo/access/\($environment.$name)"
}
```

```sh run
pravo eval -e '$settings.access.dir' --env prod
```

```text out
".pravo/access/prod"
```

`pravo promote` checks the note of each environment before against the readers file that the `access.dir` of that environment names ([pravo promote](promote.md#flags)).

## refresh

`refresh` is the default refresh age: how old a record may be before a plan that looks at the resource reads it from its provider again. A plan looks at the resources it reaches and at the resources they read; the rest are not read, whatever their age. See [Plans](../concepts/plans.md#refresh-age).

| Value | Meaning |
|---|---|
| `"always"` | Age zero. Every plan reads the records it looks at. This is the default. |
| `"never"` | No limit. A plan reads a record only on request. |
| a number and a unit | `ms`, `s`, `m`, `h` or `d`, such as `"30m"`, `"6h"` or `"7d"`. |

A resource overrides the default with `$lifecycle: refresh`; see [Meta fields](spec-meta-fields.md#lifecycle). The command line overrides both for one run with `-refresh=expired`, `-refresh=all` or `-refresh=false`. The setting is not an age of its own for a resource: only `$lifecycle: refresh` makes a plan read a resource that it does not look at.

A longer age means fewer calls to the providers for the records that a plan looks at, and a longer time for which a change made outside pravo can go unseen. [Choosing a refresh age](../concepts/plans.md#choosing-a-refresh-age) says how to pick one.

```cue file=main.cue
package demo

import "pravo.dev/pravo"

$settings: pravo.#Settings & {refresh: "soon"}
```

```sh run exit=6
pravo validate
```

```text out
Error: evaluating .:
$settings.refresh: 3 errors in empty disjunction:
$settings.refresh: conflicting values "always" and "soon":
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:285:12
    ./main.cue:5:12
    ./main.cue:5:40
$settings.refresh: conflicting values "never" and "soon":
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:285:23
    ./main.cue:5:12
    ./main.cue:5:40
$settings.refresh: invalid value "soon" (out of bound =~"^[0-9]+(ms|s|m|h|d)$"):
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:285:33
    ./cue.mod/gen/pravo.dev/pravo/settings_gen.cue:285:12
    ./main.cue:5:40
```

Without the schema, pravo checks the value itself:

```cue file=main.cue
package demo

$settings: refresh: "soon"
```

```sh run exit=6
pravo validate
```

```text out
Error: $settings.refresh: "soon" is not a refresh age; want "always", "never" or a duration such as "30m", "6h" or "7d"
```

## sandbox

`sandbox` says whether every provider runs in a sandbox of the operating system, with only what its [`$allow`](spec-providers.md#limit-what-a-provider-can-reach) lists.

| Value | Meaning |
|---|---|
| `"off"` | Providers run as pravo itself does, with its environment and files. This is the default. |
| `"on"` | Every provider runs in a sandbox. A provider that cannot be confined is not started. |
| `"learn"` | As `"on"`, except that a provider may reach any host. pravo prints the hosts each provider reached, as the `net` list that would have let the run through. |

The variable `PRAVO_SANDBOX` takes the same values and wins over the setting. A provider that is already running and that pravo only connects to (`$protocol: "tfplugin+reattach"`) is not started by pravo and is not confined.

## Unknown keys

`$settings` takes `state`, `access`, `refresh` and `sandbox`. A plan policy is a `pravo.#Policy` node of the root, and `$settings` has no key for it. See [Policies](policies-overview.md#naming-a-policy).

```cue file=main.cue
package demo

$settings: policy: "policy/plan.cue"
```

```sh run exit=6
pravo validate
```

```text out
Error: $settings.policy is not a setting (the block takes state, access, refresh and sandbox)
```

## See also

- [Keep the state in a shared store](../how-to/keep-the-state-in-a-shared-store.md) moves a root to S3.
- [Run one specification in several environments](../how-to/environments.md) computes the state path from the environment, and [Environments](spec-environments.md) describes `$environments`.
- [State format](state-format.md) describes the files that `state.path` holds, and [Plans](../concepts/plans.md#refresh-age) explains the refresh age.
