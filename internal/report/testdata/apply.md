### pravo apply: 3 added, 1 changed, 2 destroyed

<sub>`plan-5fa3edf5` · transaction `20261214T101249Z-1ba181` · Ship the new checkout (\#412) · at 9c1d77e</sub>

```diff
- aws_iam_role.legacy               aws_iam_role                 destroyed
! aws_db_instance.orders            aws_db_instance              replaced
! aws_cloudfront_distribution.shop  aws_cloudfront_distribution  updated
+ aws_s3_bucket.assets              aws_s3_bucket                created
+ aws_lambda_function.checkout      aws_lambda_function          created
```

<table>
<tr><td><b>Outputs</b></td><td>3 outputs recorded, 1 changed: <code>db_endpoint</code></td></tr>
<tr><td><b>Policies</b></td><td><code>prod</code> changed</td></tr>
</table>
