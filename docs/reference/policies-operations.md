---
title: Operating policies
description: Where each command judges a policy, what a stale plan does, how to retire a policy, how to roll a rule out and test it, and what a policy does and does not guarantee.
order: 43
group: Policies
env:
  PRAVO_PASSPHRASE: an example passphrase
  PRAVO_CONFIG_DIR: people/ada
normalize:
  - pattern: 'pravo [0-9]+\.[0-9][^\s,]*'
    replace: 'pravo <version>'
  - pattern: '(?m)^Downloading .*\n'
    replace: ''
  - pattern: '\[id=[a-z]+-[a-z]+\]'
    replace: '[id=<pet>]'
  - pattern: '\[id=[A-Za-z0-9_-]{6}\]'
    replace: '[id=<seed>]'
  - pattern: '\[txn [0-9TZ]+-[0-9a-f]{6}\]'
    replace: '[txn <id>]'
  - pattern: 'plan:1:[0-9]+'
    replace: 'plan:1:N'
  - pattern: '[0-9]{8}T[0-9]{6}Z-[0-9a-f]{6}'
    replace: '<txn>'
  - pattern: 'until [0-9T:Z+-]+'
    replace: 'until <time>'
  - pattern: '<sealed:[0-9a-f]+>'
    replace: '<sealed>'
  - pattern: 'since [0-9TZ:-]+\)'
    replace: 'since <time>)'
  - pattern: 'plan-[0-9a-f]{8}'
    replace: 'plan-<id>'
  - pattern: 'sha256:[0-9a-f]{64}'
    replace: 'sha256:<digest>'
  - pattern: '"[a-z]+-[a-z]+" → '
    replace: '"<pet>" → '
---

Every command that applies is judged by the same versions: the policies in force in the state. There is no flag to name a policy or to leave one out.

| Command | The policies are judged | A violation |
|---|---|---|
| `plan` | After the plan is printed, as feedback. | Exit 5. |
| `plan --out FILE`, `plan --store` | After the plan is printed, before it is saved. | Exit 5. Nothing is saved. |
| `apply FILE`, `apply ID`, `apply` | Under the locks, after the staleness checks and before the transaction starts, against the whole plan file. | Exit 5. Nothing is applied. A rejected transaction is recorded. |
| `destroy` | As `apply`, after the plan of deletions is printed. | Exit 5. Nothing is destroyed. |
| `show FILE` | After the plan is printed, as a warning. | A warning. Exit 0. |
| `mcp` | By the `plan` and `apply` tools, as above. | Exit 5 from the tool call. |

A plan with no create, update, replace or delete is not judged. A change to a policy is never judged. How rules are written is on [Writing policies](policies-writing.md), and what a policy is is on [Policies](policies-overview.md).

Work in an empty directory. The root is `infra`, the rules are in `policy`, and the state is local and sealed to ada. `set-rule.sh NAME FILE` writes a rule into a policy node of the root. It applies nothing.

```cue file=infra/main.cue
package infra

import (
	"pravo.dev/pravo"
	rnd "pravo.dev/providers/hashicorp/random"
)

$random: rnd.#Provider & {$version: "~> 3.6"}

seed: $random.#Resource.random_id & {byte_length: 4}

pet: $random.#Resource.random_pet & {
	length: 2
	keepers: owner: "platform"
}

ticket: $random.#Resource.random_integer & {
	seed: "fixed"
	min:  1
	max:  99
	keepers: source: pet.id
}

name: pravo.#Output & {value: pet.id}
```

```sh file=set-rule.sh title="set-rule.sh"
#!/bin/sh
# set-rule.sh NAME FILE: make the contents of FILE the rule of the policy NAME of the root.
{
	printf 'package infra\n\nimport "pravo.dev/pravo"\n\n%s: pravo.#Policy & {rule: {\n' "$1"
	sed 's/^\(.\)/\t\1/' "$2"
	printf '\t}}\n'
} > "infra/policy-$1.cue"
```

