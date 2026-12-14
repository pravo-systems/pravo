### pravo discover vms: 3 unmanaged

<sub>`aws_instance` via `aws` · scope `region=eu-north-1` · last run 2026-12-14 06:00 UTC by `ci`</sub>

```diff
! i-0a12f3c4d5e6f7a81  web-old
! i-0b98e7d6c5b4a3921  bastion
! i-0c44aa55bb66cc771
```

<table>
<tr><td><b>Found</b></td><td>4 objects: 3 unmanaged, 0 adopting, 0 acknowledged, 1 managed</td></tr>
</table>

Adopt an object into the specification:

```sh
pravo discover adopt vms i-0a12f3c4d5e6f7a81
pravo discover adopt vms i-0b98e7d6c5b4a3921
pravo discover adopt vms i-0c44aa55bb66cc771
```

### pravo discover buckets: nothing unmanaged

<sub>`aws_s3_bucket` via `aws` · last run 2026-12-14 06:00 UTC by `ci`</sub>

<table>
<tr><td><b>Found</b></td><td>7 objects: 0 unmanaged, 0 adopting, 1 acknowledged, 6 managed</td></tr>
</table>

### pravo discover queues: not run yet

<sub>`aws_sqs_queue` via `aws`</sub>

> [!WARNING]
> **Nothing is known yet.** Run it once:
>
> ```sh
> pravo discover queues
> ```
