### pravo plan for prod: 0 to add, 0 to change, 1 to destroy

<sub>by `ci` · at 9c1d77e</sub>

> [!CAUTION]
> **Refused by policy.** policy no\_destroy (version 3) refuses the plan: db.main is protected and would be destroyed

```diff
- db.main  aws_db_instance  destroy
```

```mermaid
%%{init: {"flowchart": {"curve": "step", "nodeSpacing": 22, "rankSpacing": 48, "wrappingWidth": 640}}}%%
flowchart LR
  n1["− db.main"]:::destroy
  n2["api.service"]:::reached
  n3["jobs.migrate"]:::reached
  n1 --> n2
  n1 --> n3
  classDef destroy fill:#cf222e,stroke:#cf222e,color:#ffffff
  classDef reached fill:none,stroke:#8c959f,stroke-dasharray:4 3
```

<sub>An arrow runs from a resource to one that reads it. A dashed resource does not change, and reads one that does.</sub>

<table>
<tr><td><b>Reach</b></td><td>3 resources: the one that changes and 2 that depend on it</td></tr>
</table>

<!-- pravo-kinds: resources -->