```cue file=policy/no-destroy.cue
// A managed resource is neither deleted nor replaced.
changes: [...{
	addr:   string
	mode:   string
	action: string
	if mode == "managed" && (action == "delete" || action == "replace") {
		error("\(addr): \(action) is not allowed")
	}
}]
```

```cue file=policy/owner.cue
// Every random_pet that is created carries an owner.
changes: [...{
	type:   string
	action: string
	if type == "random_pet" && action == "create" {
		after: keepers: owner: string & !=""
	}
}]
```

```sh run hidden
chmod +x set-rule.sh
mkdir -p infra/.pravo/access
pravo -C infra id new --name ada | grep '^  ada ssh' | sed 's/^  //' > infra/.pravo/access/readers.txt
pravo -C infra init
pravo -C infra protect init --encrypt --yes --allow-local
```

## Plan and apply

A plan that adds a policy is not judged by it. The plan prints the policy beside the resources, and the apply writes the policy after the resources:

```sh run
./set-rule.sh no_destroy policy/no-destroy.cue
pravo -C infra plan --out first.plan 2>&1 | sed -n '/^Plan:/,/^Scope/p'
pravo -C infra apply first.plan | grep '^Apply complete'
ls infra/pravo.state/policy
```

```text out
Plan: 3 to add, 0 to change, 0 to destroy.
Policies: +1 new, ~0 changed, -0 removed.
  + no_destroy (sha256:0c23a31e78bd)
Scope: planned 3
Apply complete! Resources: 3 added, 0 changed, 0 destroyed. [txn <id>]
no_destroy@00000001.json
```

A plan with a policy entry and no resource change is not judged, so a second policy is added without a verdict:

```sh run
./set-rule.sh owner policy/owner.cue
pravo -C infra plan --out second.plan 2>&1 | sed -n '/^Policies/,/^Scope/p'
pravo -C infra apply second.plan | grep '^Apply complete'
```

```text out
Policies: +1 new, ~0 changed, -0 removed.
  + owner (sha256:396a91be1092)
Scope: planned 0 · skipped 3 · not read 3
Apply complete! Resources: 0 added, 0 changed, 0 destroyed. [txn <id>]
```

From then on every plan that changes a resource is judged. A plan prints one line for each policy in force, and the transaction of its apply lists the versions that judged it:

```sh run
cat >> infra/main.cue <<'CUE'

extra: $random.#Resource.random_pet & {length: 2, keepers: owner: "ops"}
CUE
pravo -C infra plan --out third.plan 2>&1 | grep '^Policies'
pravo -C infra apply third.plan | grep '^Apply complete'
pravo -C infra state log --json | jq -c '.[0] | {kind, status, policies}'
```

```text out
Policies: 2 satisfied.
Apply complete! Resources: 1 added, 0 changed, 0 destroyed. [txn <id>]
{"kind":"apply","status":"applied","policies":["no_destroy@1:0c23a31e78bda4155de6c4983b382b0041de2fe21627240eca920dfc8a2972dc","owner@1:396a91be1092531ea328cee8ac7015cfecf66f28bb4975e82538005fc80ddd30"]}
```

