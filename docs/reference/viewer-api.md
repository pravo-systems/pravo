---
title: The API of the viewer
description: "The read-only JSON endpoints behind the viewer, for a script: the graph, one node, the stored plans, a plan over the graph, the discoveries, the policies, the studio, the recorded runs and the event stream."
order: 32
group: Viewer
normalize:
  - pattern: '(?m)^Downloading .*\n'
    replace: ''
  - pattern: '\[txn [0-9TZ]+-[0-9a-f]{6}\]'
    replace: '[txn <id>]'
  - pattern: '"port":[0-9]+'
    replace: '"port":<port>'
  - pattern: '[0-9a-f]{32}'
    replace: '<token>'
  - pattern: '127\.0\.0\.1:[0-9]+'
    replace: '127.0.0.1:<port>'
  - pattern: 'plan-[0-9a-f]{8}'
    replace: 'plan-<id>'
keywords: "api json curl endpoint script bearer token events sse"
---

The page of [`pravo serve`](serve.md) reads a set of endpoints, and a script can read the same ones. Every answer is JSON, every `/api/` request needs the token that the command prints, and nothing but the plan file that the studio takes changes anything on the server. The endpoints follow the version of pravo: a response carries `version`, and a layout change raises it. Every response has `Cache-Control: no-store`.

## Endpoints

