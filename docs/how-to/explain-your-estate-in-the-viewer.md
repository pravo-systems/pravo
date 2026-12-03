---
title: Explain your estate in the viewer
description: "Write notes next to the code that the viewer shows: doc comments, $about, a README, a glossary, guided tours, policy explanations, plan warnings, approval comments and chapters of the history."
order: 5
group: Observe
minutes: 15
needs: A root that you view with pravo serve.
done_when: "The viewer shows a note on a resource and on a group, the README of the root on the front page, and a tour that walks a newcomer through the estate."
level: intermediate
capture: false
keywords: "viewer notes documentation comment about readme glossary tour onboarding runbook owner warning"
---

`pravo serve` shows what the specification says and what the state holds. It can also show what the people who wrote the specification want a reader to know. Every note on this page is text that an author wrote into the specification, a policy, a README or a command. The viewer never computes a note from a value of the state, so a note holds no secret that its author did not type. It draws a note as plain text with a small Markdown subset: paragraphs, bulleted and numbered lists, simple pipe tables, headings, quotes, code fences, **bold**, *italic*, inline code and links. It sends no markup. [Explore an estate in a browser](explore-your-estate.md) shows the rest of the viewer.

`capture: false` is set on this page because a viewer is a browser. Every field below is checked by `pravo validate` like any other part of the specification.

## 1. Write a doc comment

A comment that sits right above a declaration is the note of that declaration. It needs no new syntax.

```cue
// The public entry point of the shop.
//
// Traffic from the CDN lands here. Change the listener rules only with the platform team.
edge: $aws.#Resource.aws_lb & {
	name: "shop-edge"
}
```

