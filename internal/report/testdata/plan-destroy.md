### pravo plan for dev: 0 to add, 0 to change, 3 to destroy

<sub>by `dana` · Widen web access (\#412) · at 4f2a91c0d3e5b6a798</sub>

> [!WARNING]
> **This plan destroys everything in the state.**

```diff
- logs.policy   aws_s3_bucket_policy  destroy
- logs.bucket   aws_s3_bucket         destroy
- legacy.queue  aws_sqs_queue         destroy
```

<!-- pravo-kinds: resources -->
