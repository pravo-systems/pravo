### pravo plan for prod: 192 to add, 24 to change, 24 to destroy

<sub>`plan-0a1b2c3d` kept until 2026-12-15 09:40 UTC · by `ci` · at 9c1d77e</sub>

```diff
- regions["eu-west-1"].service[1].task        aws_ecs_task_definition  destroy
- regions["ap-northeast-1"].service[2].task   aws_ecs_task_definition  destroy
- regions["us-west-2"].service[4].task        aws_ecs_task_definition  destroy
- regions["eu-west-1"].service[6].task        aws_ecs_task_definition  destroy
- regions["ap-northeast-1"].service[7].task   aws_ecs_task_definition  destroy
- regions["us-west-2"].service[9].task        aws_ecs_task_definition  destroy
- regions["eu-west-1"].service[11].task       aws_ecs_task_definition  destroy
- regions["ap-northeast-1"].service[12].task  aws_ecs_task_definition  destroy
- regions["us-west-2"].service[14].task       aws_ecs_task_definition  destroy
- regions["eu-west-1"].service[16].task       aws_ecs_task_definition  destroy
- regions["ap-northeast-1"].service[17].task  aws_ecs_task_definition  destroy
- regions["us-west-2"].service[19].task       aws_ecs_task_definition  destroy
- regions["eu-west-1"].service[21].task       aws_ecs_task_definition  destroy
- regions["ap-northeast-1"].service[22].task  aws_ecs_task_definition  destroy
- regions["us-west-2"].service[24].task       aws_ecs_task_definition  destroy
- regions["eu-west-1"].service[26].task       aws_ecs_task_definition  destroy
- regions["ap-northeast-1"].service[27].task  aws_ecs_task_definition  destroy
- regions["us-west-2"].service[29].task       aws_ecs_task_definition  destroy
- regions["eu-west-1"].service[31].task       aws_ecs_task_definition  destroy
- regions["ap-northeast-1"].service[32].task  aws_ecs_task_definition  destroy
- regions["us-west-2"].service[34].task       aws_ecs_task_definition  destroy
- regions["eu-west-1"].service[36].task       aws_ecs_task_definition  destroy
- regions["ap-northeast-1"].service[37].task  aws_ecs_task_definition  destroy
- regions["us-west-2"].service[39].task       aws_ecs_task_definition  destroy
! regions["us-west-2"].service[0].task        aws_ecs_task_definition  update   cpu
! regions["eu-west-1"].service[2].task        aws_ecs_task_definition  update   cpu
! regions["ap-northeast-1"].service[3].task   aws_ecs_task_definition  update   cpu
! regions["us-west-2"].service[5].task        aws_ecs_task_definition  update   cpu
! regions["eu-west-1"].service[7].task        aws_ecs_task_definition  update   cpu
! regions["ap-northeast-1"].service[8].task   aws_ecs_task_definition  update   cpu
! regions["us-west-2"].service[10].task       aws_ecs_task_definition  update   cpu
! regions["eu-west-1"].service[12].task       aws_ecs_task_definition  update   cpu
! regions["ap-northeast-1"].service[13].task  aws_ecs_task_definition  update   cpu
! regions["us-west-2"].service[15].task       aws_ecs_task_definition  update   cpu
! regions["eu-west-1"].service[17].task       aws_ecs_task_definition  update   cpu
! regions["ap-northeast-1"].service[18].task  aws_ecs_task_definition  update   cpu
! regions["us-west-2"].service[20].task       aws_ecs_task_definition  update   cpu
! regions["eu-west-1"].service[22].task       aws_ecs_task_definition  update   cpu
! regions["ap-northeast-1"].service[23].task  aws_ecs_task_definition  update   cpu
! regions["us-west-2"].service[25].task       aws_ecs_task_definition  update   cpu
```

<details><summary>200 more changes: 8 update, 192 create</summary>

