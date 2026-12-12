# distributed-systems-geojson-converter

A distributed service that converts GeoJSON to Shapefile, GeoPackage and FileGDB. A Go API records jobs in DynamoDB and enqueues them on SQS; Go workers run `ogr2ogr` (GDAL 3.13) per job and upload the output to S3. Every distributed-systems mechanism is a knob (see [`knobs.md`](knobs.md)).

## Where to find each graded component

| Graded component | Where it is |
|------------------|-------------|
| 1. Code | This repository. Start with this README; the commit, pull-request and issue history show how the work progressed. |
| 2. Project management | [`docs/project-management/project-management.pdf`](docs/project-management/project-management.pdf) |
| 3. Experiments report (PDF, 5 pages) | [`docs/report/experiments-report.pdf`](docs/report/experiments-report.pdf). The full lab record behind it is [`REPORT.md`](REPORT.md); every run is in [`results/`](results/). |
| 4. Community engagement | Posted on Piazza, in the project folder. |
| 5. Presentation slides (PDF) | [`docs/slides/slides.pdf`](docs/slides/slides.pdf) |

## Why we built it

This is a distributed-systems course project. The conversion itself is ordinary; the point is to measure what each distributed-systems mechanism buys. Leases, fencing, dead-letter queues, scheduling, admission control and scaling are each a knob with a deliberately naive baseline and one or more fixes. We run the whole system with every knob at its baseline (`p1-base`), change one knob at a time in phases `p2` to `p7`, and finish with the final configuration (`p9-best`). The before/after comparison of `p1-base` and `p9-best`, on the same seeded traces, is the headline result.

The findings are summarized in the 5-page [experiments report](docs/report/experiments-report.pdf). [`REPORT.md`](REPORT.md) is the full record behind it: predictions written before each run, the master table, and a comparison against each prediction.

## Status

Final. Everything below is merged on `main`, and every experiment has been run on AWS.

- API (Gin) with the three upload modes (`UPLOAD_MODE`), by-size routing and the scheduling policies (`QUEUE_LAYOUT`, `SCHED_POLICY`, `POOL_LAYOUT`), and admission control (`ADMISSION=off|validate|backlog`).
- Worker with heartbeat leases and fenced claims (`LEASE_MODE=heartbeat`), the fenced commit protocol (`COMMIT_MODE=fenced`), DLQs and permanent-error classification (`DLQ_MAX_RECEIVES`, `ERROR_CLASSIFY=gdal`), graceful shutdown with scale-in protection (`SHUTDOWN_MODE=drain`), memory-budget concurrency (`WORKER_CONCURRENCY=mem-budget`, `one`), profiling mode and chaos flags.
- The per-pool queued-work counter that backlog admission and the autoscaler read (`jobstore.QueuedWork`).
- The autoscaler (`SCALER` other than `fixed`, `SCALER_COOLDOWN`): `autoscaler/`, `terraform/autoscaler.tf`. Run it with `SHUTDOWN_MODE=drain`, so scale-in never stops a task with a job running. Its maximum is capped by `fargate_vcpu_cap` (from `docs/decisions/003-learner-lab-limits.md`).
- The run harness (`scripts/run.sh`, samplers, collection, verification, cost rows, analysis) and the Terraform stack.
- Runs for Phases 1 to 7 and `p9-best`, 55 in all, under `results/`, with `config/estimates.json` v1 fitted from the Phase 2 profiling runs.

Planned but never built: `GDAL_PROFILE=tuned`, `SHP_LIMIT_MODE` other than `none`, `INPUT_MODE=stream`, `SPLIT_K` above 1 and `SPECULATE`. Terraform rejects these values at plan. [`docs/project-management/project-management.pdf`](docs/project-management/project-management.pdf) says why each was cut.

## Architecture

