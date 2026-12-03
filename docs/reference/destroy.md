---
title: pravo destroy
description: Destroy every resource recorded in the state, dependents first, after a plan and a confirmation.
order: 4
group: Commands
normalize:
  - pattern: 'after [0-9.]+m?s'
    replace: 'after 0s'
  - pattern: '(?m)^Downloading .*\n'
    replace: ''
  - pattern: 'txn [0-9]{8}T[0-9]{6}Z-[0-9a-f]+'
    replace: 'txn <txn>'
  - pattern: 'plan:\d+:\d+'
    replace: 'plan:1:<col>'
---

## Quick reference

| | |
|---|---|
| Synopsis | `pravo destroy [flags]` |
| Changes infrastructure | Yes. It deletes every object in the state. |
| Scope | Every node in the state, whether or not the specification still declares it. |
| Refused when | A resource that the specification still declares has `$lifecycle: prevent_destroy: true`. Nothing is changed. |
| Guards that went with their block | A record that carried `$lifecycle: prevent_destroy: true` whose block is gone from the specification is destroyed, with a warning in the plan. With `--auto-approve` the resource must be named with `--allow-destroy ADDR`. |
| Objects that are gone | A record whose object a read does not find is removed without a call to the provider. |
| Order | Dependents first. A resource is deleted once every resource that depends on it is gone, and independent resources are deleted at the same time. The plan reads the records at the same time as well. |
| Confirmation | `Destroy 12 resources?` repeats the count of the plan. Only `yes` is accepted. |
| Preview | `pravo plan --destroy` prints the same plan and changes nothing. |
| Taught in | [Quick start](../how-to/quick-start.md), step 9, and [B3, Apply, outputs, state](../learn/b03-apply-outputs-state.md). |

### Flags