The list is part of what the signed start of the transaction covers. [What a policy guarantees](#what-a-policy-guarantees) says what that proves.

## A violation applies nothing

Change the root so that the plan holds a replacement of `seed`, `pet` and `ticket`. The plan is printed and refused, and `--out` writes no file:

```sh run
cp infra/main.cue base.cue
sed -i 's/length: 2, keepers/length: 3, keepers/; s/^\tlength: 2$/\tlength: 3/; s/byte_length: 4/byte_length: 5/' infra/main.cue
pravo -C infra plan --out change.plan 2>&1 | sed -n '/^Error/,$p'
test -e change.plan || echo "change.plan does not exist"
```

```text out
Error: the plan violates the policy no_destroy@1 (sha256:0c23a31e78bd):
changes.0: seed: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.1: pet: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.2: ticket: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.3: extra: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")

change.plan does not exist
```

`apply` judges again under the locks. A plan that a policy refuses applies nothing, and the transaction is recorded as rejected, with the versions and the plan that were judged. The revision of the node `seed` is still 1:

```sh run
pravo -C infra apply --auto-approve 2>&1 | sed -n '/^Error/,$p'
pravo -C infra state log --json | jq -c '.[0] | {kind, status, policies}'
pravo -C infra state query 'resources.seed.revision'
```

```text out
Error: the plan violates the policy no_destroy@1 (sha256:0c23a31e78bd):
changes.0: seed: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.1: pet: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.2: ticket: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.3: extra: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")

{"kind":"apply","status":"rejected","policies":["no_destroy@1:0c23a31e78bda4155de6c4983b382b0041de2fe21627240eca920dfc8a2972dc","owner@1:396a91be1092531ea328cee8ac7015cfecf66f28bb4975e82538005fc80ddd30"]}
1
```

The whole plan file is judged, whatever an earlier stage applied and whatever `--only` selects. A limit on the size of a plan cannot be passed by applying the plan in stages.

## Retire a policy

There is no waiver and no break-glass flag. A policy that refuses every plan is retired by removing it from the specification. A change to a policy is not judged, so the apply that removes it passes whatever the policy says, and it writes a signed removal. Add a policy that refuses every change, and see what it does to a plan:

```cue file=policy/freeze.cue
// Nothing changes.
changes: []
```

```sh run
./set-rule.sh freeze policy/freeze.cue
pravo -C infra apply --auto-approve 2>&1 | grep -E '^(Policies|Apply complete)'
sed -i 's/length: 2, keepers/length: 3, keepers/; s/^\tlength: 2$/\tlength: 3/' infra/main.cue
pravo -C infra plan 2>&1 | sed -n '/^Error/,$p'
```

```text out
Policies: +1 new, ~0 changed, -0 removed.
Error: the plan violates the policy no_destroy@1 (sha256:0c23a31e78bd):
changes.0: seed: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.1: pet: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.2: ticket: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.3: extra: replace is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
```

Remove the file of the policy. The plan prints the removal, the apply passes, and the resource change that follows is judged by the policies that remain:

```sh run
rm infra/policy-freeze.cue
cp base.cue infra/main.cue
pravo -C infra plan 2>&1 | sed -n '/^Policies/,/^Scope/p'
pravo -C infra apply --auto-approve | grep '^Apply complete'
ls infra/pravo.state/policy
```

```text out
no_destroy@00000001.json
owner@00000001.json
```

The removal is a version with empty text, signed like any other. Every apply is signed, so the log names who retired the policy and when. Control of a policy is review of the files that declare it.

## Destroy

`destroy` is a plan of deletions. It is printed and confirmed, and then judged by the policies in force before it is executed.

```sh run
pravo -C infra destroy --auto-approve 2>&1 | sed -n '/^Plan:/,$p'
```

```text out
Plan: 0 to add, 0 to change, 4 to destroy.
Scope: 4 resources in state · refreshed 4

Error: the plan violates the policy no_destroy@1 (sha256:0c23a31e78bd):
changes.0: extra: delete is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.1: seed: delete is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.2: ticket: delete is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.3: pet: delete is not allowed:
    ./infra/policy-no_destroy.cue:7, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
```

Exit code 5, and `pravo state list` still shows all four nodes:

```sh run
pravo -C infra state list
```

```text out
extra
pet
seed
ticket
```

## The MCP server

`pravo mcp` takes no policy. Its `plan` and `apply` tools run the same commands, so they are judged by the same versions, and a tool argument cannot remove a policy.

- The server applies only from saved plan files, and refuses the id of a plan stored in the state: `pravo plan pull ID FILE` writes one to a file. It refuses a tool argument that is empty or begins with `-` for the values that reach the command line as a word of their own: `planfile`, `addr`, `addrs`, `types` and `expression`. The refusal is a tool result with `isError` true, returned before any pravo process runs.

A session against a root with a pending replacement. The client sends `initialize` and three tool calls: `pravo_plan` with an output file, `pravo_apply_plan` with `-auto-approve` as the file name, and `pravo_state_log`:

```sh run
sed -i 's/length: 2, keepers/length: 3, keepers/; s/^\tlength: 2$/\tlength: 3/' infra/main.cue
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"pravo_plan","arguments":{"out":"mcp.plan"}}}' \
  '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"pravo_apply_plan","arguments":{"planfile":"-auto-approve"}}}' \
  '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"pravo_state_log","arguments":{}}}' \
  | pravo -C infra mcp 2>/dev/null \
  | jq -c '{id, isError: .result.isError, exit_code: .result.structuredContent.exit_code}'
```

```text out
{"id":1,"isError":null,"exit_code":null}
{"id":2,"isError":true,"exit_code":5}
{"id":3,"isError":true,"exit_code":null}
{"id":4,"isError":false,"exit_code":0}
```

The plan call is refused with exit code 5. The apply call is refused before a process runs, so it has no `exit_code`. This binds the tool, not the process around it. An agent with a shell, or with its own credentials, is not bound by the policies of the state.

## Before the verdict

A plan is not read-only. By the time a policy gives its verdict, pravo has:

- installed the providers and updated the lock file;
- refreshed the records it looked at whose refresh age had run out, writing the refreshed state, and marked a record whose object differs or is gone;
- read the objects that `$import` names, and staged the `$from` moves and the imports in memory, without writing a record: the apply writes them;
- read data sources and opened ephemeral resources, which runs provider code with the invoker's credentials; and
- taken the reservation, if `--reserve` was given. A refusal does not release it. It expires.

```sh run
pravo -C infra plan --reserve 15m 2>&1 | grep -E '^(Reserved|Error)'
pravo -C infra state locks
```

```text out
Reserved 3 nodes until <time>.
Error: the plan violates the policy no_destroy@1 (sha256:0c23a31e78bd):
extra  reserved by ada until <time> pravo -C infra plan --reserve 15m
pet  reserved by ada until <time> pravo -C infra plan --reserve 15m
ticket  reserved by ada until <time> pravo -C infra plan --reserve 15m
```

The reservation of the refused plan stays until it expires, and it keeps other actors out of those nodes. Release it by hand:

```sh run
for a in pet ticket extra; do pravo -C infra state unlock $a; done
```

```text out
Unlocked pet
Unlocked ticket
Unlocked extra
```

The guarantee concerns changes to infrastructure. `plan --out` writes no refused plan, and `apply` and `destroy` ask no provider to create, update or delete anything unless every policy in force is satisfied.

## Rolling out and testing

A rule that blocks the wrong plans stops work. A rule that blocks nothing protects nothing. Try a rule where it cannot block, then let it block.

### Current violators

A plan judges only what it changes. List what already breaks a rule from the state, and fix it before the rule blocks anyone. A rule that every pet sets a `prefix` blocks no plan today, and the pets that exist do not set one. The query lists them:

```sh run
cp base.cue infra/main.cue
pravo -C infra state query '[for a, r in resources if r.type == "random_pet" if r.attributes.prefix == null {a}]'
```

```text out
["extra", "pet"]
```

When the list is empty, add the rule. The two `if` clauses are chained so that the comparison is read only for pets. Joined with `&&`, the query fails with `undefined field` on the records of other types.

### Try a rule on plans you have

`pravo policy test` holds a rule, or a draft file of one, against the stored plans and plan files and says which it would refuse and why, without writing anything. The policy studio of the viewer does the same with an editor and a live verdict. See [`pravo policy`](policy.md) and [the studio](viewer-sections.md#the-studio).

### A scratch root

Rehearse a rule in a copy of the root with its own state, where an apply costs nothing. Seal the scratch state to your own identity, apply the rule there, and read the verdict of `plan` on the changes you expect it to refuse. [Writing policies](policies-writing.md) does this with `set-rule.sh`. Nothing the scratch state records reaches the real one.

### An advisory file

Start a new rule in an advisory file, evaluated outside pravo on a plan that was already produced, in a pipeline step that is allowed to fail. `pravo eval -e NAME.rule --raw` prints a rule as written, which makes it a file. `cue vet` reads a plan document with the same CUE version as pravo:

```text
pravo eval -e no_destroy.rule --raw > rule.cue
pravo plan --json > fixture.json
cue vet -c rule.cue fixture.json
```

`pravo version` prints the CUE version of the binary. With a Go toolchain, `go install cuelang.org/go/cmd/cue@v0.17.1` installs that release; use the version that your `pravo version` prints. `-c` asks for a concrete result, which is what pravo asks. The messages carry the position in the fixture in place of `plan:1:N`. The document that `plan --json` prints has fields the judged document lacks, such as `summary.blast_radius`: see [The plan document in a policy](policies-plan-document.md#what-the-judged-document-leaves-out). A fixture is a plan document, and the document is not masked: scrub it, or write it by hand, before it goes into a repository.

## Exemptions

A rule that must have exceptions says which objects are excepted. Key an exemption to the type, the provider and the recorded id, which belong to the object. Do not key it to `addr` or `name`: they are the author's labels and move with `$from`. The id is in `before`, which is absent for a create, so test its presence. The `ticket` has a seed, so its id is the same on every machine:

```sh run
pravo -C infra state query 'resources.ticket.attributes.id'
```

```text out
"57"
```

```cue file=policy/no-destroy-except.cue
// A managed resource is neither deleted nor replaced, except the objects
// listed here by type and by the id the provider recorded.
_exempt: [
	{type: "random_integer", id: "57"},
]

changes: [...{
	addr:    string
	mode:    string
	type:    string
	action:  string
	before?: {id: string}

	_listed: *false | bool
	if before != _|_ {
		for e in _exempt if e.type == type && e.id == before.id {
			_listed: true
		}
	}
	if mode == "managed" && (action == "delete" || action == "replace") && !_listed {
		error("\(addr): \(action) is not allowed")
	}
}]
```

An edit to this list is an edit to the policy, which is reviewed like the rest of the root. Replace `no_destroy` with this rule, and change the pet, the seed and the ticket so that all three are replaced. The ticket may be replaced and the others may not:

```sh run
./set-rule.sh no_destroy policy/no-destroy-except.cue
pravo -C infra apply --auto-approve 2>&1 | grep -E '^(Policies|Apply complete)'
sed -i 's/length: 2, keepers/length: 3, keepers/; s/^\tlength: 2$/\tlength: 3/; s/byte_length: 4/byte_length: 5/' infra/main.cue
pravo -C infra plan 2>&1 | sed -n '/^Error/,$p'
```

```text out
Policies: +0 new, ~1 changed, -0 removed.
Policies: +0 new, ~1 changed, -0 removed.
Apply complete! Resources: 0 added, 0 changed, 0 destroyed. [txn <id>]
Error: the plan violates the policy no_destroy@2 (sha256:a1521d7920e4):
changes.0: seed: replace is not allowed:
    ./infra/policy-no_destroy.cue:12, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.1: pet: replace is not allowed:
    ./infra/policy-no_destroy.cue:12, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
changes.3: extra: replace is not allowed:
    ./infra/policy-no_destroy.cue:12, in the field changes of the policy no_destroy: error("\(addr): \(action) is not allowed")
```

## Verify a receipt

The signed start of an apply lists the versions that judged it and the digest of the plan. `pravo state verify` checks both against the state. Store a plan, apply it by its id, and verify the transaction:

```sh run
cp base.cue infra/main.cue
cat >> infra/main.cue <<'CUE'

second: $random.#Resource.random_pet & {length: 2, keepers: owner: "ops"}
CUE
pravo -C infra plan --store 2>&1 | grep '^Stored'
ID=$(pravo -C infra plan list | awk 'NR==1 {print $1}')
pravo -C infra apply "$ID" | grep '^Apply complete'
TXN=$(pravo -C infra state log --json | jq -r '.[0].id')
pravo -C infra state verify "$TXN"
```

```text out
Stored the plan as plan-<id>; unless it is applied it is removed after 7 days. To apply exactly these actions, run:
Apply complete! Resources: 1 added, 0 changed, 0 destroyed. [txn <id>]
Transaction <txn>
  signed by ada, pravo <version>
  plan      sha256:<digest>
  judged by 2 policy versions:
    no_destroy@2:a1521d7920e4b11b9553a88cb2a7552e62d4415729c3e21a86233288ab3592ac
    owner@1:396a91be1092531ea328cee8ac7015cfecf66f28bb4975e82538005fc80ddd30
Verified.
```

The command finds the plan by the id that the transaction names, or takes it from `--plan FILE`. It exits with 0 when the signatures verify, the plan has the digest that the transaction signed, and every version listed passes on the plan. A bad signature, a plan with another digest or a version whose text is not the listed one is exit code 7. A rule that fails on the plan is exit code 5. Anything else that stops the check, such as a plan that is not kept, is exit code 1 with the reason.

A plan that an apply judged is marked kept: `pravo plan gc` does not remove it, so the receipt can be checked later. A plain `apply` without a plan names the digest of the plan it built, and keeps no plan, so its receipt lists the versions and cannot be run again.

## Ask for approvals

A rule can ask for approvals as well as refuse. A rule that sets `approvals` on the plan it matches makes the apply wait until enough keys have approved that plan. `min` is how many distinct keys, `role` the weakest role that counts (`"writer"`, the default, or `"admin"`), and `self` whether the key that stored the plan may approve it (`false` by default). With `hardware: true` an approval counts only when it was signed by a security key (`sk-ssh-ed25519@openssh.com`) that reported a touch, so that a stolen key file or a job that holds a software key cannot approve; a key made with `no-touch-required` does not count. An admin applies without approvals as before, so keep the admin role off the keys of a pipeline. A rule picks out the plans it asks for with a disjunction, since a rule cannot test the plan with `if` outside a list template:

```cue
// A plan that destroys anything needs two approvals, one of them from an admin.
big_destroys: pravo.#Policy & {rule: {
	{summary: destroy: 0} | {summary: destroy: >0, approvals: {min: 2, role: "admin"}}
}}
```

When several policies ask, the strongest wins: the largest `min`, the highest `role`, and the key that stored the plan counts only if every one of them allows it. The approvals belong to a stored plan, so a plan that needs them is made with `pravo plan --store`, approved with [`pravo plan approve ID`](plan.md#approve-a-stored-plan) by other keys, and applied by its id. `pravo apply` of a file or without an id refuses such a plan, because there is nowhere to keep an approval. The refusal is exit code 5 and says how many approvals the plan has and how many it needs.

An admin needs no approval, and a readers file without roles makes every key an admin, so a state with one member applies as it did before. A plan that edits a policy that asks for approvals needs one admin's approval of its own, from a key other than the one that stored it, so that a writer cannot end the requirement with a plan that no rule judges. Removing a policy is an admin's apply, whether or not the policy asks for approvals: a writer's apply of a removal is refused whatever the approvals. Adding a policy needs none. These roles are the ones that decide for the state: when the state holds roles that the readers file does not pin, a key is judged by the lower of its role in the file and its role in the state, so a file that dropped the `roles-genesis` line, or gives `role:admin`, does not skip an approval or the removal of a policy. The refusal then names the roles stored in the state.

An approval is a signature over the digest of the plan, so it holds for that plan alone and a plan whose content changed needs its own. Whether the key may approve is decided at apply from the readers file: a key that was demoted, or that is not in the readers file any more, stops counting. A state that is not sealed has no approvals, because it has no signatures. `pravo plan show ID` and the plan strip of [the viewer](viewer-sections.md#the-plans-section) name who approved.

Two more members join the state: dan and eve, both writers, while ada is an admin. [Roles](roles.md) are the fifth field of the readers file, and `rewrap` writes the locks of the new readers to `meta.json`:

```sh run hidden
PRAVO_CONFIG_DIR=people/dan pravo -C infra id new --name dan > /dev/null
PRAVO_CONFIG_DIR=people/eve pravo -C infra id new --name eve > /dev/null
```

```sh run
{
  echo "$(pravo -C infra id show | tail -n 1 | sed 's/^ *//') role:admin"
  echo "$(PRAVO_CONFIG_DIR=people/dan pravo -C infra id show | tail -n 1 | sed 's/^ *//') role:writer"
  echo "$(PRAVO_CONFIG_DIR=people/eve pravo -C infra id show | tail -n 1 | sed 's/^ *//') role:writer"
} > infra/.pravo/access/readers.txt
pravo -C infra protect rewrap --yes | tail -n 1
```

```text out
meta.json updated
```

A rule asks for one approval of any plan that adds a resource. ada applies it; a policy that is added is not judged, and an admin needs no approval:

```cue file=policy/second-opinion.cue
// A plan that adds a resource is applied once a writer other than its author has approved it.
{summary: add: 0} | {summary: add: >0, approvals: {min: 1}}
```

```sh run
./set-rule.sh second_opinion policy/second-opinion.cue
pravo -C infra apply --auto-approve 2>&1 | grep -E '^(Policies|Apply complete)'
```

```text out
Policies: +1 new, ~0 changed, -0 removed.
Policies: +1 new, ~0 changed, -0 removed.
Apply complete! Resources: 0 added, 0 changed, 0 destroyed. [txn <id>]
```

dan adds a pet and stores the plan. The policies are satisfied, and the plan is stored. His apply is refused, because nobody has approved it and his own key does not count:

```sh run
cat >> infra/main.cue <<'CUE'

third: $random.#Resource.random_pet & {length: 2, keepers: owner: "ops"}
CUE
PRAVO_CONFIG_DIR=people/dan pravo -C infra plan --store 2>&1 | grep -E '^(Policies|Stored)'
ID=$(pravo -C infra plan list | awk 'NR==1 {print $1}')
PRAVO_CONFIG_DIR=people/dan pravo -C infra apply "$ID" --auto-approve > apply.out 2>&1; echo "exit=$?"
sed -n '/^Error/,$p' apply.out
```

```text out
Policies: 3 satisfied (approvals are counted when the plan is applied).
Stored the plan as plan-<id>; unless it is applied it is removed after 7 days. To apply exactly these actions, run:
exit=5
Error: the plan plan-<id> needs 1 approval by a writer or an admin (policy second_opinion, version 1) and has 0. The key that stored the plan does not count. Ask an admin to review it (pravo plan show plan-<id>) and run pravo plan approve plan-<id>; then apply again.
```

eve approves the plan, and dan applies it. `plan show` names who approved:

```sh run
ID=$(pravo -C infra plan list | awk 'NR==1 {print $1}')
PRAVO_CONFIG_DIR=people/eve pravo -C infra plan approve "$ID"
PRAVO_CONFIG_DIR=people/dan pravo -C infra apply "$ID" --auto-approve | grep '^Apply complete'
pravo -C infra plan show "$ID" | grep -E '^(Stored plan|  approved)'
```

```text out
Approved plan-<id> as eve.
Policy: needs 1 approval by a writer or an admin (policy second_opinion, version 1); has 1 (met)
Apply complete! Resources: 1 added, 0 changed, 0 destroyed. [txn <id>]
Stored plan plan-<id> by dan, just now (applied)
  approved: eve (writer)
```

A writer may edit a policy, and the edit is a plan with no resource change, which no rule judges. A change to a policy that asks for approvals therefore needs an admin's approval of its own. dan rewrites the rule so that it asks for nothing, and his apply waits for an admin:

```cue file=policy/no-opinion.cue
// Nothing to approve.
summary: add: >=0
```

```sh run
./set-rule.sh second_opinion policy/no-opinion.cue
PRAVO_CONFIG_DIR=people/dan pravo -C infra plan --store 2>&1 | grep -E '^(Policies|Stored)'
ID=$(pravo -C infra plan list | awk 'NR==1 {print $1}')
PRAVO_CONFIG_DIR=people/dan pravo -C infra apply "$ID" --auto-approve 2>&1 | sed -n '/^Error/,$p'
./set-rule.sh second_opinion policy/second-opinion.cue
```

```text out
Policies: +0 new, ~1 changed, -0 removed.
Stored the plan as plan-<id>; unless it is applied it is removed after 7 days. To apply exactly these actions, run:
Error: the plan plan-<id> needs 1 approval by an admin (a change to policy second_opinion, version 1) and has 0. The key that stored the plan does not count. Ask an admin to review it (pravo plan show plan-<id>) and run pravo plan approve plan-<id>; then apply again.
```

With `--json`, `pravo plan approve` prints `id`, `approved_by` and `at`, and the refusal of an apply is the error object with code 5. [Approve a plan](../how-to/approve-a-plan.md) walks through the same with two people and the viewer.

## What is recorded

The signed start of every apply that judged a plan carries the sorted list `NAME@SEQ:SHA-256`, and the transaction log shows it. A version is signed by the identity that applied it. `pravo state log` shows the transaction, and `pravo state verify` shows the versions. The record is as writable as the state it is in, and signatures make a change visible: they do not prevent it.

Telemetry counts a refusal by a policy in `pravo.rejections` with the reason `policy`. See [Telemetry](telemetry.md).

## What a policy guarantees

What a policy guarantees depends on four rights: write access to the policy source, to the job definition and to the state store, and the cloud credentials. [The trust anchor](../concepts/policies.md#the-trust-anchor) states what each right allows.

- `plan --out` and `plan --store` save no plan that violates a policy in force.
- `apply` and `destroy` ask no provider to create, update or delete anything unless every policy in force is satisfied by the whole plan.
- A policy version is signed by its writer, and the state refuses a version whose signature does not verify.
- The transaction of an apply names the versions that judged it, and `pravo state verify` runs them again on the plan.
- `pravo mcp` runs the same commands, and a tool argument cannot remove a policy.

## What a policy does not guarantee

A policy binds the invocations of pravo that read the state, and it judges the plan that the specification, the state and the providers produce. [Constraints and policies](../concepts/policies.md#what-a-policy-does-not-guarantee) lists each limit. Typos that forbid nothing are in [Writing policies](policies-writing.md#mistakes-that-forbid-nothing). Operations on the state and calls to the cloud API are outside pravo. A reader who can apply can write a new version of a policy, and the signed version names who did.

## Errors

| Message | Exit code | When |
|---|---|---|
| `the plan violates the policy NAME@SEQ (sha256:<12 hex>):` followed by details | 5 | A plan does not satisfy a version in force. |
| `the policy NAME changed since the plan was made (the plan is from version N, the state has M)` | 3 | A plan with a policy entry meets another version. |
| `the root declares policies, and a policy version is signed: the state must be sealed (pravo protect init --encrypt)` | 5 | A root with a policy on a state that is not sealed. |
| The messages under [The rule](policies-overview.md#the-rule) | 6 | A rule that cannot be used. |
| A policy version whose signature does not verify, or a gap in the numbers | 7 | The state holds a version that no key signed. |

Exit code 5 also means a CUE module that does not match its lock: `pravo mod verify` exits with 5. All the codes are in [Exit codes](exit-codes.md).

## See also

- [Run pravo in a pipeline](../how-to/ci.md) shows the plan job and the apply job.
- [Let an agent plan and apply](../how-to/agents-and-mcp.md) binds the tool server to the policies of the state.
- [`pravo mcp`](mcp.md) lists the tools.