```mermaid
flowchart LR
  client["Client / Locust replay"] -->|"POST /jobs, uploads"| api["API (Go, Gin)<br/>ECS Fargate behind an ALB"]
  api -->|"job record"| ddb[("DynamoDB<br/>job store")]
  api -->|"enqueue"| q{{"SQS<br/>jobs (single)<br/>or jobs-small + jobs-large (by-size)"}}
  q -.->|"after DLQ_MAX_RECEIVES"| dlq{{"SQS DLQs"}}
  q --> pool["Worker pool(s) on ECS Fargate<br/>Go worker + ogr2ogr, GDAL 3.13<br/>shared or split by size"]
  pool -->|"lease, fenced claim and commit"| ddb
  ds[("S3 datasets/")] -->|"input"| pool
  pool -->|"outputs/&lt;run&gt;/&lt;job_id&gt;/..."| out[("S3 outputs/")]
  scaler["Autoscaler<br/>ECS Fargate, 0.25 vCPU"] -.->|"reads queued-work counter"| ddb
  scaler -.->|"desired count"| pool
  api -.-> obs["Observability<br/>local: Prometheus + Grafana<br/>AWS: CloudWatch Logs, Container Insights"]
  pool -.-> obs
```

- The API validates a job, writes its record to DynamoDB through the `jobstore` package, and sends one message to SQS. With `QUEUE_LAYOUT=by-size` it routes by predicted work (from `config/estimates.json`) to `jobs-small` or `jobs-large`.
- Workers receive a message, claim the job in DynamoDB, download the input from S3, run `ogr2ogr`, upload one output object, and commit. Lease, claim and commit behaviour are set by `LEASE_MODE` and `COMMIT_MODE`.
- With `DLQ_MAX_RECEIVES` above 0, each queue gets a dead-letter queue; with `ERROR_CLASSIFY=gdal`, permanent GDAL errors mark the job `FAILED` instead of retrying.
- The queued-work counter is one item per queue in the jobs table (`job_id` = `queued_work#<queue>`, e.g. `queued_work#jobs-small`). The API adds a job's `est_work_s` before it sends the message; the job's terminal write (commit, or a permanent failure) takes it off in the same transaction. Read it with `jobstore.QueuedWork(ctx, queue)`; it counts running jobs as well as queued ones.
- With `SCALER` other than `fixed`, one autoscaler task sets each pool's desired count every 10 s from its signal (CPU, memory, queue depth, or the queued-work counter) and writes its decisions to `s3://<bucket>/scaling/`, which `tools/collect.py --scaling-out` joins into the run's `scaling.csv`. `SCALER=native` uses ECS target tracking instead and deploys no autoscaler.
- Locally, Prometheus scrapes the API's `/metrics` and Grafana shows it. On AWS, every service logs to CloudWatch (`/ecs/<service>`) and the cluster has Container Insights on, which `run.sh` reads into `resources.csv`.

## Repo layout

| Path | What | Owner |
|------|------|-------|
| `api/` | Go API (Gin): submit, status, uploads, routing | Ikwo |
| `worker/` | Go worker: claim, lease, run `ogr2ogr`, upload, commit | Samuel |
| `jobstore/` | Go package: every job-record write to DynamoDB | Samuel |
| `autoscaler/` | Go autoscaler (`SCALER`): reads a signal per pool, sets each ECS service's desired count | Anton |
| `tools/` | Python: datasets, traces, run harness, samplers, collection, verification, cost, analysis | all |
| `locust/` | Locust file for open-loop trace replay | all |
| `terraform/` | AWS stack (network, ALB, ECS, SQS, DynamoDB, S3, ECR, logs) | Anton |
| `scripts/` | `run.sh` (one experiment) and `chaos-kill.sh` (stop one worker task) | Anton |
| `traces/` | seeded trace CSVs used by runs | all |
| `datasets/` | the dataset catalog `datasets.csv` (with SHA-256s) and the local catalog | Ikwo |
| `results/` | one folder per run, `costs.csv`, figures | all |
| `config/` | `estimates.json`: per-format work, memory and disk models, fitted by `tools/fit.py` (step 2.3) | Samuel |
| `schemas/` | JSON schemas for the queue message and the job record | all |
| `docs/` | the experiments report (`docs/report/`), the slides (`docs/slides/`), the project-management write-up, the `p9-best` plan, `results-layout.md` and decision records (`docs/decisions/`) | all |
| `local/`, `observability/` | Compose init scripts; Prometheus and Grafana config | Anton |

## Contracts

Build against these files. Changing one needs a PR that updates the contract and its consumers together.

