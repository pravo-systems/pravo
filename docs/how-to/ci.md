---
title: Run pravo in a pipeline
description: Validate without credentials, plan under a policy, apply a saved or a stored plan, wait for an approval, find drift, test offline and keep a trace of each job, with the exit code of every step.
order: 1
minutes: 15
needs: pravo and `jq` on the runner. B7 teaches saved plans and B11 teaches policies.
done_when: "A plan job saves a plan under a policy, an apply job applies that file, and each step ends with the exit code in the table."
level: intermediate
env:
  PRAVO_PASSPHRASE: an example passphrase
  PRAVO_CONFIG_DIR: people/ada
normalize:
  - pattern: '(?m)^Downloading .*\n'
    replace: ''
  - pattern: '\[txn [0-9TZ]+-[0-9a-f]{6}\]'
    replace: '[txn <id>]'
  - pattern: '\[id=[^\]]+\]'
    replace: '[id=<id>]'
  - pattern: 'created [0-9]{4}-[0-9]{2}-[0-9]{2} [0-9:]{8}'
    replace: 'created <time>'
  - pattern: 'sha256:[0-9a-f]{12}'
    replace: 'sha256:<digest>'
group: Operate
keywords: "github actions gitlab ci pipeline exit code"
---

A pipeline needs four answers: does the specification evaluate, what changes, what exactly was applied and did anything change outside pravo. Each is a command with an exit code.

Work in an empty directory. It stands for the repository. The root is `app/`. It declares a policy, `no_destroy`, in `app/policy.cue`, and its state is sealed to one reader so that the policy can be signed. Every command uses `-C app`, which runs pravo as if it started in `app/`.

```cue file=app/main.cue title="app/main.cue"
package ci

import (
	rnd "pravo.dev/providers/hashicorp/random"
	loc "pravo.dev/providers/hashicorp/local"
)

// Pinned, so that a pipeline cannot pick up a new major version unnoticed.
$random: rnd.#Provider & {$version: "~> 3.6"}
$local: loc.#Provider & {$version: "~> 2.5"}

server: $random.#Resource.random_pet & {length: 2}
port: $random.#Resource.random_integer & {min: 8000, max: 8999}

note: $local.#Resource.local_file & {
	filename: "note.txt"
	content:  "\(server.id)\n"
}
```

```cue file=app/policy.cue title="app/policy.cue"
package ci

import "pravo.dev/pravo"

no_destroy: pravo.#Policy & {
	rule: {
		// A managed resource is neither deleted nor replaced.
		changes: [...{
			addr:   string
			mode:   string
			action: string
			if mode == "managed" && (action == "delete" || action == "replace") {
				error("\(addr): \(action) is not allowed")
			}
		}]
	}
}
```

## Install pravo on the runner

On GitHub Actions, `pravo-systems/setup-pravo` downloads the release archive for the runner, checks it against `SHA256SUMS` and puts `pravo` on `PATH`. Name a version in a pipeline that must not change under you. `latest` is the newest full release, and a pre-release installs only when named.

```yaml
steps:
  - uses: actions/checkout@v4
  - uses: pravo-systems/setup-pravo@v1
  - run: pravo -C app validate
```

