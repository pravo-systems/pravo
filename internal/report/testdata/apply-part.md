### pravo apply: 1 added, 1 changed

<sub>`prod.plan` · transaction `20261214T101251Z-0be5aa`</sub>

```diff
! aws_cloudfront_distribution.shop  aws_cloudfront_distribution  updated
+ aws_s3_bucket.assets              aws_s3_bucket                created
```

<table>
<tr><td><b>Deferred</b></td><td>1 change is left to the next plan</td></tr>
<tr><td><b>Left</b></td><td>3 changes of the plan, for another apply</td></tr>
</table>

Apply the rest:

```sh
pravo apply prod.plan
```