- [`api.yaml`](api.yaml): the HTTP API
- [`schemas/queue-message.json`](schemas/queue-message.json), [`schemas/job-record.json`](schemas/job-record.json)
- [`knobs.md`](knobs.md): every knob, its env or Terraform name, allowed values and baseline
- [`config/estimates.json`](config/estimates.json): per-format work, memory and disk models (v1 fitted from Phase 2 `profile.csv`)
- [`docs/results-layout.md`](docs/results-layout.md): where every run's results go, and what each run folder holds

## Knobs

Every mechanism we measure is a knob in [`knobs.md`](knobs.md): its environment variable, Terraform variable, allowed values, baseline and fix. Locally a knob is an environment variable read by `docker-compose.yml`; on AWS it is the Terraform variable of the same name in lower case (`LEASE_MODE` becomes `-var lease_mode=...`). Unknown values are a startup error, and every run records all knobs in its `config.json`.

## Getting started (local)

Needs Docker only. On a clean clone:

```sh
docker compose up --build        # API :8080, Prometheus :9090, Grafana :3000 (no login)
```

The first start downloads the DC footprints (3 MB zip) into a Docker volume and stages the local catalog (`datasets/local/datasets.csv`) in the emulated S3. LocalStack (S3 and SQS) and DynamoDB Local stand in for AWS.

Submit one job, replay the sample trace, and verify the outputs:

```sh
curl -XPOST localhost:8080/jobs -H 'Content-Type: application/json' \
  -d '{"input":{"dataset_id":"dc"},"output_format":"gpkg","run_id":"local-x"}'
python3 tools/replay.py --trace traces/sample.csv --run-id local-sample-1
docker compose run --rm tools python tools/verify.py --run-id local-sample-1 --out results/local-sample-1/verify.json
```

Change a knob through its environment variable, e.g. `LEASE_MODE=fixed-12h docker compose up --build`.

