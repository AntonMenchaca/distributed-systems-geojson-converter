# local-autoscaler-1

A local check of the autoscaler loop (step 7.2), not an experiment: Compose, LocalStack SQS and
S3, DynamoDB Local, one local worker. `ECS_MODE=log`, so the autoscaler only logged its
`UpdateService` calls and its fake ECS ran exactly the count it asked for; the one local worker
never changed. `scaling.csv` is the only data file: it was joined by `tools/collect.py
--scaling-out` from the two `scaling/<started>.csv` objects the autoscalers wrote to the local
bucket, for 14:45:00 to 14:48:30 UTC.

Setup (2026-12-05, git branch `feat/7.2-autoscaler`):

- A separate Compose project with no host ports, so it ran beside the main local stack.
- `api` up, worker stopped; two autoscalers at once (one per signal), each with
  `SCALER_COOLDOWN=out=30,in=60,band=0.1`, `SCALER_INTERVAL_S=10`, `SCALER_MIN=1`,
  `SCALER_MAX=12`, `SCALER_POOLS=worker:worker:jobs`:
  - `SCALER=backlog-work`, `SCALER_DRAIN_S=5` (target 1). 5 s, not the 300 s default, because
    the local datasets are tiny: 40 jobs predict only 37 s of work.
  - `SCALER=backlog-msgs` (target 4 messages per task).
- 14:45:50: 40 jobs submitted, run id `local-autoscaler-1` (24 × `dc` to gpkg, 16 × `polys-10k`
  to shp). All 40 SUCCEEDED.
- 14:46:57: worker started; it drained the queue in about a minute.

What `scaling.csv` shows:

| Time (UTC) | backlog-work | backlog-msgs |
|---|---|---|
| 14:45:57 / :58 | 37.3 s of work / (1 × 5 s) = 7.45 → **out 1 → 8** | 40 msgs / 1 = 40 → **out 1 → 10** |
| 14:46:07 – 14:46:57 | 0.93 per task → none (at 8) | 4 per task → none (at 10) |
| 14:47:07 / :08 | worker draining: **in 8 → 4** (70 s after the scale-out, past the 60 s in-cooldown) | **in 10 → 5** |
| 14:47:17 – 14:48:07 | backlog 0: **hold**, in cooldown | backlog 0: **hold**, in cooldown |
| 14:48:17 / 14:48:08 | **in 4 → 1** (min) | **in 5 → 1** (min) |

Not exercised here: the out cooldown and the hysteresis band (the load was one step, so
neither had a change to hold; both are unit tested), `cpu` and `memory` (LocalStack has no
Container Insights), a real `ecs:UpdateService`, and any timing of real Fargate task starts.

The reason `in cooldown: 60s since last change, need 60s` at 14:48:07 was 59.997 s rounded;
the reason text now keeps a tenth of a second. Since this run the S3 object name also gained
the host name (`scaling/<started>-<host>.csv`).