The first sentence is the summary, which a card shows as its caption and the graph shows whole when you hover over the resource. Keep it short: a card has room for two lines, wrapped at a word and ended with an ellipsis when it is longer. A resource holds 24 characters on a line and a group 23, so a first sentence of 23 characters or fewer is one line, one of up to about 40 usually fits on two, and one of more than 46 is always cut; each mark on the card (a lock, a drift, the plan's counts) takes 3 or 4 characters from the first line, and a second line that is cut holds one character less for the ellipsis. `pravo validate` lists the notes whose first sentence is cut even on a card with no marks, as a hint and never as an error, so that you can shorten them. A first sentence of more than 240 characters is cut at a word before it is sent. The marks of Markdown in the summary (`**bold**`, `code`, a link) are left out of the caption. The inspector shows the whole note under About. A comment on a group, a definition or a template works the same way. The comments of a generated provider package describe its schema and are not notes.

On the graph a resource or a group with a note has the summary under its name, in place of the type or the count, which stay in the hover; when the summary is one line, the type or the count takes the second line. A card with a note is a little taller than one without. The caption shows and hides with the name when you zoom. When the picture is so small that a card cannot hold its own name, a group at the top level keeps a large title, with its summary after it as far as it fits, and a closed group says its name on its card.

A field that a guard declares can take the comment above the guard. When the body of an `if` or a `for` declares exactly one field, a comment above the guard is the note of that field, unless the field has a comment of its own:

```cue
// The roles AI sessions sign in with.
if $environment.access.aiRoles {
	access: {
		// ...
	}
}
```

A guard whose body declares several fields explains none of them. Write the comment on each field.

Write `[[api.services.billing]]` in a note to link to a resource or a group. A click goes there.

## 2. Add owner, runbook and warning with $about

`$about` is a meta field of a resource, a data source and a group. It is either one string, which is the note, or a struct.

```cue
edge: $aws.#Resource.aws_lb & {
	name: "shop-edge"
	$about: {
		summary: "The public entry point of the shop."
		owner:   "platform team"
		runbook: "https://example.com/runbooks/edge"
		warn:    "A replace of the listener drops traffic for about a minute."
	}
}
```

`owner` and `runbook` are shown under the note. `warn` is shown on the resource while a plan changes it, and the plan strip lists the warnings of every resource that the plan changes, so that they are read before the apply. This holds for a plan stored in the state and for a plan file that you opened with `pravo serve --plan plan.pravo`. On the resource the warning stands at the head of both the State tab and the Change tab, which is the tab that opens with a plan. A resource that no plan changes does not show its warning. When a doc comment and `$about` are both there, the comment is the text and the fields of `$about` add to it. A `summary` in `$about` is the caption and only the caption: the About panel shows the comment, and the summary is not repeated in it. A `$about` that is a string is the note itself, and it takes the place of the comment.

`$about` is a regular field of its struct. A `for` over a group sees it as a key, so do not put `$about` on a struct that something iterates: write a doc comment on the group instead (section 1), or skip the key in the loop with `if k !~ "^\\$"`. [Meta fields](../reference/spec-meta-fields.md#about) shows both.

A generated package that was made before this field existed does not know `$about`. Run `pravo init` again to regenerate it.

## 3. Put a README on the front page

When no resource or group is selected, the viewer shows the project. If the root holds a `README.md`, its text is shown there. The viewer reads a regular file in the root directory and follows no link out of it. It reads at most 64 KiB, and a note of more than 6000 bytes is cut at a line and says so.

The README is drawn with the same subset as every other note. A table is a row of cells between pipes, a row of dashes under it and a row for each line:

```md
| Group | Owner |
|-------|-------|
| net   | platform team |
```

HTML in a note is shown as text, and an image is not loaded: a link is a link only when it starts with `https://`.

## 4. Define terms and tours

`$glossary` and `$tours` are fields of the top level of the specification. They are not providers.

```cue
$glossary: {
	"promotion flow": "The order in which a release moves through the environments."
	edge:             "The public load balancer and its rules."
}

$tours: "first day": [
	{at: "network", title: "The network", say: "Everything lives in one VPC. [[network.vpc]] is the base."},
	{at: "api.services.billing", say: "Billing is an instance of #Service."},
	{view: "policies", say: "These are the rules every plan is judged by."},
]
```

A term of the glossary is underlined wherever a note says it. A hover shows its sentence. A tour is a list of steps. `at` names a resource or a group, `view` names a section, and `say` is the text. A step that names `at` and no `view` goes to the inventory and selects its target, also when the step before it showed another section. A step that names `view` goes to that section. A tour needs `say` in every step: a step without it is left out. The project panel lists the tours, and a click starts one. A strip under the header shows each step and moves the viewer to its place. Escape ends the tour.

The viewer keeps at most 200 terms, 12 tours and 40 steps in a tour.

## 5. Say why a policy exists

A policy takes `why`, `fix` and `docs` next to `description`.

```cue
no_public_buckets: pravo.#Policy & {
	description: "No bucket is public."
	why:         "A public bucket leaked customer exports in 2023."
	fix:         "Set acl to private and serve files through the CDN."
	docs:        "https://example.com/policies/buckets"
	rule: // ...
}
```

The Policies section shows the three lines above the rule. When a plan violates the policy, `pravo plan` and `pravo apply` print them as `Why:`, `Fix:` and `Docs:` lines after the violation. They come from the specification that is loaded, since the state keeps the text of the rule only: a policy that the specification does not declare prints none.

## 6. Read why a resource is here

The inspector of a resource has a section, Why it is here. It is written from what the viewer already knows: where the specification writes it and which template it is an instance of, who created it and when, with the reason of that run, the last run that changed it, its labels, and how many resources depend on it. A record that no specification declares says so. The section holds nothing that the author did not write or that a run did not record.

## 7. Link a run to its reason, and name chapters

The reason of a run is the text of `--reason`. The viewer draws a link in a reason as a link, and a pull request or an issue as `#412`. A reason that starts with a word in square brackets belongs to the chapter in them.

```sh
pravo apply --reason "[Region move] new VPC in eu-north-1 https://github.com/acme/infra/pull/412"
```

The history of a resource shows the chapter as a chip, and the time lapse shows it above the reason. Nothing else changes: the chapter is part of the text of the reason, so the state format is the same.

## 8. Comment on an approval

`pravo plan approve` takes `--comment`, at most 280 characters, which is signed with the approval.

```sh
pravo plan approve plan-3f9a1c --comment "Checked the listener replace with the platform team."
```

The viewer shows the comment next to the approval, and only when the signature verifies. An approval without a comment is signed as before, so approvals that exist keep verifying.

## See also

- [The viewer](../concepts/the-viewer.md)
- [Meta fields](../reference/spec-meta-fields.md#about)
- [The sections of the viewer](../reference/viewer-sections.md)
- [Writing policies](../reference/policies-writing.md)
