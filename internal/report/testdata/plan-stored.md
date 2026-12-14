### Stored plan plan-0a1b2c3d: 4 to add, 2 to change, 2 to destroy

<sub>`plan-0a1b2c3d` pending · by `dana` · Widen web access (\#412) · at 4f2a91c0d3e5b6a798</sub>

> [!NOTE]
> **Promotion:** none yet. prod only takes what was promoted from dev, and nobody has promoted this release yet. An apply is refused until these run, skipping a step that is already done:
>
> ```sh
> pravo apply -t env=dev
> pravo promote prod
> ```

```diff
- legacy.queue             aws_sqs_queue                destroy
! api.task                 aws_ecs_task_definition      replace  forced by container_definitions; also cpu
! web.sg                   aws_security_group           update   ingress, tags
! api.service              aws_ecs_service              update   desired_count
+ logs.bucket              aws_s3_bucket                create
+ logs.policy              aws_s3_bucket_policy         create
+ alarms.queue_depth       aws_cloudwatch_metric_alarm  create
# cache.old → cache.redis  aws_elasticache_cluster      move
```

```mermaid
%%{init: {"flowchart": {"curve": "step", "nodeSpacing": 22, "rankSpacing": 48, "wrappingWidth": 640}}}%%
flowchart LR
  n1["~ web.sg"]:::update
  n2["+ logs.bucket"]:::create
  n3["+ logs.policy"]:::create
  n4["± api.task"]:::replace
  n5["~ api.service"]:::update
  n6["dns.api"]:::reached
  n7["alarms.api_5xx"]:::reached
  n2 --> n3
  n2 --> n4
  n1 --> n5
  n4 --> n5
  n5 --> n6
  n5 --> n7
  classDef create fill:#1a7f37,stroke:#1a7f37,color:#ffffff
  classDef update fill:#9a6700,stroke:#9a6700,color:#ffffff
  classDef replace fill:#bc4c00,stroke:#bc4c00,color:#ffffff
  classDef reached fill:none,stroke:#8c959f,stroke-dasharray:4 3
```

<sub>An arrow runs from a resource to one that reads it. A dashed resource does not change, and reads one that does.</sub>

<table>
<tr><td><b>Reach</b></td><td>9 resources: the 7 that change and 2 that depend on them</td></tr>
<tr><td><b>Outputs</b></td><td><code>api_url</code> <code>log_bucket</code></td></tr>
<tr><td><b>Policies</b></td><td><code>no-public-buckets</code> new</td></tr>
<tr><td><b>Signed</b></td><td>dana (verified)</td></tr>
<tr><td><b>Approved</b></td><td>marek (admin); needs 1 approval by an admin (policy prod-changes) and has 1</td></tr>
</table>

Apply exactly these actions:

```sh
pravo apply plan-0a1b2c3d -t env=prod
```

<!-- pravo-kinds: resources,outputs,moves,policies -->