Set `verify-attestation: true` to check the signed provenance of the archive as well. On another system, use the install script from the [quick start](quick-start.md#1-install-pravo).

## Keep a pipeline hard to tamper with

A pipeline holds the credentials of your cloud, so what it downloads and runs deserves the same care as the code it applies. Six habits cover most of it:

- Commit `pravo.lock.cue`. It pins the hash of each provider archive, the fingerprint of the key that signed the registry's checksum list, and the digest of the provider's executable, so a provider that changes after the lock was made is refused. Set `PRAVO_REQUIRE_SIGNED=1` on the job to refuse a source that does not sign at all.
- Pin the lock file with a policy: `pravo providers pin` prints one that holds each provider's version and publisher key, so that an edit of `pravo.lock.cue` in a pull request fails every plan until an admin approves a change of the policy.
- Do not upgrade providers in a pipeline. `pravo init --upgrade` ignores the lock, so run it on a laptop, read the diff of the lock file in a pull request, and let CI only install what the lock names.
- Pin `setup-pravo` and `pravo-action` to a release, set `verify-attestation: true`, and name the pravo `version` in the job, so that a moved tag or a new release changes nothing until you say so.
- Pin every third-party action to the full commit hash, with the release in a comment, and let Dependabot (`package-ecosystem: github-actions`) propose each update as a pull request.
- Give the job the least it needs: `permissions: contents: read`, a plan role that cannot write, and an `environment` with a required reviewer on the job that applies.

## Run pravo from a workflow

`pravo-systems/pravo-action` runs one command and reports it on GitHub. It installs pravo with `setup-pravo`, and uses the latest full release. Set `version` to pin one, or `install: false` after your own install step.

```yaml
name: pravo
on:
  pull_request:
  push:
    branches: [main]
  schedule:
    - cron: "0 5 * * *"
permissions:
  contents: read
  pull-requests: write
  issues: write
jobs:
  plan:
    if: github.event_name == 'pull_request'
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: pravo-systems/pravo-action@v1
        with:
          command: plan
          working-directory: app
  drift:
    if: github.event_name == 'schedule'
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: pravo-systems/pravo-action@v1
        with:
          command: drift
          working-directory: app
          due-limit: "500"
```

`plan` stores the plan, keeps one comment on the pull request up to date and sets the outputs `plan-id`, `has-changes`, `change-kinds`, `exit-code` and `report`. `has-changes` is true for a plan that would change the state in any way, and such a plan is stored and has a `plan-id`: one that only changes an output, moves a record or imports an object counts as much as one that changes a resource. `change-kinds` lists what changes, from `resources`, `outputs`, `moves`, `imports` and `policies`, for a workflow that wants to tell them apart. A plan that a policy refuses is commented and fails the job. `apply` takes `plan-id` and turns the exit codes 3, 4 and 5 into a line that says what to do. `drift` and `discover` keep one open issue up to date with what they find and close it when nothing is left. They pass unless `fail-on-findings` is true. The credentials of the providers and the state are the workflow's: set them in `env`, or log in to the cloud in an earlier step.

| Input | Of | What it does |
|---|---|---|
| `command` | `pravo-action` | `plan`, `apply`, `drift` or `discover`. |
| `working-directory` | `pravo-action` | The root, as `pravo -C` takes it. The default `.` is the root of the repository. |
| `plan-id` | `pravo-action` | With `apply`: the stored plan to apply. |
| `due-limit` | `pravo-action` | With `drift`: how many records one run may read. |
| `fail-on-findings` | `pravo-action` | `true` makes `drift` and `discover` fail the job when they find something. |
| `version`, `install` | both, `install` only on `pravo-action` | Pin a release, or skip the install step. |
| `verify-attestation` | `setup-pravo` | `true` checks the signed provenance of the archive. |

A workflow that plans on every pull request and applies on a push to `main` has the same pieces in one file. The apply job makes the plan itself, because the plan of a pull request describes the branch and not the merged commit; the plan step sets `plan-id`, and the apply step applies exactly that stored plan.

```yaml
name: pravo
on:
  pull_request:
  push:
    branches: [main]
permissions: {}
jobs:
  plan:
    if: github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name == github.repository
    runs-on: ubuntu-latest
    permissions: {contents: read, pull-requests: write, issues: write, id-token: write}
    steps:
      - uses: actions/checkout@v4
        with: {persist-credentials: false}
      - uses: aws-actions/configure-aws-credentials@v4
        with: {role-to-assume: "arn:aws:iam::123456789012:role/plan", aws-region: eu-west-1}
      - uses: pravo-systems/pravo-action@v1
        with: {command: plan, working-directory: app}
  apply:
    if: github.event_name == 'push'
    runs-on: ubuntu-latest
    environment: production
    permissions: {contents: read, id-token: write}
    steps:
      - uses: actions/checkout@v4
        with: {persist-credentials: false}
      - uses: aws-actions/configure-aws-credentials@v4
        with: {role-to-assume: "arn:aws:iam::123456789012:role/apply", aws-region: eu-west-1}
      - id: plan
        uses: pravo-systems/pravo-action@v1
        with: {command: plan, working-directory: app}
      - uses: pravo-systems/pravo-action@v1
        if: steps.plan.outputs.has-changes == 'true'
        with: {command: apply, plan-id: "${{ steps.plan.outputs.plan-id }}", working-directory: app}
```

A complete plan job for one role and a specification that is not committed with its generated packages installs pravo, runs `pravo init`, and then lets the action skip its own install:

```yaml
steps:
  - uses: actions/checkout@v4
  - uses: pravo-systems/setup-pravo@v1
  - run: pravo -C app init
  - uses: pravo-systems/pravo-action@v1
    with: {command: plan, working-directory: app, install: false}
```

The `production` environment is where GitHub asks a reviewer before the job starts. Use two cloud roles: the plan role reads, the apply role writes, and the job that plans a pull request must not be able to assume the apply role. With one role for both, anyone who can open a pull request can plan with write access. The action does not run `pravo init`; commit the generated packages, or add a step that runs it. To run it, install pravo first with `pravo-systems/setup-pravo@v1`, then add a step `run: pravo init` before the `pravo-action` step. If you have one role only, use it in both jobs and the plan job's pull-request trigger is then the only thing that separates reading from writing, so keep the same-repository condition below. A specification that points the state at a test endpoint (`endpoint:` on the state backend) needs that line removed or set per environment before it runs against the real cloud.

A pipeline that must be safe against pull requests from forks has three rules. Trigger on `pull_request`, never on `pull_request_target`. A fork's `pull_request` workflow runs with no secrets and no OIDC token, while `pull_request_target` runs with the secrets of your repository and would hand them to code from the fork. Give the workflow `permissions: {}` at the top and `id-token: write` only to the jobs that need a role. Run the plan job only when `github.event.pull_request.head.repo.full_name == github.repository`, and the apply job only on `push` to `main`, in a GitHub environment that asks for a review. A plan reads the cloud, and a plan job needs credentials that read it and no more; an apply job needs the role that writes. The `validate` job needs no credentials at all, so it can run for every pull request.

A review on GitHub is not an approval that pravo counts: an approval is a signature by a key in the readers file. Either approve with `pravo plan approve ID` on a machine that holds a key, or gate the `apply` job with a GitHub environment and give the job an identity that the policy accepts.

## 1. Check without credentials

`pravo init` installs the providers and generates the packages that `validate`, `plan` and `apply` need. `pravo validate` evaluates the specification against them. It starts no provider and needs no credentials.

```sh run
test -z "$(pravo -C app fmt)" && echo "formatted"
pravo -C app init > /dev/null
pravo -C app validate
```

```text out
formatted
Success! 3 resources, 0 data sources, 0 ephemeral, 0 function calls, 0 outputs across 2 providers.
```

`pravo fmt` prints the name of each file it rewrites, so a clean tree prints nothing and `test -z` passes. A mistake in the specification gives exit code 6 from `validate`.

```cue file=app/bad.cue title="app/bad.cue" status=rejected
package ci

server: length: "two"
```

```sh run exit=6
pravo -C app validate
```

```text out
Error: evaluating ./app:
server.length: conflicting values "two" and 2 (mismatched types string and int):
    ./app/bad.cue:3:17
    ./app/main.cue:12:49
```

`plan` and `apply` report the same error with exit code 6. A pipeline tells a mistake in the code from a failed plan by the code.

```sh run
rm app/bad.cue
```

```sh run hidden
mkdir -p app/.pravo/access
pravo -C app id new --name ada | grep '^  ada ssh' | sed 's/^  //' > app/.pravo/access/readers.txt
pravo -C app protect init --encrypt --yes --allow-local
```

## 2. Ask whether a change is pending

Apply once. Then `plan -detailed-exitcode` exits 0 when the plan is empty and 2 when it has changes.

```sh run
pravo -C app apply -auto-approve | grep '^Apply complete'
pravo -C app plan -detailed-exitcode > /dev/null
echo "exit=$?"
```

```text out
Apply complete! Resources: 3 added, 0 changed, 0 destroyed. [txn <id>]
exit=0
```

Add a resource.

```cue file=app/extra.cue title="app/extra.cue"
package ci

extra: $random.#Resource.random_pet & {length: 2}
```

```sh run
pravo -C app plan -detailed-exitcode > /dev/null
echo "exit=$?"
```

```text out
exit=2
```

A job reads the code from a command that is not in a pipe, because a pipe hides it.

Exit code 0 means that the plan found no change among the resources it looked at: the ones a change reaches and the ones they read. It does not mean that every resource matches its object. A plan does not read the other records, unless it is asked to with `-refresh=expired` or `-refresh=all` or a resource sets a refresh age of its own that has run out, so it is not a drift detector. Step 5 finds drift.

## 3. Read a plan as data

Every command accepts `--json`. Standard output carries the data, and progress goes to standard error. `plan` prints one document.

```sh run
pravo -C app plan --json 2>/dev/null | jq -c '.summary, [.changes[] | select(.action != "no-op") | {addr, action}]'
```

```text out
{"add":1,"change":0,"destroy":0,"read":0,"blast_radius":1}
[{"addr":"extra","action":"create"}]
```

The `addr` of a change is the address of the resource. A pipeline can post the summary on a pull request or compare a number with a budget. `apply` prints one JSON event per line and ends with a summary. A plain `apply --json` that has changes to make needs `-auto-approve`, because there is no prompt.

A pull request is easier to review with the plan in a comment. `--markdown` prints one that names what changes and never a value, and `--store` adds the id and the command that applies the plan:

```text
pravo plan --store --markdown --reason "$REV" > comment.md
```

A workflow posts `comment.md` on the pull request. GitHub draws it with a coloured row for each change, a graph of how the changes connect, and a box for a refusal or an approval that the plan waits for. The job that applies the plan after the merge runs `pravo apply ID --markdown` and appends what it prints to `$GITHUB_STEP_SUMMARY`: the summary of the job then shows what was applied, and for an apply that stopped which changes were made, which failed and which did not start. See [`plan --markdown`](../reference/plan.md#markdown) and [`apply --markdown`](../reference/apply.md#markdown). `pravo drift --markdown` and `pravo discover show --markdown` print an issue body the same way.

## 4. Plan, then apply the file

The plan job saves a plan. The apply job applies that file, and the apply judges it with the policies in the state.

```sh run
pravo -C app plan -out change.plan --reason "build 42" | grep -E '^(Plan|Policies|Saved)'
```

```text out
Plan: 1 to add, 0 to change, 0 to destroy.
Policies: 1 satisfied.
Saved the plan to change.plan. To apply exactly these actions, run:
```

`--reason` is recorded on the plan and on the transaction, and so is the actor. In a sealed state, as here, the actor is the name of the identity that signs, and `--actor` is ignored. Where the state is not sealed, `--actor` is a label that the caller supplies and pravo does not verify. `pravo show` prints the plan with its actor, and `--json` gives the same as data.

```sh run
pravo -C app show change.plan | head -n 1
```

```text out
Saved plan created <time> by "pravo -C app plan --out change.plan --reason build 42" (actor ada)
```

A saved plan is checked against the specification, the provider versions and the state it touches before anything runs. Change the specification after the plan was made.

```cue file=app/extra.cue title="app/extra.cue" hl="3"
package ci

extra: $random.#Resource.random_pet & {length: 3}
```

```sh run exit=3
pravo -C app apply change.plan
```

```text out
Error: saved plan is stale; run "pravo plan" again:
  - the configuration changed since the plan was made (extra.cue changed)
```

Exit code 3 means that the plan is stale. Plan again and apply the new file.

```sh run
pravo -C app plan -out change.plan --reason "build 43" > /dev/null
pravo -C app apply change.plan
```

```text out
extra: Creating...
extra: Creation complete after 0s [id=<id>]

Apply complete! Resources: 1 added, 0 changed, 0 destroyed. [txn <id>]
```

The apply judged the file under the locks, and the signed start of its transaction lists the policy versions that judged it. A plain `pravo apply` judges the plan it builds. [Write and roll out policies](policies.md) covers the policy.

A plan file travels between jobs as an artifact. When the jobs share a state in a bucket, the plan job can store the plan in the state, and the apply job can name it by its id. With `--json`, the id is `stored.id` in the one document that the plan job prints. A plan that would change nothing is not stored and has no `stored` field. A plan that only changes an output, moves a record or imports an object is stored: `kinds` in the document, and in `stored`, says which.

```text
plan job       pravo plan --store --json --reason "$REV" > plan.json
               jq -r .stored.id plan.json
apply job      pravo apply "$PLAN_ID"
```

Both jobs need the same checkout, because the apply compares the files, and the same `-t` and `-T`. A stored plan expires after seven days, or after the `--ttl` of the plan job. A stored plan is also where a person comes in: the team lists it with `pravo plan list` or in the viewer, and where a policy asks for approvals, a member approves it with `pravo plan approve ID` from their own machine. The apply job runs once the approvals are there, and exit code 5 with `needs N approvals` before that means that it runs again later. [Store a plan and apply it later](store-a-plan-and-apply-it-later.md) follows a stored plan from the plan to the apply, and [Approve a plan](approve-a-plan.md) adds the approval.

## 5. Find drift on a schedule

`pravo drift` reads every resource from its provider, ignores refresh ages and exits 2 when something changed outside pravo. Delete the file behind pravo's back.

```sh run exit=2
rm app/note.txt
pravo -C app drift
```

```text out
Drift. 1 of 4 resources changed outside pravo:

  +  note  local_file  create    gone

Run pravo plan to see what puts them back, or pravo apply to do it.
```

With `-webhook <url>` the report is also posted as JSON, so a scheduler can hand drift to whoever triages it. With `--plan --store` the job also stores the plan that puts the drift right, and the webhook receives an event with its id: [Let drift propose the fix](let-drift-propose-the-fix.md).

`pravo drift` reads every record, and an estate of many records takes long to read. Two other jobs read fewer.

- `pravo drift --due --limit N` reads the records that are past their refresh age, the oldest first, at most `N` of them, and plans nothing. Each run costs what it reads. A job that runs it every few minutes reads the whole estate in turn, and a record that was never read goes first. It exits 2 when it finds drift.
- `pravo plan -refresh=expired` reads every record that is past its refresh age and plans the specification as well. Use it where a job must see both.

A read that finds drift leaves a mark on the record. The next plan, saved plan and apply act on it, whichever job found it, and it stays until an apply writes the resource.

## 6. Test without providers or credentials

A job that only asks whether a change to the specification still produces the expected plan needs no provider and no credentials. Record the responses once. Replay them in every run.

Record a plan from an empty state in a scratch copy of the root. The copy has no sealed state, so it leaves the policy out.

```sh run
mkdir record
cp app/*.cue record
rm record/policy.cue
pravo -C record init > /dev/null
PRAVO_RECORD=recordings pravo -C record plan | grep -E '^Plan'
ls record/recordings
```

```text out
Plan: 4 to add, 0 to change, 0 to destroy.
local
random
```

The `recordings` directory holds the provider's responses, one directory per provider. A response carries the attributes of the objects the provider returned, the sensitive ones included, and the result of an ephemeral resource. A recording is as sensitive as state, so handle it as you handle state. pravo creates its directories with mode 0700 and its files with mode 0600. It does not write the values of a request, so the credentials in a provider configuration and write-only attributes are not in it.

Version control keeps no file modes. Commit the recording with the specification only when no resource in it returns a secret. Otherwise keep it where the pipeline keeps state, and fetch it before the job. A fresh clone of the repository with an empty provider store replays the recordings.

```sh run
mkdir clone empty-home
cp record/*.cue clone
cp -r record/recordings clone
PRAVO_HOME=$PWD/empty-home PRAVO_REPLAY=recordings pravo -C clone init
PRAVO_HOME=$PWD/empty-home PRAVO_REPLAY=recordings pravo -C clone plan -detailed-exitcode | grep -E '^Plan'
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
Plan: 4 to add, 0 to change, 0 to destroy.
```

The clone has an empty provider store, and replay answers from the recordings. No provider binary was downloaded:

```sh run
test -z "$(ls -A empty-home)" && echo "the provider store is empty"
```

```text out
the provider store is empty
```

A change that alters what pravo asks the provider is a missing recording.

```sh run exit=1
sed 's/length: 3/length: 5/' clone/extra.cue > clone/extra.tmp
mv clone/extra.tmp clone/extra.cue
PRAVO_HOME=$PWD/empty-home PRAVO_REPLAY=recordings pravo -C clone plan
```

```text out
Error: extra: planning: PlanResourceChange random_pet: no recording for this request (replaying from recordings/random)
```

When the change is intended, record again and store the new recordings where the old ones are. When it is not, you caught it before a real provider saw it. Replay shows that pravo and the specification still agree on the requests. It does not show that a real provider behaves the same; `pravo drift` on a schedule covers that.

## 7. Refuse a replacement

Change `server` so that the provider has to replace it.

```cue file=app/main.cue title="app/main.cue" hl="12"
package ci

import (
	rnd "pravo.dev/providers/hashicorp/random"
	loc "pravo.dev/providers/hashicorp/local"
)

// Pinned, so that a pipeline cannot pick up a new major version unnoticed.
$random: rnd.#Provider & {$version: "~> 3.6"}
$local: loc.#Provider & {$version: "~> 2.5"}

server: $random.#Resource.random_pet & {length: 3}
port: $random.#Resource.random_integer & {min: 8000, max: 8999}

note: $local.#Resource.local_file & {
	filename: "note.txt"
	content:  "\(server.id)\n"
}
```

```sh run
pravo -C app plan -out replace.plan > plan.txt 2>&1
echo "exit=$?"
grep -E '^(Plan|Error|changes)' plan.txt
test -f app/replace.plan || echo "no plan file"
```

```text out
exit=5
Plan: 2 to add, 0 to change, 1 to destroy.
Error: the plan violates the policy no_destroy@1 (sha256:<digest>):
changes.0: server: replace is not allowed:
no plan file
```

The plan is printed first and judged afterwards. Exit code 5 means that a policy refused the run, and no plan file was written. `apply` judges the same way, under the locks, and applies nothing. With `--json`, standard output carries the plan document and then the error object, so a consumer takes the object whose `kind` is `error`.

## Exit codes

| Code | Meaning | Where it appears |
|---|---|---|
| 0 | Success. For `plan -detailed-exitcode`, no changes. | Every command. |
| 1 | An error: a missing recording, `apply --json` without `-auto-approve`, a provider or state error. | Step 6. |
| 2 | Changes pending (`plan -detailed-exitcode`) or drift found (`drift`). | Steps 2 and 5. |
| 3 | A saved plan is stale, or a node that an apply writes or reads moved after the plan was made. A stored plan that expired is refused with this code too. A job plans again and retries. | Step 4. |
| 4 | Rejected: a node is locked or reserved by another actor. A job retries later. | [Let an agent plan and apply](agents-and-mcp.md). |
| 5 | Refused: by a policy, by a CUE module that does not match its lock, by a role that does not allow the command, for the approvals a stored plan still needs, or for the lock of a node whose create may have reached the cloud. | Steps 4 and 7. |
| 6 | A command that loads the specification found that it does not load or evaluate. | Step 1. |
| 7 | The state failed verification: a record does not match its name. A job stops and reports it. | [Seal the state](seal-the-state.md). |

A job that runs `pravo state unlock --stale` before every apply still fails with exit 5 after a killed run: the lock of a node whose create may have reached the cloud is kept, and the message says how to go on. Do not clear it blindly in the job.

With `--json`, an error also prints `{"code":N,"kind":"error","message":"..."}` on standard output. The lookup page is [Exit codes](../reference/exit-codes.md).

## A job that reads a sealed state

When the state is [sealed](seal-the-state.md), a job that plans or applies opens it with an identity of its own. Make one with `pravo id new --ci --name deploy-bot --out deploy-bot.identity`, add its public line to `.pravo/access/readers.txt`, run `pravo protect rewrap`, and store the contents of the file as the secret `PRAVO_IDENTITY` of the job. pravo reads the variable once, removes it from its environment, and starts providers without it. A job that has no identity can run `pravo state list` and gets exit code 5 from any command that needs a value. The job checks out the repository, because a command that writes a sealed state reads the readers file from it.

Give each job the smallest [role](give-people-roles.md) its work needs, as the fifth word of its line: the plan job is a reader, `role:reader`, which plans and stores and cannot apply, and the apply job is a writer, `role:writer`. No job is an admin, because an admin changes who reads the state and applies without the approvals a policy asks for. A job that holds a reader's identity and tries to apply gets exit code 5, as a job without an identity does.

## Keep a trace of each job

A job that fails leaves a log, and a job that is slow leaves a number. `PRAVO_TRACES=on` keeps more: the trace of each command, every stage, resource, provider call and request to the state with its timing, in `.pravo/traces` of the checkout. Save that directory as an artifact of the job, and `pravo serve` on any checkout of the repository shows the run as a timeline, with the span that failed in red. A team that has a collector sets `OTEL_EXPORTER_OTLP_ENDPOINT` instead, and the `TRACEPARENT` that the CI system sets makes each command a child of the job's span. [Record what a run does](record-what-a-run-does.md) shows both.

## One pipeline

The commands of this page, in the jobs that run them:

```text
pull request   pravo init; pravo fmt --check; pravo validate
               PRAVO_REPLAY=recordings pravo plan --json > plan.json
plan job       pravo plan -out change.plan --reason "$REV"
               or, with a shared state: pravo plan --store --json --reason "$REV" | jq -r .stored.id
apply job      pravo apply change.plan
               or, once the approvals a policy asks for are there: pravo apply "$PLAN_ID"
schedule       pravo drift --due --limit 500
```

`validate`, `plan` and `apply` need the generated packages under `cue.mod/gen`. A job runs `pravo init` first, or the repository commits `cue.mod/gen`. A policy is a node of the root, so a change to it is a change that review sees, and the version it writes is signed by whoever applies it. The apply job is defined where the authors of the roots cannot change it unreviewed.

## What next

- [Write and roll out policies](policies.md) writes a policy and tests it.
- [Store a plan and apply it later](store-a-plan-and-apply-it-later.md) stores a plan in the state, where a team can list it and apply it by its id, and [Approve a plan](approve-a-plan.md) makes it wait for a colleague.
- [Give people roles](give-people-roles.md) gives the plan job and the apply job their identities.
- [Let an agent plan and apply](agents-and-mcp.md) adds reservations and the tool server.
- [Record what a run does](record-what-a-run-does.md) keeps the trace of a job, and [Find out why a run fails](debugging.md) reads the log of one that failed.