| Path | Response |
|---|---|
| `GET /` and `/assets/...` | The page, with no data. |
| `GET /api/ping` | `{"ok":true,"version":1}`. |
| `GET /api/graph` | The nodes, edges, groups, outputs, the project, the plan and the warnings. No attribute values. |
| `GET /api/detail?addr=ADDR` | One node with its attributes, dependencies, the plan's change, history, lock and times. With `&plan=ID` the plan is that stored plan, and with `&plan=none` there is none. With `&at=RUN` (the `id` of a step of the time lapse) it is the node as that run left it: `attrs` are what it held then, worked out from what the later runs recorded that they altered, `as_of` says which run and whether that could be told (`known`, with `why` when not, `withheld` for attributes that are or may hold a secret, `gone` for a node that a run removed that the state does not record), and the plan's change, the lock and the times are left out. An unknown run answers 404. An entry of `history` has `in_lapse` when its run is a step of the time lapse. For an output the one attribute is `value`, which is withheld when the output is sensitive or its value contains a sensitive string, and `description` when the output has one. For a node with no record, the field `schema` lists the attributes of its type, with their types, kinds and descriptions and no values. An ephemeral resource has the `attrs` that the specification sets, withheld by the same rules as a record, and an attribute that is not known before a command runs has `unknown`. An environment variable has the `attrs` `name`, `default` and `value`: the value is that of the variable in the environment of the `pravo serve` process, or the default, and it is withheld when the name matches the rule of the name and always for `pravo.#SecretEnv`. A `pravo.#Secret` has `name`, `version` when the specification pins one, and a `value` that is always withheld. A `pravo.#SecretVersion` has `name` and `version`, the number of the version that the state holds. |
| `GET /api/source?addr=ADDR` | The lines that write the node, and everything that shapes it. `&plan=ID` marks the lines that stored plan changes. |
| `GET /api/plans` | The plans stored in the state, newest first, as a list of stored plans. The free text of a plan is not in it. |
| `GET /api/plan?id=ID` | A stored plan laid over the graph: the plan, the action of each node that it ran, and the `reason`, `command` and `git_revision` that the author wrote with it. In a sealed state `plan.signatures` has `items` (`status` of `verified`, `key_not_in_file` or `invalid`, with `signer` or `claimed`, and `at`) and a `note` when they could not be checked; no item and no note is a plan with none. `plan.approvals` is there when someone approved the plan or a policy in force asks for approvals: `items` (the same, with the `role` of a verified signer, and `hardware` and `touched` for a security key), `needs` (what the policies ask, each need on its own, as `pravo apply` counts it: `min`, `role`, `self`, `hardware`, `by`, `have` and `met`) and a `note` when they could not be checked. |
| `GET /api/search?q=TEXT` | The nodes and groups that match. |
| `GET /api/fields?q=PATH=VALUE` | The addresses of the nodes whose recorded values match, as `{"version":1,"addrs":[...],"indexed":N,"withheld":M}`. `PATH` is dotted (`settings.region`, `rule.0.cidr`), a name alone is a field of that name at any depth, and `*` stands for any run in the path or the value; with no `=VALUE` it matches the nodes that hold the field. Only what `/api/detail` sends is searched, so a withheld value never matches. `indexed` is the number of nodes searched, `withheld` the number whose values are withheld whole. The index is built on the first search and kept for the revision. |
| `GET /api/access` | How the state is protected, the readers of the store and of the readers file, the verdict between them, who the viewer is, and the suggested commands. See [The State section](viewer-sections.md#the-state-section). |
| `GET /api/discovery` | The discoveries of the specification and what their last runs found, set against the state: for each its scope, its freshness, its last run, the counts by status, the objects that are not managed (at most 2000), its `$ack` entries and the commands. See [The Discovery section](viewer-sections.md#the-discovery-section). |
| `GET /api/adopt?discovery=NAME&key=KEY` | The resource that adopts one object of the last run of a discovery, as CUE, and the commands to copy. `KEY` is the `key` of the object in `/api/discovery`. 404 for an object that is not in the run or is managed, 400 for a name or key that is too long. `type` and `provider` say what [the drawing board](serve.md#the-drawing-board) draws it as, with no `provider` when the board cannot draw it. The server asks no provider. |
| `GET /api/policies` | The policies of the state and of the specification: for each its status, the file and line that write it, and its versions newest first with the text, the digest, the reference, the time, the signature and signer (when a readers file is there), and the transactions that the version judged (at most 8 each). `in_force` and `pending` count the policies. |
| `GET /api/secrets` | The secrets of the state set against the specification: `sealed`, `checked` (the signatures were judged against a readers file), for each secret its `name`, `status` (`set` or `removed`), `version`, `versions`, `at`, `by`, `trust` and `used_by` (the nodes that read it, up to 40, each with its `pin` and whether it reads the `number` only), the `issues` with their `items` and commands, `problems` (their number, the one on the tab), `all_clear`, `note` and `unresolved`. No value, no note and no key: the versions are judged from their clear part and their transactions. See [The Secrets section](viewer-sections.md#the-secrets-section). |
| `GET /api/environments` | For a specification that declares `$environments`: `selected` (the environment the page reads), `flow` as text, `release` (the `fingerprint` of the directory and the names of its `tags`), `environments` (each with `name`, `after`, `default`, `depth`, `state`, `sealed`, `runs` with `fingerprint`, `git_revision`, `at`, `by` and `verified`, `release` of `runs`, `promoted`, `waived` or `ready`, `promoted` with `kind`, `by`, `at` and `note`, `other_tags`, `problem` and `command`), `next` and `waiting` (the number on the button of the bar). The states are read without a key, as `pravo environments` reads them. Empty for a specification without environments. See [The Environments section](viewer-sections.md#the-environments-section). |
| `POST /api/environment?name=NAME` | Makes the page read another environment of `$environments`, from the next request on: the server loads the specification with `--env NAME` and opens the state of that environment. The answer is `{"ok":true,"environment":NAME,"revision":R}`, and the event stream says `env`. 400 for a name that the specification does not declare, 405 for a `GET`. Writes nothing. |
| `GET /api/studio` | What the studio starts from: the plans it can try (stored plans and plan files, each with its `ref`), the state as something a rule can be tried on (`state`, with the count of its resources and the `ref` `state`), the policies of the specification and of the state, the schema of the plan document as CUE and the examples, each as a policy to start from. `spec_ok` is false when the specification does not load, and then no rule can be tried. |
| `GET /api/studio/try?rule=TEXT&ref=PLAN...` | The verdict of every policy of a text, in the form of a specification, on each plan named by `ref` (a stored plan id, `file:PATH` of a file that `/api/studio` listed, or `state` for the state taken as one plan that updates every resource), at most 100: `holds`, `refused` with its issues (each with the policy and the line of the text), `not-judged`, `sealed`, `unreadable` or `invalid`. `policies` lists the policies that the text declares, and `check` says why the text cannot be stored as it is: its `stage` is `parse`, `imports`, `policies`, `compile`, `empty` or `shape`. 400 for a text over 32 KiB. Writes nothing. |
| `POST /api/studio/plan?name=NAME` | The body is a plan file, sent as `application/octet-stream`, up to 64 MiB. The answer is its entry for the list of plans, with a `ref` that starts with `upload:` and the kind `upload`. The file is held in memory with the last eight, is listed by `GET /api/studio` and is judged by `GET /api/studio/try` like any plan file. A body that is not a plan file gets 400. |
| `GET /api/studio/doc?ref=PLAN&i=N` | The document of a plan as a rule sees it, or the change `N` of it, masked. |
| `GET /api/templates` | The templates of the specification: for each its `name`, `title`, `description` and `definition`, where it is written (`source`), its `inputs` (each with `name`, `label`, `kind`, `type`, `doc`, `required`, `default` and `options`, and `long`, `secret`, `choices` or `entity` when the entry of `$template.inputs` says so), the `problems` of the entries that name no input or are not valid, how many `resources` an instance holds, its `instances` (each with `address`, `source`, `resources`, `recorded` and the `values` that it sets, as CUE), the structs that hold them (`targets`) and the `file` where most of them are written. `spec_ok` is false when the specification does not load. See [The Templates section](viewer-sections.md#the-templates-section). |
| `GET /api/templates/try?template=NAME&name=LABEL&at=PATH&v.INPUT=CUE...&s.INPUT=NAME&sk.INPUT=env` | The CUE of a new instance, and what the specification and the policies say to it. `state` is `incomplete` (a required input has no value), `invalid` (CUE refuses a value, or the text is not CUE), `exists` (the address is taken) or `valid`; `problems` name the `field` of each. A valid answer has the `creates` that the snippet would add and `policy`, the verdict of each policy in force on an approximate plan in which every new resource is a create and only the values the specification sets are known. The specification is loaded with the snippet laid over it in memory, and nothing is written. 400 for a name or a path that is not one, or an input the template does not have, 404 for a template that is not there. `s.INPUT` names the secret that a secret input reads (`sk.INPUT=env` for an environment variable, otherwise a secret of the sealed state); the answer lists these in `secrets`, each with the `decl` that the snippet adds, whether it `exists` in the state and the `command` that sets it. A value is never sent for a secret. A choice that is not one of the recorded values is a problem of its field. |
| `GET /api/templates/choices?template=NAME&input=INPUT` | The values that an input offers through `$template.inputs`, read from the node it names: `source`, `node`, `state` (`ok`, `empty`, `unread` when the node has no record, `withheld` or `missing`), a `note` that says why when it is not `ok`, `read_at`, and the `items`, each with a `value` and, for a map, a `label`. Values that the Inventory withholds are counted in `omitted` and not sent. 404 for an input that offers no choices. |
| `GET /api/templates/entities?template=NAME&input=INPUT&q=TEXT` | The managed resources of the type that the input refers to, at most 60: `addr`, `expr` (the expression that reads the attribute), `recorded`, `namespace`, `provider`, and `value` and `value_state` as for `refs`. A `note` says why the list is empty. 404 for an input that does not refer to a resource. |
| `GET /api/templates/refs?kind=KIND&q=TEXT` | The attributes of the resources that the specification declares and that have the `kind` (`string`, `number`, `int` or `bool`), at most 40, each as the expression that reads it (`expr`), its `addr`, `attr` and resource `type`, and `value` and `value_state` for what the state holds now. `value_state` is `known` (`value` is the recorded value, as the Inventory shows it), `unapplied` (the resource has no record), `withheld` (the Inventory does not show it), `null` or `structured`. A sensitive or write-only attribute is not offered, and a value that the Inventory withholds is not sent. |
| `GET /api/timelapse` | The runs that wrote resources, oldest first, at most the newest 400 (`older` counts those left out): for each its `id`, `kind`, `status`, `time`, `user`, `actor`, the `command` with its values masked, the `reason`, the `git_revision`, the `signature` and `signer` where a readers file is checked, and its `changes`, each an `addr`, the `namespace` of the node and an `action`: `add`, `change`, `replace`, `remove` or `move`. A plan, a secret and the environment record are not in it. `more` counts the changes of a run that were left out for room. See [The Time lapse section](viewer-sections.md#the-time-lapse-section). |
| `GET /api/traces` | The runs that pravo recorded in `.pravo/traces` or `$PRAVO_TRACE_DIR`, newest first, at most 200: for each its `id` (the trace id, a hyphen and the id of its first root span), the command, when it started, how long it took, the exit code, `status` (`ok` for exit code 0, `error` for any other, and `unfinished` for a run that recorded no exit code), the counts of spans, failed spans and resources, the transaction it wrote and the actor and reason. `unreadable` counts the files that are not a run of this version. |
| `GET /api/trace?id=ID` | The spans of one run: for each its id and parent, its name, its `kind` (`command`, `engine`, `resource`, `provider`, `mcp` or `other`), its status and message, when it started and how long it took in microseconds from the start of the run, its attributes and its events. At most 30,000 spans, and `omitted` counts the rest. 400 for an id that is not of that form, 404 for a run that is not there, 422 for a file that is not a run. The id names a file and is never a path. |
| `GET /api/board` | What [the drawing board](serve.md#the-drawing-board) works with: `edit` (the viewer was started with `--edit`), `apply` (with `--apply`), `actor`, the `package` of the specification, the `file` that a save would write, the `providers` whose schemas are cached (each with its `label`, `source`, `version`, number of `types`, and a `hint` that tells providers of one source apart: the region, location, zone, project or profile the specification sets, never a sensitive value), the number of `templates`, `ask`, the model of the Ask panel with `--chat`, `start`, set with `--edit` while the state holds no record, and a `problem` when nothing can be drawn. |
| `GET /api/board/types?q=TEXT&group=GROUP&offset=N&limit=N` | What answers a few words, best first, a page at a time: `limit` hits (24 by default, at most 100) from `offset`, with `matched`, how many there are, and `total`, how many things the board can draw. An empty `q` matches everything, the types drawn most first. `group` (`resource`, `data`, `ephemeral`, `variable`, `secret`, `output` or `template`) narrows the hits to its kinds, and `groups` gives each group that holds anything with its `matched` and `total`. For each hit its `kind`, `type`, `title`, `provider` and a `blurb` from its description. `kind` is `resource`, `data` or `ephemeral` for a type of a provider schema, `template` for a template, and `output`, `env`, `secret_env`, `secret`, `secret_version` or `remote_outputs` for a value of `pravo.dev/pravo`, which has its definition in `def` (`pravo.#Env`) and no provider. A type is listed once per kind; when several providers of one source can draw it, `providers` names them all, `provider` first. The word `data`, `datasource` or `lookup` among two or more words asks for the group of data sources when no `group` is given, and `ephemeral` for ephemeral resources. |
| `GET /api/board/type?kind=KIND&type=TYPE&provider=LABEL`, `GET /api/board/type?template=NAME` | The form of a type: its `fields` from the provider schema, each with `name`, `kind` (`text`, `number`, `bool`, `list` or `expr`), `type`, `doc`, `required`, `sensitive`, `write_only`, a `placeholder`, and, for a field that refers to another resource, `wire` with the types it can be wired to, likeliest first. `kind` is `resource` when it is left out. A value of `pravo.dev/pravo` takes `kind` alone: its form has its `def` and the attributes another node `reads` of it, such as `value`. For a template, its inputs. |
| `GET /api/board/edit?addr=ADDR` | A node of the specification as the pen can change it: its `kind` (as in `/api/board/types`), `type`, `provider`, the `file` and `line` it is written at, the `base`, a digest of that file that a change names, its `values` as written (`text`, `wire` or `expr`), the fields it `withheld` because they hold a sensitive literal, the fields it `kept` that the form does not show, such as `$import`, and its `form`. `reason` says why the pen cannot change it, when it cannot. |
| `POST /api/board/check` | The body is a drawing as `application/json`, up to 256 KiB and 64 things: `{"file","items":[{"label","kind","type","provider","template","values":{FIELD:{"text"\|"expr"\|"wire":{"to","read"}\|"wires":[...]}},"adopt":{"discovery","key"}}],"edits":[{"addr","base","set":{FIELD:VALUE},"unset":[FIELD],"remove"}],"fold":{"name","title","label","addrs","ask"},"seen":{FILE:BASE}}`. `kind` is as in `/api/board/types`, and a resource when it is left out; a value of `pravo.dev/pravo` has no `type` or `provider`, and the file imports that package. `adopt` names an object of `/api/discovery` for a resource to name in `$import`; an edit changes or deletes a node of the specification where it is written, made against the `base` of its file, and a deletion takes out an import that only that node used; a fold makes a template of resources of the specification, and `ask` names the fields, as `ADDR.FIELD`, that it asks for. The answer is the CUE of the new file (`code`, with `lines` for each thing), the `files` that the edits and the fold change (each with its `file`, `base`, `new`, `text` and `diff`), the `fold` (its definition `def`, `label`, `file`, `inputs`, the `moves` of the records and the `fields` it can ask for), its `state` (`empty`, `incomplete`, `invalid`, `valid` or `exists`), the `problems`, each with its `item` and `field`, the resources it `creates`, what each thing `reads` and what the policies say (`policy`). A value that the page withholds is masked in `code` and `files`. Nothing is written. |
| `POST /api/board/save` | With `--edit` (403 otherwise): the drawing written, as `file`, `bytes`, the files it `changed` and the commands that plan and apply it. The new file is created and never written over; a changed file is written only when its digest is the `base` of its edits, and, for a drawing with a fold or a `seen`, the one that the page was shown. 409 for a drawing that does not check, a file that exists, or a file that changed since. |
| `POST /api/board/plan` | With `--edit` (403 otherwise): the plan of the specification with the drawing laid over it, as lines of JSON: `{"step":{"addr","kind","phase"}}` while it runs, then `{"done":{"changes":[{"addr","action","from"}],"add","change","destroy","move","refused","ticket","held"}}` or `{"error":"..."}`. `from` is the address a record moves from. With `--apply`, a plan of the files with nothing drawn is kept to apply: `ticket` names it, or `held` says why it cannot be applied from the page. One run of the board runs at a time (409). |
| `POST /api/board/apply` | With `--apply` (403 otherwise): `{"ticket"}` applies the plan that the ticket names, once and within 15 minutes, as lines of JSON: `{"step":{"addr","kind","phase"}}` while it runs, then `{"done":{"added","changed","destroyed","moved","txn","deferred"}}` or `{"error":"..."}`. An apply that started runs to its end when the page goes away. |
| `POST /api/board/start` | With `--edit` (403 otherwise), while the state holds no record (409 otherwise): `{"place"}`, the path of a Terraform state on this machine or an `s3://` address, or `{"state"}`, its text, up to 64 MB. It runs what `pravo shadow` runs, as lines of JSON: a step, then `{"done":{"file","from","resources","modules","lines","verified","wants","left_out","secrets","guarded","notes"}}` or `{"error":"..."}`. No value of the state is in the answer. |
| `GET /api/chat/config` | `{"enabled":false}`, or with `pravo serve --chat` the provider, the model, the host that questions go to and the names of the tools. Never a key. |
| `POST /api/chat` | Only with `--chat` (404 otherwise). The body is `{"messages":[{"role":"user"\|"assistant","text":...}],"context":{"addr","plan","view"},"board":{"draft","pending"}}` as `application/json`, up to 64 KiB, 40 turns and 4000 characters a turn, ending with a question. `board` is sent when the viewer has [the drawing board](serve.md#the-drawing-board), open or not, with the drawing as `/api/board/check` takes it and, in `pending`, the `items` and `edits` of a proposal that waits (up to 256 KiB more): the model then also reads the types and forms of the board and can draw, and the stream has a `proposal` before the answer, with the `items`, the `edits` and their `check`. The answer is a stream of server-sent events: `read` for each tool as it runs, then `text` with the answer and `done` with `sent` (each read, its arguments and the text that was sent to the provider), or `error`. At most four questions at once. The server keeps no conversation and writes nothing. See [the assistant](serve.md#the-assistant). |
| `GET /api/events` | A stream of server-sent events. Each event `change` carries the revision and what changed: `state`, `spec`, `plan`, `locks`, `plans`, `access`, `discovery`, `traces` or `env`. `plan` is the plan file of `--plan`, `plans` are the plans stored in the state, `access` is the readers file, `discovery` is the runs of the discoveries, `traces` is the directory of the recorded runs, and `env` is a switch of the page to another environment. A run that lands changes no node, so its event carries the revision that the page holds. |

Notes are in the same responses: a node of `/api/graph` has `note` (the summary), a group `about`, and `project` has `readme`, `glossary` and `tours`. `/api/detail` has `about` (`summary`, `text`, `owner`, `runbook`, `warn`) and `why`, a list of sentences, and an entry of `history` has `chapter`. A plan of `/api/graph` has `notes`, the `warn` of each node it changes by `addr`. An approval has `comment`. A policy of `/api/policies` has `why`, `fix` and `docs`, and a step of `/api/timelapse` has `chapter`. A note is text that an author wrote; none is computed from a value of the state.

`ADDR` is URL-encoded. An address that is not known gets 404 and `{"error":"..."}`. An `id` or `plan` that is not `plan-` and six or more hexadecimal digits gets 400, and an id that no stored plan has gets 404. The server looks an id up among the plans that it lists. It is never a path, and the beginning of an id is not taken for it. The JSON of the graph names a group `namespace` in its fields, so a reader written for an earlier layout reads it as before.

## Examples

Work in an empty directory named `demo`.

```cue file=main.cue
package demo

import (
	rnd "pravo.dev/providers/hashicorp/random"
	loc "pravo.dev/providers/hashicorp/local"
)

$random: rnd.#Provider
$local:  loc.#Provider

pet: $random.#Resource.random_pet & {length: 2}

config: $local.#Resource.local_file & {
	filename: "server.env"
	content:  "NAME=\(pet.id)\n"
}
```

```sh run
pravo init > /dev/null
pravo apply --auto-approve | grep '^Apply complete'
```

```text out
Apply complete! Resources: 2 added, 0 changed, 0 destroyed. [txn <id>]
```

### Read the interface from a script

A script starts the viewer with `--json`, reads the address from the first line and stops the viewer with a signal. Every request to `/api/` needs the token. The first request here has none, the second has the token as a bearer token, and the third names a host that the server does not own.

```sh run
rm -f serve.json
pravo serve --no-open --json > serve.json &
pid=$!
until [ -s serve.json ]; do sleep 0.1; done
url=$(sed 's/.*"url":"\([^"]*\)".*/\1/' serve.json)
base=${url%%/\?*}
token=${url##*token=}
curl -s -o /dev/null -w "no token: %{http_code}\n" "$base/api/ping"
curl -s -H "Authorization: Bearer $token" "$base/api/ping"; echo
curl -s -o /dev/null -w "other host: %{http_code}\n" -H "Host: example.com" -H "Authorization: Bearer $token" "$base/api/ping"
kill $pid
```

```text out
no token: 401
{"ok":true,"version":1}
other host: 421
```

### Read the stored plans

The viewer lists the plans that `pravo plan --store` wrote into the state. Change the specification, so that the plan replaces `pet` and `config`, and store it as `alice`.

```cue file=main.cue hl="11"
package demo

import (
	rnd "pravo.dev/providers/hashicorp/random"
	loc "pravo.dev/providers/hashicorp/local"
)

$random: rnd.#Provider
$local:  loc.#Provider

pet: $random.#Resource.random_pet & {length: 3}

config: $local.#Resource.local_file & {
	filename: "server.env"
	content:  "NAME=\(pet.id)\n"
}
```

```sh run
pravo plan --store --actor alice --reason "longer pet name" > /dev/null
```

`GET /api/plans` lists the plan. The page reads the same answer.

```sh run
rm -f serve.json
pravo serve --no-open --json > serve.json &
pid=$!
until [ -s serve.json ]; do sleep 0.1; done
url=$(sed 's/.*"url":"\([^"]*\)".*/\1/' serve.json)
base=${url%%/\?*}
token=${url##*token=}
curl -s -H "Authorization: Bearer $token" "$base/api/plans" | jq -c '.plans[0] | {id, status, open, author, summary, planned, touches, apply}'
kill $pid
```

```text out
{"id":"plan-<id>","status":"pending","open":true,"author":"alice","summary":{"add":2,"change":0,"destroy":2,"read":0},"planned":2,"touches":[{"addr":"config","action":"replace"},{"addr":"pet","action":"replace"}],"apply":"pravo apply plan-<id>"}
```

| Field of a stored plan | Meaning |
|---|---|
| `id`, `status`, `open` | The id, `pending`, `partial`, `partly-stale`, `stale`, `applied` or `expired`, and whether the plan can be applied, all of it or a part: `pending`, `partial` and `partly-stale`. |
| `author`, `created`, `expires` | Who made the plan, cut at 4 KiB, when, and when an unapplied plan is collected. The list holds no reason, command or revision. |
| `destroy` | `true` for a destroy plan. |
| `summary` | The counts `add`, `change`, `destroy` and `read`. A replacement counts as an add and a destroy. A move, and an import that has nothing else to change, are in `touches` and in no count: the page counts them from `touches`. |
| `planned`, `applied`, `applying` | The number of changes, how many were applied already, and whether an apply from the plan runs now. |
| `reasons`, `reasons_omitted` | Why a stale plan cannot be applied: twenty reasons at most, each cut at 300 characters. `reasons_omitted` counts the others. A partly stale plan has none. |
| `conflicts`, `conflicts_omitted`, `unapplied` | For a partly stale plan: the changes that cannot be applied now, each with its `addr` and its `reasons`, twenty at most, sorted by address. `conflicts_omitted` counts the others, and `unapplied` is the number of changes the plan has left, the conflicts included. |
| `apply_only`, `apply_only_omitted`, `apply_live` | For a partly stale plan: the addresses of the part that can be applied, sorted, up to 2000, with `apply_only_omitted` for the rest. The part is a closed selection for `pravo apply --only`. `apply_live` is the command that applies it, `apply` followed by `--only a,b,c`. It is absent when the part has no change, and when the command would be longer than 16 KiB. |
| `touches`, `truncated` | The resources the plan changes, each with its `addr`, its `action` (`no-op` is a change that only imports an object), `applied` when the plan has applied that change, and `conflict` when a partly stale plan cannot apply it, up to 2000. `truncated` counts the rest. |
| `overlaps` | The other plans that can be applied and have a change left on a resource that this plan has a change left on, in both directions: `id`, `count`, the first twenty addresses in `addrs`, and `truncated` for the rest. A change that a plan has applied does not count, and neither does a change that a partly stale plan cannot apply. |
| `apply` | The command that applies what is left of the plan, `pravo apply ID`, with `-t key=<value>` for each tag the plan was made with and `-T` when it was made with it. It carries the keys of the tags and never the values, so that a line pasted as it is fails in the shell until the values are put in place of `<value>`. It names no state. A partly stale plan is refused by it: `apply_live` is the command for that plan. |

`GET /api/plan?id=ID` lays a stored plan over the graph, as `--plan FILE` does for a plan file: the plan, the action of each node that it ran, and the `reason`, `command` and `git_revision` that the author wrote with it, which the list does not carry. `/api/detail` and `/api/source` take `plan=ID` for the same plan, and `plan=none` for no plan at all. An id that does not have the form of a plan id is 400. An id that no stored plan has is 404, and so is the beginning of an id: the server wants the whole id.

```sh run
rm -f serve.json
pravo serve --no-open --json > serve.json &
pid=$!
until [ -s serve.json ]; do sleep 0.1; done
url=$(sed 's/.*"url":"\([^"]*\)".*/\1/' serve.json)
base=${url%%/\?*}
token=${url##*token=}
id=$(curl -s -H "Authorization: Bearer $token" "$base/api/plans" | jq -r '.plans[0].id')
curl -s -H "Authorization: Bearer $token" "$base/api/plan?id=$id" | jq -c '{plan: (.plan | {id, status, planned, total}), reason, command, nodes}'
curl -s -H "Authorization: Bearer $token" "$base/api/detail?addr=pet&plan=$id" | jq -c '.change | {action}'
curl -s -H "Authorization: Bearer $token" "$base/api/detail?addr=pet&plan=none" | jq -c '.change'
curl -s -o /dev/null -w "malformed: %{http_code}\n" -H "Authorization: Bearer $token" "$base/api/plan?id=x"
curl -s -o /dev/null -w "absent: %{http_code}\n" -H "Authorization: Bearer $token" "$base/api/plan?id=plan-000000"
curl -s -o /dev/null -w "beginning of an id: %{http_code}\n" -H "Authorization: Bearer $token" "$base/api/plan?id=${id%??}"
kill $pid
```

```text out
{"plan":{"id":"plan-<id>","status":"pending","planned":2,"total":2},"reason":"longer pet name","command":"pravo plan --store --actor alice --reason longer pet name","nodes":[{"addr":"config","action":"replace"},{"addr":"pet","action":"replace"}]}
{"action":"replace"}
null
malformed: 400
absent: 404
beginning of an id: 404
```

The graph carries the plans as well. `Node.plans` lists the ids of the plans that can be applied and still have a change to apply on the node, newest first, and `Node.overlap` is set when two or more can apply that change. A plan that is stale, applied or expired is not on a node, and neither is a plan whose change on that node was applied already. A partly stale plan is on the node of a change that it cannot apply, and it does not count for `overlap`. The lists of `overlaps` and the nodes agree. In `/api/plan`, `plan.stale` is not set for a partly stale plan.

### Read a partly stale plan

A stored plan is partly stale when another command moved the record of some of its changes and the others can still be applied. The root `moved` has three files that do not depend on each other. Alice stores a plan that replaces them, and a plain apply replaces `a`.

```cue file=moved/main.cue
package moved

import loc "pravo.dev/providers/hashicorp/local"

$local: loc.#Provider

a: $local.#Resource.local_file & {filename: "a.txt", content: "a"}
b: $local.#Resource.local_file & {filename: "b.txt", content: "b"}
c: $local.#Resource.local_file & {filename: "c.txt", content: "c"}
```

```sh run
pravo -C moved init > /dev/null
pravo -C moved apply --auto-approve > /dev/null
pravo -C moved plan --store --replace a,b,c --actor alice > /dev/null
pravo -C moved apply --auto-approve --replace a > /dev/null
```

`GET /api/plans` gives the conflicts, the part that can be applied and the command for it. `GET /api/plan?id=ID` does not call the plan stale, and the node `a` still lists the plan.

```sh run
rm -f serve.json
pravo -C moved serve --no-open --json > serve.json &
pid=$!
until [ -s serve.json ]; do sleep 0.1; done
url=$(sed 's/.*"url":"\([^"]*\)".*/\1/' serve.json)
base=${url%%/\?*}
token=${url##*token=}
curl -s -H "Authorization: Bearer $token" "$base/api/plans" | jq -c '.plans[0] | {status, open, reasons, unapplied, conflicts, apply_only, apply_live, touches}'
id=$(curl -s -H "Authorization: Bearer $token" "$base/api/plans" | jq -r '.plans[0].id')
curl -s -H "Authorization: Bearer $token" "$base/api/plan?id=$id" | jq -c '.plan | {status, stale}'
curl -s -H "Authorization: Bearer $token" "$base/api/graph" | jq -c '.nodes[] | {addr, plans, overlap}'
kill $pid
```

```text out
{"status":"partly-stale","open":true,"reasons":null,"unapplied":3,"conflicts":[{"addr":"a","reasons":["a changed in state (revision 2, plan expected 1)"]}],"apply_only":["b","c"],"apply_live":"pravo apply plan-<id> --only b,c","touches":[{"addr":"a","action":"replace","conflict":true},{"addr":"b","action":"replace"},{"addr":"c","action":"replace"}]}
{"status":"partly-stale","stale":null}
{"addr":"a","plans":["plan-<id>"],"overlap":null}
{"addr":"b","plans":["plan-<id>"],"overlap":null}
{"addr":"c","plans":["plan-<id>"],"overlap":null}
```

### Start the viewer with a stored plan

`--plan` takes the id of a stored plan in place of a file. The viewer then lays that plan over the graph when it opens, and `/api/graph` carries it.

```sh run
rm -f serve.json
id=$(pravo plan list --json | jq -r '.plans[0].id')
pravo serve --no-open --json --plan "$id" > serve.json &
pid=$!
until [ -s serve.json ]; do sleep 0.1; done
url=$(sed 's/.*"url":"\([^"]*\)".*/\1/' serve.json)
base=${url%%/\?*}
token=${url##*token=}
curl -s -H "Authorization: Bearer $token" "$base/api/graph" | jq -c '.plan | {id, status, planned, total}'
curl -s -H "Authorization: Bearer $token" "$base/api/graph" | jq -c '.nodes[] | {addr, action, plans}'
kill $pid
```

```text out
{"id":"plan-<id>","status":"pending","planned":2,"total":2}
{"addr":"config","action":"replace","plans":["plan-<id>"]}
{"addr":"pet","action":"replace","plans":["plan-<id>"]}
```

### Read the recorded runs

With `PRAVO_TRACES=on`, a command that does some work records its spans in `.pravo/traces`, and `/api/traces` lists the runs. The example applies the change that the stored plan holds, recorded.

```sh run
PRAVO_TRACES=on pravo apply --auto-approve --reason "longer pet name" | grep '^Apply complete'
rm -f serve.json
pravo serve --no-open --json > serve.json &
pid=$!
until [ -s serve.json ]; do sleep 0.1; done
url=$(sed 's/.*"url":"\([^"]*\)".*/\1/' serve.json)
base=${url%%/\?*}
token=${url##*token=}
curl -s -H "Authorization: Bearer $token" "$base/api/traces" | jq -c '.traces[0] | {command, line, status, exit, resources, reason}'
id=$(curl -s -H "Authorization: Bearer $token" "$base/api/traces" | jq -r '.traces[0].id')
curl -s -H "Authorization: Bearer $token" "$base/api/trace?id=$id" | jq -c '[.spans[] | select(.kind == "resource") | .name] | unique'
kill $pid
```

```text out
Apply complete! Resources: 2 added, 0 changed, 2 destroyed. [txn <id>]
{"command":"pravo apply","line":"pravo apply --auto-approve --reason \"longer pet name\"","status":"ok","exit":0,"resources":2,"reason":"longer pet name"}
["resource config","resource pet"]
```