```diff
! regions["eu-west-1"].service[27].task       aws_ecs_task_definition  update   cpu
! regions["ap-northeast-1"].service[28].task  aws_ecs_task_definition  update   cpu
! regions["us-west-2"].service[30].task       aws_ecs_task_definition  update   cpu
! regions["eu-west-1"].service[32].task       aws_ecs_task_definition  update   cpu
! regions["ap-northeast-1"].service[33].task  aws_ecs_task_definition  update   cpu
! regions["us-west-2"].service[35].task       aws_ecs_task_definition  update   cpu
! regions["eu-west-1"].service[37].task       aws_ecs_task_definition  update   cpu
! regions["ap-northeast-1"].service[38].task  aws_ecs_task_definition  update   cpu
+ regions["eu-north-1"].service[0].task       aws_ecs_task_definition  create
+ regions["eu-west-1"].service[0].task        aws_ecs_task_definition  create
+ regions["us-east-1"].service[0].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[0].task       aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[0].task   aws_ecs_task_definition  create
+ regions["eu-north-1"].service[1].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[1].task        aws_ecs_task_definition  create
+ regions["us-west-2"].service[1].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[1].task       aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[1].task   aws_ecs_task_definition  create
+ regions["eu-north-1"].service[2].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[2].task        aws_ecs_task_definition  create
+ regions["us-west-2"].service[2].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[2].task       aws_ecs_task_definition  create
+ regions["eu-north-1"].service[3].task       aws_ecs_task_definition  create
+ regions["eu-west-1"].service[3].task        aws_ecs_task_definition  create
+ regions["us-east-1"].service[3].task        aws_ecs_task_definition  create
+ regions["us-west-2"].service[3].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[3].task       aws_ecs_task_definition  create
+ regions["eu-north-1"].service[4].task       aws_ecs_task_definition  create
+ regions["eu-west-1"].service[4].task        aws_ecs_task_definition  create
+ regions["us-east-1"].service[4].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[4].task       aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[4].task   aws_ecs_task_definition  create
+ regions["eu-north-1"].service[5].task       aws_ecs_task_definition  create
+ regions["eu-west-1"].service[5].task        aws_ecs_task_definition  create
+ regions["us-east-1"].service[5].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[5].task       aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[5].task   aws_ecs_task_definition  create
+ regions["eu-north-1"].service[6].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[6].task        aws_ecs_task_definition  create
+ regions["us-west-2"].service[6].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[6].task       aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[6].task   aws_ecs_task_definition  create
+ regions["eu-north-1"].service[7].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[7].task        aws_ecs_task_definition  create
+ regions["us-west-2"].service[7].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[7].task       aws_ecs_task_definition  create
+ regions["eu-north-1"].service[8].task       aws_ecs_task_definition  create
+ regions["eu-west-1"].service[8].task        aws_ecs_task_definition  create
+ regions["us-east-1"].service[8].task        aws_ecs_task_definition  create
+ regions["us-west-2"].service[8].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[8].task       aws_ecs_task_definition  create
+ regions["eu-north-1"].service[9].task       aws_ecs_task_definition  create
+ regions["eu-west-1"].service[9].task        aws_ecs_task_definition  create
+ regions["us-east-1"].service[9].task        aws_ecs_task_definition  create
+ regions["ap-south-1"].service[9].task       aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[9].task   aws_ecs_task_definition  create
+ regions["eu-north-1"].service[10].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[10].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[10].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[10].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[10].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[11].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[11].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[11].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[11].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[11].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[12].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[12].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[12].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[12].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[13].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[13].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[13].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[13].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[13].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[14].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[14].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[14].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[14].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[14].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[15].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[15].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[15].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[15].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[15].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[16].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[16].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[16].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[16].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[16].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[17].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[17].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[17].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[17].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[18].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[18].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[18].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[18].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[18].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[19].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[19].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[19].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[19].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[19].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[20].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[20].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[20].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[20].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[20].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[21].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[21].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[21].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[21].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[21].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[22].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[22].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[22].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[22].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[23].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[23].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[23].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[23].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[23].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[24].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[24].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[24].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[24].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[24].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[25].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[25].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[25].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[25].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[25].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[26].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[26].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[26].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[26].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[26].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[27].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[27].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[27].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[27].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[28].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[28].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[28].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[28].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[28].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[29].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[29].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[29].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[29].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[29].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[30].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[30].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[30].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[30].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[30].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[31].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[31].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[31].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[31].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[31].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[32].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[32].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[32].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[32].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[33].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[33].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[33].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[33].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[33].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[34].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[34].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[34].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[34].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[34].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[35].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[35].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[35].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[35].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[35].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[36].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[36].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[36].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[36].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[36].task  aws_ecs_task_definition  create
+ regions["eu-north-1"].service[37].task      aws_ecs_task_definition  create
+ regions["us-east-1"].service[37].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[37].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[37].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[38].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[38].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[38].task       aws_ecs_task_definition  create
+ regions["us-west-2"].service[38].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[38].task      aws_ecs_task_definition  create
+ regions["eu-north-1"].service[39].task      aws_ecs_task_definition  create
+ regions["eu-west-1"].service[39].task       aws_ecs_task_definition  create
+ regions["us-east-1"].service[39].task       aws_ecs_task_definition  create
+ regions["ap-south-1"].service[39].task      aws_ecs_task_definition  create
+ regions["ap-northeast-1"].service[39].task  aws_ecs_task_definition  create
```

</details>

Apply exactly these actions:

```sh
pravo apply plan-0a1b2c3d -t env=prod
```

<!-- pravo-kinds: resources -->
