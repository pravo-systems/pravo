---
title: "Provider declarations"
description: How to declare a provider, the $-fields that tell pravo how to obtain it, instance keys, and rules that bind every resource built through a provider.
order: 23
group: Language
normalize:
  - pattern: '(?m)^Downloading .*\n'
    replace: ''
  - pattern: '\[txn [0-9TZ]+-[0-9a-f]{6}\]'
    replace: '[txn <id>]'
keywords: "required_providers provider alias version constraint"
---

A provider is a struct built from the `#Provider` definition of a generated provider package. It is found like a resource: it carries `$kind: "provider"` and `$source`, and its address is its path.

| Field | Meaning |
|---|---|
| any field without `$` | The provider's own configuration, checked against its configuration schema. |
| `$version` | A version constraint such as `"~> 3.6"`. Omit it to accept any version. |
| `$path` | A provider binary or its directory. Nothing is downloaded. A relative path is relative to the root. |
| `$protocol` | `"tfplugin"` (default) or `"tfplugin+reattach"`. |
| `$address` | With `tfplugin+reattach`: `unix:///path` or `tcp://127.0.0.1:port`. |
| `$from` | The registry address the provider had before, such as `"registry.opentofu.org/hashicorp/aws"`. |
| `$allow` | What the provider may reach when it runs in a [sandbox](#limit-what-a-provider-can-reach): environment variables, files, programs and hosts. |
| `#Resource`, `#Data`, `#Ephemeral`, `#Function` | The members that resources are built from. |

The `$` fields tell pravo how to obtain and reach the provider. They are never sent to it. `$source` and `$kind` come from the definition.

## Declaring a provider

Every provider that a resource, data source, ephemeral resource or function call is built through must be declared, including providers that need no configuration. A provider struct can sit anywhere, under any field name. Name it with a leading `$` by convention.

```cue file=main.cue
package demo

import (
	rnd "pravo.dev/providers/hashicorp/random"
	loc "pravo.dev/providers/hashicorp/local"
)

$random: rnd.#Provider & {$version: "~> 3.6"}
$local:  loc.#Provider

pet: $random.#Resource.random_pet & {length: 2}
```

```sh run
pravo init
pravo providers | grep -v '^ '
```

```text out
Configuration does not load yet; generating schemas for the declared providers first.
Created cue.mod/module.cue
Providers:
  local = hashicorp/local v2.9.1
  random = hashicorp/random v3.9.1
Up to date cue.mod/gen/pravo.dev/providers/hashicorp/local (2 resource types, 3 data sources, 1 ephemeral, 1 functions)
Up to date cue.mod/gen/pravo.dev/providers/hashicorp/random (10 resource types, 0 data sources, 2 ephemeral, 0 functions)

pravo has been initialised. Run "pravo plan" to see what it would do.
local = hashicorp/local v2.9.1
random = hashicorp/random v3.9.1
```

A provider called `random` is shadowed inside a resource that has an attribute called `random`. The `$` prefix avoids the clash. The import alias (`rnd`) must differ from every field name in scope.

## One version per source

pravo uses one version of a provider source. Two structs of one source with different `$version` values are an error.

```cue file=main.cue
package demo

import rnd "pravo.dev/providers/hashicorp/random"

$a: rnd.#Provider & {$version: "~> 3.6"}
$b: rnd.#Provider & {$version: "~> 3.5"}
```

```sh run exit=6
pravo validate
```

```text out
Error: $b: $version "~> 3.5" conflicts with "~> 3.6" on another hashicorp/random provider; one version of a provider is used
```

Structs of one source can differ in their configuration. Each resource uses the struct it was built through. See [Resources](spec-resources.md#how-a-resource-finds-its-provider).

`$path`, `$protocol` and `$address` merge across the structs of one source.

## Protocol

A provider has a `$protocol`: how pravo reaches it. Both values speak the OpenTofu provider plugin protocol, versions 5 and 6.

| `$protocol` | Meaning |
|---|---|
| `tfplugin` | pravo installs the provider, starts it, talks to it and stops it. This is the default. |
| `tfplugin+reattach` | The provider is already running. pravo connects to it at `$address` and never starts, stops or signals it. |

`$address` is `unix:///path/to/socket` or `tcp://127.0.0.1:port`. TCP is accepted on the loopback interface only. pravo detects the protocol version by trying 6, then 5.

```cue title="a provider under a debugger"
import dev "pravo.dev/providers/acme/dev"

$dev: dev.#Provider & {
	$protocol: "tfplugin+reattach"
	$address:  "unix:///tmp/dev-provider.sock"
}
```

A reattached provider has no entry in `pravo.lock.cue`, and its schema is not cached: pravo reads it from the running provider on every run. The environment variable `TF_REATTACH_PROVIDERS` is honoured. When it names a provider, pravo reaches that provider by reattaching, whatever its declaration says.

The combinations that do not make sense are refused:

```cue file=main.cue
package demo

import rnd "pravo.dev/providers/hashicorp/random"

$a: rnd.#Provider & {$protocol: "tfplugin+reattach", $version: "~> 3.6"}
```

```sh run exit=6
pravo validate
```

```text out
Error: provider random: version does not apply to protocol "tfplugin+reattach": pravo does not install or select what it connects to
```

| Declaration | Error |
|---|---|
| `tfplugin+reattach` with `$version` | `version does not apply to protocol "tfplugin+reattach"` |
| `tfplugin+reattach` with `$path` | `path starts a provider; protocol "tfplugin+reattach" connects to one that is already running` |
| `tfplugin+reattach` without `$address` | `protocol "tfplugin+reattach" needs an address` |
| `$address` without `tfplugin+reattach` | `address applies to protocol "tfplugin+reattach", not "tfplugin"` |
| any other `$protocol` | CUE rejects the value: it is not `"tfplugin"` or `"tfplugin+reattach"`. |

## Provider-scoped constraints

A constraint written on the nested `#Resource` of a provider definition applies to every resource built through any struct that embeds the definition. A definition that wraps `#Provider` states the rule once.

```cue file=main.cue
package demo

import loc "pravo.dev/providers/hashicorp/local"

#Strict: loc.#Provider & {
	#Resource: local_file: file_permission: "0600"
}

$files: #Strict

ok:  $files.#Resource.local_file & {filename: "ok.txt", content: "x"}
bad: $files.#Resource.local_file & {filename: "bad.txt", content: "x", file_permission: "0644"}
```

`ok` plans with `file_permission: "0600"`. `bad` does not evaluate, and `pravo validate` exits with 6:

```sh run exit=6
pravo validate
```

```text out
Error: evaluating .:
bad.file_permission: 2 errors in empty disjunction:
bad.file_permission: conflicting values "0600" and "0644":
    ./main.cue:6:42
    ./main.cue:12:6
    ./main.cue:12:89
bad.file_permission: conflicting values "0644" and null (mismatched types string and null):
    ./cue.mod/gen/pravo.dev/providers/hashicorp/local/local_gen.cue:125:29
    ./main.cue:12:6
    ./main.cue:12:89
```

A constraint rejects a value that is set and wrong. It does not require that an attribute is set. A rule such as "every bucket carries a team tag" is a rule for the [plan policy](policies-overview.md), which judges the changes that a plan makes. A team can still declare its own provider from `loc.#Provider` and build resources through that. The constraint binds the roots that build their providers from the wrapper.

## Passing a provider into a definition

A shared definition takes its provider from its caller. It declares a required input of type `#Provider`, `provider!: loc.#Provider`, and builds its resources through it. The input is an alias of the caller's struct, not a second instance, and the instance is configured from the caller's struct alone.

- An instance that passes no provider is an error when the specification loads: `provider two.provider was not supplied`.
- Configuration that the definition writes on the input must agree with the caller's struct. Another value for the same field is a CUE conflict. A field that the caller's struct leaves out is an error.

See [Reuse](spec-reuse.md#providers-in-a-shared-definition) for both errors as they are printed.

## Instance keys

Each provider struct is one provider instance, and each instance has a key. The state records it as `provider_key`. The key is the provider's local name when the struct is the only one of its source (`random`, `aws`), and `<local>.<path>` when there are several (`aws.$eu`, `local.$primary`). The local name is the provider's type name, made unique with the namespace if two sources share a type.

```cue file=main.cue
package demo

import loc "pravo.dev/providers/hashicorp/local"

$primary:   loc.#Provider & {$version: "~> 2.5"}
$secondary: loc.#Provider

a: $primary.#Resource.local_file & {filename: "a.txt", content: "a\n"}
b: $secondary.#Resource.local_file & {filename: "b.txt", content: "b\n"}
```

```sh run
pravo apply --auto-approve | tail -n 1
pravo state show b | head -n 1
pravo destroy --auto-approve | tail -n 1
```

```text out
Apply complete! Resources: 2 added, 0 changed, 0 destroyed. [txn <id>]
// b (provider registry.opentofu.org/hashicorp/local v2.9.1 as local.$secondary, schema version 0, revision 1)
Destroy complete! Resources: 0 added, 0 changed, 2 destroyed. [txn <id>]
```

A key changes when a struct of the same source is added or removed, or when a resource is built through another struct. The plan proposes no change to the object. `pravo why` gives the reason `provider instance changed (A -> B)`, and the next apply records the new key. [Providers](../concepts/providers.md#instances-and-keys) shows the run.

## Provider configuration that uses resources

A provider's configuration may refer to resources, data sources and ephemeral resources. A Kubernetes provider can take its endpoint from a cluster resource, and a provider can take a proxy password from an ephemeral secret. What the configuration refers to becomes a dependency of every resource built through that provider. The referenced objects run first, and the provider is configured with known values.

```cue file=main.cue
package demo

import (
	rnd "pravo.dev/providers/hashicorp/random"
	tlsp "pravo.dev/providers/hashicorp/tls"
)

$random: rnd.#Provider

secret: $random.#Ephemeral.random_password & {length: 24, special: false}

$tls: tlsp.#Provider & {
	proxy: [{
		url:      "http://proxy.internal:3128"
		username: "ci"
		password: secret.result
	}]
}

key: $tls.#Resource.tls_private_key & {algorithm: "ECDSA", ecdsa_curve: "P256"}
```

```sh run
pravo init
pravo plan --json | jq -c '.changes[] | select(.addr == "key") | {addr, dependencies}'
```

```text out
Configuration does not load yet; generating schemas for the declared providers first.
Providers:
  random = hashicorp/random v3.9.1
  tls = hashicorp/tls v4.4.2
Up to date cue.mod/gen/pravo.dev/providers/hashicorp/random (10 resource types, 0 data sources, 2 ephemeral, 0 functions)
Up to date cue.mod/gen/pravo.dev/providers/hashicorp/tls (4 resource types, 2 data sources, 2 ephemeral, 0 functions)

pravo has been initialised. Run "pravo plan" to see what it would do.
secret: Opening...
{"addr":"key","dependencies":["secret"]}
```

An ephemeral value may be used here, because provider configuration is never recorded.

## Removing a provider

Remove a provider struct only when no resource built through it remains in the state. When the struct and its resources leave the specification together, the records are destroyed on an instance of the provider that has no configuration. That works for a provider that needs none, such as `random`.

```cue file=main.cue
package demo

import rnd "pravo.dev/providers/hashicorp/random"

$random: rnd.#Provider

pet: $random.#Resource.random_pet & {length: 2}
```

```sh run
pravo apply --auto-approve | tail -n 1
```

```text out
Apply complete! Resources: 1 added, 0 changed, 0 destroyed. [txn <id>]
```

Remove the provider and the resource together:

```cue file=main.cue
package demo
```

```sh run
pravo plan | grep -E '^  #|^Plan'
pravo providers | grep -v '^ '
```

```text out
  # pet (random_pet) will be destroyed
Plan: 0 to add, 0 to change, 1 to destroy.
random = hashicorp/random v3.9.1 (implied by resource types)
```

A provider that needs configuration, such as a region or credentials, cannot be configured at that point. `pravo plan` stops with `Error: configuring provider aws: ...`. Keep the struct until its resources are gone.

## Development override

`$path` points a provider at a binary on disk. Nothing is downloaded or verified. `pravo init` starts the binary to read its schema, and the provider has no entry in the lock file. The source still names the provider in the state, so switching between an override and a registry build does not change addresses.

```sh hidden
cp "$(find "${PRAVO_HOME:-$HOME/.pravo}/providers" -type f -name 'terraform-provider-random*' | head -n 1)" dev-random
```

```cue file=main.cue
package demo

import rnd "pravo.dev/providers/hashicorp/random"

$random: rnd.#Provider & {$path: "./dev-random"}

pet: $random.#Resource.random_pet & {length: 2}
```

`dev-random` is a provider binary. `pravo init` reads its schema, and `pravo providers` shows `vdev` where a version normally appears:

```sh run
pravo init
pravo providers | grep -v '^ '
```

```text out
Providers:
  random = hashicorp/random vdev
Generated cue.mod/gen/pravo.dev/providers/hashicorp/random (10 resource types, 0 data sources, 2 ephemeral, 0 functions)

pravo has been initialised. Run "pravo plan" to see what it would do.
random = hashicorp/random vdev
```

## Limit what a provider can reach

A provider is a program that pravo did not write, and it runs with your environment and your files. With `$settings.sandbox` set to `"on"` ([Settings](spec-settings.md#sandbox)), pravo starts each provider with the operating system's own sandbox and gives it only what its `$allow` lists. Everything else is refused.

```cue
$aws: aws.#Provider & {
	$version: "~> 5.80"
	region:   "eu-north-1"

	$allow: {
		env:  ["AWS_PROFILE", "AWS_REGION", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"]
		read: ["~/.aws/config", "~/.aws/credentials"]
		net:  ["*.amazonaws.com"]
	}
}

$local: loc.#Provider & {$allow: write: ["./out/"]}
```

| Key | Lists | Notes |
|---|---|---|
| `env` | Variables of the environment that the provider is given. | A trailing `*` stands for any run of characters: `AWS_*`. A provider is also given `LANG`, `LC_*`, `TZ` and `TF_LOG*`, and never the variables that hold an identity or its passphrase. |
| `read` | Files and directories it may read. | `~` is your home directory. A relative path is relative to the root. A path that does not exist is skipped. |
| `write` | Files and directories it may read and write. | A provider that writes files, such as `hashicorp/local`, needs a directory of its own here. Pravo makes a directory that ends with `/` when it does not exist. |
| `run` | Directories whose programs it may start. | The directory of the provider itself is always allowed. |
| `net` | Hosts it may reach. | `name` means port 443, `name:port` any other port, and `*.example.com` every name below `example.com`. |
| `connect` | Ports of `localhost` it may connect to. | For an emulator of a cloud on your machine, such as LocalStack on port 4566. |

A provider also gets a private temporary directory, which is its `TMPDIR` and `HOME`, and the directory of its own binary. Two providers of one source have an `$allow` each.

A provider must not be able to change its own `$allow`, so pravo refuses to start it when:

- a path in `write` holds, or lies in, the specification's files, `cue.mod`, `.git`, a local state, the providers or the keys of pravo. That includes the root itself, `"."`: give the provider a directory below it;
- a path goes through a symbolic link that lies in a directory some provider may write, and the link leads out of that directory. A link of your own elsewhere is followed.

### What the sandbox does

All network traffic of a sandboxed provider goes through pravo, which lets through the hosts of `net` and answers the others with a refusal that names the host. When it refuses one, pravo prints the line to add:

```text
sandbox: provider aws tried to reach example.com and was refused. To allow it, add "example.com" to $allow.net of the provider.
```

Pravo reads these connections with a certificate authority that it makes for the run. A provider that does not trust it for a host, because it brings a certificate authority of its own as `hashicorp/kubernetes` does or because it is a Go program on macOS, is connected without pravo reading the requests: pravo then checks that the connection is TLS and names a host of `net`, and prints a line that says so.

With `$settings.sandbox` set to `"learn"`, no host is refused, and pravo prints the `net` list that the run needed. The files and the variables are confined as with `"on"`. A path outside `read` and `write` answers "permission denied", which a provider reports as an error.

| System | What confines the provider |
|---|---|
| Linux | New mount, network, process and IPC namespaces show the provider only what is granted and leave pravo's proxy as its only way out. Landlock (Linux 5.13 or newer) and a seccomp filter are a second wall inside them. It needs root, or user namespaces for ordinary users, which some distributions restrict. |
| macOS | One Seatbelt profile (`sandbox-exec`) for files and network. |
| Other systems | pravo refuses to start the provider while the sandbox is on. |

The sandbox decides where a provider reaches, and not what it does there. A provider that holds your cloud credentials can still misuse them against a host in `net`, and a host that many customers share, such as `s3.amazonaws.com`, lets a provider write to a bucket of someone else. List the narrowest names that work.

A pravo built with cgo cannot start the Linux sandbox. The release builds are made without cgo.

## See also

- [Providers](../concepts/providers.md) explains how pravo finds, starts and locks a provider.
- [Upgrade pravo and providers](../how-to/upgrading.md) and [Install providers from your own registry](../how-to/providers-from-a-registry.md) use these fields.
- [`pravo providers`](providers.md) lists, pins and copies providers, and [Generated packages](spec-generated-packages.md) describes what `pravo init` writes.
