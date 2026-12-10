# Knobs

Every distributed-systems mechanism is a knob. A knob changes **only** through its environment variable or Terraform variable, and every run records all of them in `results/<phase>/<run>/config.json`. A new knob is added here in the same PR that introduces it.

The baseline run (`p1-base`) sets every knob to its **Baseline** value; each later run flips one knob at a time.

## Naming convention

- **Env knobs** are read by the service named in "Read by". Locally they are set in `docker-compose.yml`; on AWS each one is set by the Terraform variable of the same name in lower case (`LEASE_MODE` → `var.lease_mode`), which Terraform passes into the task definition's environment.
- **Terraform-only knobs** change infrastructure (queues, services, task sizes) and have no env var.
- Unknown values are a startup error, never a silent default.

## Knobs table

| Knob | Kind | Terraform variable | Read by | Allowed values | Baseline | Fix |
|------|------|--------------------|---------|----------------|----------|-----|
| `UPLOAD_MODE` | env | `upload_mode` | api | `proxy-buffer`, `proxy-stream`, `presigned` | `proxy-buffer` | `proxy-stream`; `presigned` |
| `QUEUE_LAYOUT` | env | `queue_layout` | api, terraform (creates queues) | `single`, `by-size` | `single` | `by-size` |
| `SCHED_POLICY` | env | `sched_policy` | worker | `fcfs`, `small-first`, `weighted-3:1` | `fcfs` | `small-first`, `weighted-3:1` |
| `POOL_LAYOUT` | terraform | `pool_layout` (pool sizes: `worker_count_small`, `worker_count_large`) | terraform | `shared`, `split` | `shared` | `split` (small and large pools, same total budget) |
| `LEASE_MODE` | env | `lease_mode` | worker | `fixed-30s`, `fixed-12h`, `heartbeat` (60 s lease, renewed every 20 s) | `fixed-30s` | `fixed-12h`; `heartbeat` |
| `COMMIT_MODE` | env | `commit_mode` | worker (via `jobstore`) | `blind`, `fenced` | `blind` | `fenced` |
| `DLQ_MAX_RECEIVES` | terraform | `dlq_max_receives` | terraform | `0` (no DLQ), any integer ≥ 1 | `0` (no DLQ: poison retries forever) | `3`, then `5` once permanent errors are handled |
| `ERROR_CLASSIFY` | env | `error_classify` | worker | `off`, `gdal` | `off` (every convert failure retries) | `gdal` (permanent GDAL errors mark `FAILED` and delete the message) |
| `WORKER_CONCURRENCY` | env | `worker_concurrency` | worker | `fixed-<n>` (n ≥ 1), `one` (a single job per task), `mem-budget` (start a job only if its `est_mem_mb` and its predicted disk, from `disk_mb` in `config/estimates.json`, fit in what the task has left of `TASK_MEMORY_MB` / `TASK_DISK_MB`) | `fixed-4` | `mem-budget` |
| `SHUTDOWN_MODE` | env | `shutdown_mode` | worker | `ignore`, `drain` | `ignore` | `drain` (stop pulling, let jobs finish within `STOP_TIMEOUT_S`, release the rest, scale-in protection) |
| `GDAL_PROFILE` | env | `gdal_profile` | worker | `defaults`, `gt1`, `tuned` | `defaults` | `tuned` (fitted per format from profiling runs) |
| `SHP_LIMIT_MODE` | env | `shp_limit_mode` | worker, api | `none`, `split-2gb`, `reject` | `none` | `split-2gb` (parts under 2 GB); `reject` (at admission) |
| `ADMISSION` | env | `admission` | api | `off`, `validate`, `backlog` | `off` | `validate` (format limits, max size); `backlog` (`429` when predicted wait passes a target) |
| `SCALER` | env | `scaler` (settings, held constant across the scaler runs: `scaler_min`, `scaler_max`, `scaler_target`, `scaler_drain_s`) | autoscaler, terraform (`native`) | `fixed`, `cpu`, `memory`, `backlog-msgs`, `backlog-work`, `native`. Settings: `SCALER_MIN` (default 1), `SCALER_MAX` (default 4, per pool; Terraform refuses a max whose tasks, with the API and the autoscaler, pass `fargate_vcpu_cap`, 5 vCPU by default, from decision 003; p9-best keeps 4 × 1 vCPU, the baseline's budget), `SCALER_TARGET` (per-task target; default cpu 60 %, memory 70 %, backlog-msgs 4 messages, backlog-work 1, native 60 % CPU), `SCALER_DRAIN_S` (backlog-work, default 300) | `fixed` (no autoscaler deployed) | `backlog-work`; others for comparison (`native` = ECS target tracking). Run scaling with `SHUTDOWN_MODE=drain`: scale-in protection keeps ECS from stopping a task with a job running. Under `ignore`, scale-in may stop a busy task and its job is retried after its lease (correct, but the wasted work counts against the scaler) |
| `SCALER_COOLDOWN` | env | `scaler_cooldown` | autoscaler, terraform (`native`: out and in only) | `none`, `out=<s>,in=<s>,band=<fraction>` (no scale-out within `out` s of the last scale-out, no scale-in within `in` s of the last change, hold while the signal is within ±`band` of the target) | `none` (no cooldown, no hysteresis) | `out=60,in=180,band=<to be measured>` |
| `WORKER_IMAGE` | terraform | `worker_image` | terraform | `gdal-full` (ubuntu-full), `gdal-slim` (alpine-small) | `gdal-full` | `gdal-slim` |
| `TASK_SHAPE` | terraform | `worker_count`, `worker_cpu` (CPU units), `worker_memory` (MiB), `worker_ephemeral_gb` | terraform | n × (vCPU, memory, disk) at a fixed budget, e.g. `16x0.25-1`, `4x1-4`, `1x4-16`; each task's memory and disk reach the worker as `TASK_MEMORY_MB` / `TASK_DISK_MB` | `4x1-4` (4 × 1 vCPU, 4 GB, 20 GB default disk) | — (a variable, not a fix) |
| `INPUT_MODE` | env | `input_mode` | worker | `download`, `stream` (`/vsis3/` or GeoJSONSeq) | `download` | `stream` |
| `SPLIT_K`, `SPECULATE` | env | `split_k`, `speculate` | api, worker | `SPLIT_K`: integer ≥ 1; `SPECULATE`: `off`, `on` | `1`, `off` | k chunks; backup copies of slow chunks |

Queue and policy combinations: `SCHED_POLICY=fcfs` reads one queue, so it pairs with `QUEUE_LAYOUT=single` or with `POOL_LAYOUT=split` (each pool reads its own queue). `small-first` and `weighted-3:1` choose between `jobs-small` and `jobs-large`, so they need `QUEUE_LAYOUT=by-size` with `POOL_LAYOUT=shared`. Any other combination is refused by `terraform plan` and by the worker at startup.

## Not knobs

These are fixed settings, not experiment variables: `AWS_REGION`, `JOBS_TABLE`, `BUCKET`, queue URLs, `ESTIMATES_PATH`, `S3_PRESIGN_ENDPOINT` (local only: the S3 address in presigned URLs), the worker sizes and pool counts the API's admission checks against (`WORKER_COUNT`, `WORKER_COUNT_SMALL`, `WORKER_COUNT_LARGE`, `WORKER_MEMORY_MB`, `WORKER_DISK_GB`, set by Terraform from the task shape), `ADMISSION_TARGET_WAIT_S` (600, the plan's 10-minute target) and `ADMISSION_WORK_FACTOR` (1.8: whole job ÷ `est_work_s`, measured in Phase 4), `RUN_ID`, `WORKER_POOL` (set per pool by Terraform from `POOL_LAYOUT`), `TASK_MEMORY_MB` and `TASK_DISK_MB` (the task's size in MiB, set by Terraform from `TASK_SHAPE`; `WORKER_CONCURRENCY=mem-budget` budgets against them less a fixed reserve for the worker and image), `CHAOS_ENABLED`, `STOP_TIMEOUT_S` (Terraform's `stop_timeout_s`: the ECS `stopTimeout`, from SIGTERM to SIGKILL, `11`–`120` s; left unset under `SHUTDOWN_MODE=ignore`, so the baseline keeps ECS's 30 s, and `120` under `drain` unless set; a draining worker stops taking jobs 10 s before it), and the autoscaler's wiring: `SCALER_POOLS` (each pool's ECS service and queues, built by Terraform), `SCALER_INTERVAL_S` (10), `ECS_CLUSTER`, `ECS_MODE` (`aws`, or `log` locally: no ECS, only logs), `ECS_LOG_INITIAL`, `SCALING_CSV`. They are wiring, set by Compose or Terraform outputs. `CHAOS_ENABLED` is `0` or `1` and only arms the per-job flags already in the trace (`crash_at`, `pause_s`, `slow`). It is not a knob: a run does not flip it as the one change under test.
