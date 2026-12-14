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
