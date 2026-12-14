### pravo apply: stopped after 2 of 5 changes

<sub>`plan-5fa3edf5` · transaction `20261214T101250Z-4cfa7f` · at 9c1d77e</sub>

> [!CAUTION]
> **The environment is partly applied.** 2 changes are applied and recorded, 1 failed and 2 did not start. The error is in the log of the run.

```diff
- aws_db_instance.orders            aws_db_instance              replace  failed
+ aws_s3_bucket.assets              aws_s3_bucket                create   applied
+ aws_cloudfront_distribution.shop  aws_cloudfront_distribution  update   applied
# aws_iam_role.legacy               aws_iam_role                 destroy  not started
# aws_lambda_function.checkout      aws_lambda_function          create   not started
```

Run `pravo apply plan-5fa3edf5` again to apply the rest.