| Flag | Default | Meaning |
|---|---|---|
| `--auto-approve` | off | Destroy without asking. |
| `--allow-destroy ADDR` | none | With `--auto-approve`: a resource that carried `$lifecycle.prevent_destroy` whose block is gone, which may be destroyed. Repeatable, or comma-separated. |
| `--refresh=age\|expired\|false\|all` | `age` | When to read real state before the plan. See [`pravo plan`](plan.md#refresh). |
| `-t`, `--tag key=value`, `-T` | none | Tags, as for [`pravo plan`](plan.md). |

`destroy` takes no `--out`, `--only` or `--replace`. To destroy in parts, save the plan with `pravo plan --destroy --out FILE` and apply it with `pravo apply FILE --only ADDR,...`. [Outputs of a partial destroy](apply.md#outputs-of-a-partial-destroy) says which outputs a part removes. The [global flags](global-flags.md) apply.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | Everything in the state was destroyed, or the state was empty. |
| 1 | An error: the prompt was answered with anything but `yes`, a provider failed, `--json` without `--auto-approve`, a resource has `prevent_destroy`. |
| 4 | Rejected: a node is locked or reserved by another actor. |
| 5 | A policy refused the plan, the root declares a policy and the state is not sealed, or the record of the state names another environment, or other environments before it, than the specification does. |
| 6 | The specification does not load or evaluate. |

## Examples

Work in an empty directory named `demo`. `port` reads `base`.

```cue file=main.cue
package demo

import rnd "pravo.dev/providers/hashicorp/random"

$random: rnd.#Provider

base: $random.#Resource.random_integer & {min: 1, max: 9, seed: "base"}

port: $random.#Resource.random_integer & {
	min:  20000 + base.result
	max:  20100
	seed: "port"
}
```

```sh run
pravo init > /dev/null
pravo apply -auto-approve > /dev/null
pravo state list
```

```text out
base
port
```

### Preview

```sh run
pravo plan --destroy
```

```text out
base: Refreshing state... [id=9]
port: Refreshing state... [id=20093]

pravo will perform the following actions:

  -  port  random_integer  destroy
  -  base  random_integer  destroy

  # port (random_integer) will be destroyed
  - port: {
  -     id:     "20093"
  -     max:    20100
  -     min:    20009
  -     result: 20093
  -     seed:   "port"
    }

  # base (random_integer) will be destroyed
  - base: {
  -     id:     "9"
  -     max:    9
  -     min:    1
  -     result: 9
  -     seed:   "base"
    }

Plan: 0 to add, 0 to change, 2 to destroy.
Graph: 2 resources in state · refreshed 2
```

The `Graph:` line counts the nodes in the state. `port` comes first, because it depends on `base`.

### Refuse deletions with a policy

A policy whose rule allows no destroy action, such as `summary: destroy: 0`, refuses the command before anything is deleted. `destroy` prints the plan and asks for the confirmation, and then the policies in force judge the plan, under the locks, before the transaction starts. A violation is exit code 5, and the state is untouched. See [Policies](policies-overview.md) and [Operating policies](policies-operations.md#destroy).

### Destroy

```sh run
pravo destroy -auto-approve
```

```text out
base: Refreshing state... [id=9]
port: Refreshing state... [id=20093]
...
Plan: 0 to add, 0 to change, 2 to destroy.
Graph: 2 resources in state · refreshed 2
port: Destroying... [id=20093]
port: Destruction complete after 0s
base: Destroying... [id=9]
base: Destruction complete after 0s

Destroy complete! Resources: 0 added, 0 changed, 2 destroyed. [txn <txn>]
```

The state is empty afterwards. The specification and the lock file stay.

```sh run
pravo state list
```

### Protect a resource

`$lifecycle: prevent_destroy: true` on a resource that the specification declares refuses `pravo destroy` and `pravo plan --destroy` while the resource is in the state. Add it to `port`:

```cue file=main.cue hl="10"
package demo

import rnd "pravo.dev/providers/hashicorp/random"

$random: rnd.#Provider

base: $random.#Resource.random_integer & {min: 1, max: 9, seed: "base"}

port: $random.#Resource.random_integer & {
	$lifecycle: prevent_destroy: true
	min:        20000 + base.result
	max:        20100
	seed:       "port"
}
```

```sh run exit=1
pravo apply -auto-approve > /dev/null
pravo destroy -auto-approve
```

```text out
Error: destroy refused: $lifecycle.prevent_destroy is set on port; remove the setting from the specification to destroy the resource
```

The refusal names each resource that has the setting. It comes before the plan, so nothing is deleted, not even the resources without the setting:

```sh run
pravo state list
```

```text out
base
port
```

The setting also refuses a replacement of the resource, because a replacement deletes it:

```sh run exit=1
pravo plan --replace port
```

```text out
port: Refreshing state... [id=20093]

Error: port: replacement requires destroying the resource, but $lifecycle.prevent_destroy is set
```

A resource that the specification does not declare has no `$lifecycle` to read, but its record kept the setting. Remove `port` from the specification. `pravo destroy` warns that the guard went with the block, and with `--auto-approve` it refuses to delete `port` until the command names it:

```cue file=main.cue
package demo

import rnd "pravo.dev/providers/hashicorp/random"

$random: rnd.#Provider

base: $random.#Resource.random_integer & {min: 1, max: 9, seed: "base"}
```

```sh run exit=1
pravo destroy -auto-approve 2>&1 | grep -E '^(Warning|Error)'; test "$(pravo state list | wc -l)" -eq 2 && exit 1
```

```text out
Warning: port: $lifecycle.prevent_destroy guarded this resource, and its block is gone from the specification, so the guard is gone with it; the plan destroys it
Error: --auto-approve will not destroy port: it carried $lifecycle.prevent_destroy, and its block is gone from the specification. Declare the block again, or name the resource with --allow-destroy port
```

```sh run
pravo destroy -auto-approve --allow-destroy port | grep '^Destroy complete'
```

```text out
Destroy complete! Resources: 0 added, 0 changed, 2 destroyed. [txn <txn>]
```

To refuse deletions of every kind, declare a plan policy, as above.

## See also

- [`pravo plan`](plan.md) with `--destroy` previews the deletions.
- [`pravo state rm`](state.md#mv-and-rm) forgets a node without destroying the object.
- [Meta fields](spec-meta-fields.md) describes `$lifecycle`.