For a full local run with samplers, collection and verification, use the run harness (see [Running an experiment](#running-an-experiment)): `scripts/run.sh local local-smoke traces/sample.csv local`.

## Runs and outputs

Every job belongs to a run, its `run_id`. The run name is part of every output's S3 key and file name, so the API accepts only lowercase letters, digits and dashes, at most 63 characters. Name runs `<phase>-<change>-<owner>-s<seed>`:

- `<phase>`: the experiment group, `p1` to `p9`.
- `<change>`: `base` when every knob is at its baseline in [`knobs.md`](knobs.md); otherwise the one knob changed and its value, shortened, e.g. `lease-fixed12h`.
- `<owner>`: whose account ran it: `anton`, `ikwo` or `samuel` (the Terraform `prefix` without `gc-`).
- `<seed>`: the trace seed.

For example `p1-base-anton-s11` or `p3-lease-fixed12h-ikwo-s22`. Local Compose runs only need the character rule, e.g. `local-sample-1`.

Each successful job writes exactly one output object, named so the file alone says which run, dataset and job produced it:

```
outputs/<run>/<job_id>/<run>_<dataset>_<first 8 characters of job_id>.gpkg | .shp.zip | .gdb.zip
```

- With `COMMIT_MODE=fenced`, each attempt writes under its own folder, `outputs/<run>/<job_id>/attempt-<epoch>/<same file name>`, and `output_key` points at the committed attempt's object. A stale attempt deletes its own object when its commit is rejected, so only the committed one remains. `blind` keeps the shared key above.
- The layer inside is the dataset name (`dc`), with characters FileGDB does not allow replaced by `_`.
- GDAL opens `.shp.zip` and `.gdb.zip` without unzipping. Zipping is timed as `package_ms`, apart from `convert_ms`.
- The object's S3 metadata repeats `run-id`, `job-id`, `dataset-id` and `output-format`.
- Outputs are deleted with the stack. A run's lasting record is `results/<phase>/<run>/`, e.g. its `verify.json`.

## Deploying to AWS (your own Learner Lab account)

Each of us deploys the full stack in our own AWS Academy Learner Lab account and tears it down in the same sitting. The stack is stateless: every sitting starts from an empty account ([decision 004](docs/decisions/004-dataset-catalog.md)). Learner Lab limits that shaped the stack are in [decision 003](docs/decisions/003-learner-lab-limits.md).

You need Terraform, the AWS CLI, Docker (with buildx, for linux/amd64 images) and bash; Terraform runs the AWS CLI and Docker through `local-exec`.

1. **Credentials.** Start the lab and copy its credentials into an AWS CLI profile. Save them again every time you restart the lab: `run.sh` works out when the session ends from the credentials file's save time, so a stale file makes it refuse runs (or `--session-ends HH:MM` overrides it). `export AWS_PROFILE=<your Learner Lab profile>`, then `aws sts get-caller-identity`. The ARN must contain `assumed-role/voclabs/`. If it doesn't, stop: you're about to deploy into another account. Terraform checks this too (a precondition in `terraform/main.tf`), and `plan` fails for any other caller.
2. **Check the dataset host.** Staging downloads from Microsoft every sitting, so first check it responds: `curl -sI https://minedbuildings.z5.web.core.windows.net/legacy/usbuildings-v2/DistrictofColumbia.geojson.zip | head -1` should print `200`.
3. **Apply.** `cd terraform && terraform init && terraform apply -var prefix=gc-<anton|ikwo|samuel>` (add `-var-file=<run>.tfvars` for a run's knobs). On macOS, if apply fails with "The specified item already exists in the keychain", the two image builds ran `docker login` at the same time; rerun with `-parallelism=1`. This:
   - builds the API and worker images for linux/amd64 and pushes them to ECR (`terraform/images.tf`); a source hash triggers a rebuild;
   - creates the run bucket with the AWS CLI, not a Terraform `aws_s3_bucket`, because the lab's SCP denies `s3:GetBucketObjectLockConfiguration`, which that resource reads (`terraform/modules/s3/main.tf`);
   - runs every task as the lab's existing `LabRole`. The stack creates no IAM resources, because Learner Lab doesn't allow it.
4. **Stage the datasets** into the new bucket: `python tools/stage_datasets.py --bucket "$(terraform -chdir=terraform output -raw bucket)"`. It downloads the 8 states, cuts the California ladder, generates the poison and shape files, uploads them under `datasets/`, and checks every file's SHA-256 against `datasets/datasets.csv`. California needs about 7 GB of free disk. `--only dc` stages one state for a quick smoke test.

   Run it inside AWS, not over a home connection: the downloads and uploads total several GB. We use a self-terminating EC2 instance in the lab account: t3.medium, instance profile `LabInstanceProfile`, a 30 GB root volume, and user data that runs `stage_datasets.py --bucket <bucket> --only dc,hi,vt,mt,ms,az,fl,ca`, then shuts the instance down (shutdown behavior: terminate). It takes about 20 minutes for the 8 states and the California ladder. Check the instance is gone before you destroy.
5. **Run** experiments with `scripts/run.sh` (next section). Post the start and the teardown in `#runs`.
6. **Destroy in the same sitting.** `terraform destroy -var prefix=gc-<anton|ikwo|samuel>`; it empties and deletes the bucket with `aws s3 rb --force`. Then check that nothing is left: `python tools/cost.py --open-stacks --prefix gc-<you>` should print `nothing running`, and `aws resourcegroupstaggingapi get-resources --tag-filters Key=Prefix,Values=gc-<you>` should list nothing. ECS tasks keep running (and billing) after the lab session ends, so never leave a stack up.
7. **Commit the cost row.** `run.sh` appends each AWS run's row to `results/costs.csv` via `tools/cost.py`; commit it with the run folder. Work outside the stack is added by hand.

Knobs change only through Terraform variables, e.g. `-var lease_mode=fixed-12h`. A value whose code hasn't been built yet fails at plan, naming the step that builds it.

## Running an experiment

Every result comes from `scripts/run.sh`, which writes one results folder per run. **Never hand-edit a results folder**; a rerun gets a new run name.

```sh
python3 -m venv .venv
.venv/bin/pip install -r tools/requirements.txt -r locust/requirements.txt   # once

# local, against `docker compose up --build`: writes results/<run>/
scripts/run.sh local local-smoke traces/sample.csv local

# AWS, against the stack you deployed with that tfvars file: writes results/<phase>/<run>/
terraform -chdir=terraform apply -var prefix=gc-anton -var-file=p1-base.tfvars
scripts/run.sh p1 p1-base-anton-s11 traces/fail-s11.csv terraform/p1-base.tfvars
```

On Windows without WSL, run the same arguments with `.venv\Scripts\python tools\run.py ...`. Options: `--drain-s` (wait after the trace ends, default 1800), `--session-ends HH:MM` and `--poll-s`.

The script never deploys or destroys anything. Its pre-flight checks live in `tools/run.py`. Before starting it refuses (exit 2) when:

- the run name is reused or doesn't follow "Runs and outputs";
- a trace dataset isn't in the catalog, the API isn't healthy, or a queue or DLQ isn't empty;
- on AWS: the caller isn't a Learner Lab session; the session won't outlast the run's time limit (trace plus `--drain-s`, at least 60 minutes) plus 10 minutes to collect and destroy (it ends 4 hours after your credentials file was written; `--session-ends HH:MM` overrides); the tfvars sets a variable `terraform/` doesn't declare, or a knob that differs from what is deployed; a service isn't steady; or your account's rows in `results/costs.csv` include one without a price, or plus this run's estimate would pass $17.

Pull `main` before an AWS run, so the budget check sees your latest `costs.csv` rows.

It then writes `config.json`, samples queues, tasks and resources, replays the trace with Locust (open loop), waits until every job is terminal (or the trace length plus `--drain-s`), runs `tools/collect.py` (`jobs.csv`, `attempts.csv`, and `profile.csv` when the run profiled) and `tools/verify.py` (`verify.json`). The files are listed in [`docs/results-layout.md`](docs/results-layout.md).

Exit status: 0 verified, 1 verify failed, 2 refused, 3 incomplete (the folder has an `INCOMPLETE` file saying why).

On AWS the script ends with `tools/cost.py`: it appends the run's row to `results/costs.csv` and lists anything still running under your prefix. A row runs from the end of your previous row (or your stack's first task) to the run's end, so time after your last run isn't counted: destroy soon after it.

### Rerunning an experiment from its config.json

Every run folder's `config.json` holds what is needed to repeat it: `trace_file`, `seed`, `knobs`, `git_sha`, `gdal_version`, `estimates_version` and `account_prefix`. For example, `results/p1/p1-base-anton-s11/config.json` records `traces/fail-s11.csv`, seed 11, every knob at its baseline, and git SHA `8f41dac`.

1. Check out the recorded commit: `git checkout <git_sha>` (or confirm the code paths you care about are unchanged since).
2. Write a tfvars file from `knobs`: one `name = value` line per knob, the knob name in lower case (`LEASE_MODE` becomes `lease_mode = "fixed-30s"`; see the Terraform column of [`knobs.md`](knobs.md)). Tfvars stay on your machine; git ignores `*.tfvars` under `terraform/`. `config.json` records knobs only, so also set any non-knob variables the original run used (REPORT.md notes them per phase, e.g. `CHAOS_ENABLED=1` for p1-base). <!-- TODO: config.json does not record non-knob Terraform variables (chaos_enabled, worker_count, profiling); consider adding them so a rerun is fully reproducible from the folder. -->
3. Use the committed trace in `trace_file`. Traces are deterministic: the same `tools/gen_trace.py` arguments and `--seed` always give the same file, so a missing trace can be regenerated. <!-- TODO: the exact gen_trace.py arguments behind each committed trace are not recorded in the repo; add them (e.g. to REPORT.md or a traces/README). -->
4. Deploy with that tfvars, stage the datasets, and run under a **new** run name, e.g. `scripts/run.sh p1 p1-base-ikwo-s11 traces/fail-s11.csv terraform/p1-base.tfvars`. Use the same `--drain-s` as the original (the p1 runs used `--drain-s 900`; see `REPORT.md`).
5. Compare with `tools/analyze.py --compare <original> <rerun>`; it refuses runs from different accounts or seeds, so compare same-account reruns this way and cross-account reruns by their rows.

## Analyzing runs

```sh
.venv/bin/python tools/analyze.py results/p1/p1-base-anton-s11 results/p1/p1-base-anton-s22
.venv/bin/python tools/analyze.py --compare results/p1/p1-base-anton-s11 results/p9/p9-best-anton-s11
```

Each run becomes one Markdown row of the master table (jobs, failures, duplicates, small and large p95/p99 turnaround, GB/h, $/GB, incorrect outputs, healthy jobs failed), and its turnaround CDF is saved to `results/figures/<run>.png`. `--compare` adds the change, and refuses (exit 2) when the two runs come from different accounts or seeds. The column definitions are in `tools/analyze.py`. Headline comparisons use seeds 11, 22 and 33 and report the median with min-max.

## Reuse it

Other teams can take these pieces without the rest of the service:

- **Dataset catalog and size ladder.** `datasets/datasets.csv` lists 8 real US states spaced about 2x apart in size (DC 22.5 MB to California about 3.35 GiB), a California ladder cut by feature count, and generated shape and poison files, each with its SHA-256, feature, vertex and attribute counts. `tools/stage_datasets.py --bucket <bucket>` downloads, cuts (`tools/cut_ladder.py`), generates (`tools/gen_geojson.py`) and uploads them, verifying every hash; `--dry-run` uploads nothing. See [decision 004](docs/decisions/004-dataset-catalog.md).
- **Seeded trace generator and open-loop replay.** `tools/gen_trace.py --kind uniform|mixed|burst|overload|fail --seed N --out trace.csv` writes `t_offset_s,dataset_id,output_format,chaos` rows with Poisson arrivals, sized either by `--rate` or by target utilisation (`--rho` with `--estimates`). `locust/locustfile.py` replays a trace open-loop, so a slow system does not slow the arrivals; `tools/replay.py` is a simple single-process replayer for local checks.
- **Run harness.** `scripts/run.sh` / `tools/run.py` wraps pre-flight checks, `config.json`, the samplers (`tools/sampling.py`, `tools/watch_queues.py`, `tools/watch_ecs.py`, `tools/resources.py`), Locust, `tools/collect.py` (DynamoDB to `jobs.csv`/`attempts.csv` with latency metrics computed from job-record timestamps), `tools/verify.py` (opens every output with GDAL, checks its feature count against the input, and flags status/attempt contradictions), `tools/cost.py` and `tools/analyze.py`. `scripts/chaos-kill.sh` stops a worker task and logs it to `events.csv`.

## Development checks

Python 3.11 or newer (CI uses 3.11).

```sh
python3 -m venv .venv && .venv/bin/pip install -r tools/requirements-dev.txt
.venv/bin/python -m pytest tools/tests
npx --yes @redocly/cli@1.34.3 lint api.yaml
```

`terraform/tests/` holds `terraform test` files for the knob guards and pool layouts.

## Configuration

Environment variables go in a local `.env` file. Git ignores it, so never commit it. See [`SECURITY.md`](SECURITY.md).

## Team

| Role | Person | Area |
|------|--------|------|
| A | Ikwo | Front door and traffic (`api/`) |
| B | Samuel | Workers and correctness (`worker/`, `jobstore/`) |
| C | Anton | Platform and scaling (`terraform/`, autoscaler) |

The Owner column above and this table name who led each area during the experiments. Anton wrote the first working version of the API, worker and job store in step 0 (pull request #55) so that all three of us could start from a running system; each owner then built the mechanisms in their area. Who did which step is in [`docs/project-management/project-management.pdf`](docs/project-management/project-management.pdf).

## Data

Building footprints from [Microsoft US Building Footprints](https://github.com/microsoft/USBuildingFootprints), licensed under the [Open Data Commons Open Database License (ODbL)](https://opendatacommons.org/licenses/odbl/). © Microsoft. The staged files are downloaded from Microsoft's own host (the `source` column of `datasets/datasets.csv`); generated shape and poison files are derived or synthetic.

## Report

- [`docs/report/experiments-report.pdf`](docs/report/experiments-report.pdf): the 5-page experiments report.
- [`REPORT.md`](REPORT.md): the full record, with the predictions, master table and comparisons for every phase.
- [`docs/slides/slides.pdf`](docs/slides/slides.pdf): the presentation slides.
