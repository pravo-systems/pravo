### pravo drift: 2 of 41 resources changed outside pravo

```diff
- db.replica  aws_db_instance     gone     a plan creates it again
! web.sg      aws_security_group  changed  ingress, tags; a plan changes it back
```

<table>
<tr><td><b>Read</b></td><td>41 resources</td></tr>
<tr><td><b>Pending</b></td><td>2 changes from the specification</td></tr>
</table>

<details><summary>1 record differs only in values the specification does not set</summary>

That is not drift: nothing needs to change.

```diff
# api.role  aws_iam_role  unique_id
```

</details>

### pravo plan that puts them back: 1 to add, 1 to change, 0 to destroy

<sub>`plan-5e6f7a8b` kept until 2026-12-15 09:40 UTC</sub>

```diff
! web.sg      aws_security_group  update  ingress, tags; drifted
+ db.replica  aws_db_instance     create  drifted
```

Apply exactly these actions:

```sh
pravo apply plan-5e6f7a8b
```

<!-- pravo-kinds: resources -->
