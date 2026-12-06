# TMP — Phase 3.5 runbook (3a–3e)

**Temporary.** Delete when 3.5 is done. Do not treat this as the missing design doc.

**Your ACs (issue #26):**
1. Fill the Phase 3 record table in `REPORT.md` for every run.
2. Answer the 3d question (“does only the child die, or the whole task?”) with ECS stop reasons.

**Branch:** `3.5/phase-3-runs` (3.4 stacked; #82 mem-budget already on this branch).  
**Account:** `gc-samuel`  
**Basics mode:** seed **11** only, `--drain-s 900` (15 min, same as p1), no local smokes, no predictions.

**Break-it files:** Not a blocker. They are not in the repo (`datasets/break-it/` missing; H.7 / Ikwo). Run **3c** with the normal T-fail poison set (P1/P2/P4/…). In the table/notes write: *Break-it not available — used catalog poison only.*

> There is no `geojson-plan-design.md`. The cell matrix below is the working map from Phase 3 knobs + 3.5/3.6 acceptance text. One knob change per cell (plus the chaos/DLQ wiring the cell needs).

---

## Shared: once per Learner Lab session

```powershell
# From repo root
$env:AWS_PROFILE = "<your-learner-lab-profile>"   # if you use a named profile
aws sts get-caller-identity
# ARN must contain assumed-role/voclabs/

git status   # on 3.5/phase-3-runs
cd terraform
terraform init   # once per machine/clone
```

### Stage datasets (required after every `apply`)

**When:** After **every** successful `terraform apply`, **before** any `run.py` or smoke job.  
**Why:** `terraform destroy` deletes the run bucket (`aws s3 rb --force`). A new apply creates an **empty** bucket. Without staging, every job fails with `DOWNLOAD_FAILED` in ~20 ms (see `results/p3/p3-lease-heartbeat-samuel-s11/` — not a Phase 3 code bug).

You do **not** need to re-stage between cells if you only change knobs with `terraform apply` **without** destroying, *and* the same bucket still has `datasets/`. You **must** re-stage whenever the bucket was recreated (destroy → apply, or a fresh sitting).

```powershell
# From repo root, stack already applied, same AWS creds
$BUCKET = (terraform -chdir=terraform output -raw bucket)
# expect: gc-samuel-geojson-<account-id>

.venv\Scripts\python tools\stage_datasets.py --bucket $BUCKET
# downloads Microsoft states, builds ladder/poison files, uploads to s3://$BUCKET/datasets/
# can take a long time (multi-GB); needs disk for ~California unzip
```

**Verify before any experiment run:**

```powershell
aws s3 ls "s3://$BUCKET/datasets/"
# should list dc.geojson, fl.geojson, ca.geojson, p1.geojson, …

aws s3api head-object --bucket $BUCKET --key datasets/dc.geojson
# must NOT be 404
```

Optional one-job smoke (ALB from `terraform output -raw alb_url`): POST a `dc` → `gpkg` job with a throwaway `run_id`; wait until status is `SUCCEEDED`. Then use a **new** `run_id` for the real cell.

**Order every sitting:** `apply` → **stage** → verify S3 → `run.py` → … → `destroy`.

**Between every cell:**
1. New `run_id` (never reuse a folder name).
2. Queues + DLQs empty (`visible=0`, `in_flight=0`). If poison leftover: purge the job queue(s) and DLQ, force a new worker deploy if needed.
3. Services steady (running = desired).
4. If you destroyed and re-applied: **stage datasets again** and re-verify S3.
5. Post start + teardown in `#runs`.
6. `terraform destroy` in the same sitting as the run (use the same `-var-file` as apply).
7. Confirm: `python tools/cost.py --open-stacks --prefix gc-samuel` → nothing running.

**Harness (Windows):**

```powershell
# From repo root, after apply + stage + services are up
.venv\Scripts\python tools\run.py p3 <run_id> traces\fail-s11.csv terraform\<tfvars> --drain-s 900
```

Exit codes: `0` verified, `1` verify failed (still keep the folder), `2` preflight refused, `3` incomplete (`INCOMPLETE` file explains why). Incomplete is OK for some cells (poison at baseline); still keep the folder and fill the table.

**Baseline knobs** (everything not listed in a cell stays at these — same shape as p1-base):

| Knob | Baseline |
|------|----------|
| `LEASE_MODE` | `fixed-30s` |
| `COMMIT_MODE` | `blind` |
| `DLQ_MAX_RECEIVES` | `0` |
| `ERROR_CLASSIFY` | `off` |
| `WORKER_CONCURRENCY` | `fixed-4` |
| `SHUTDOWN_MODE` | `ignore` |
| `STOP_TIMEOUT_S` | `120` |
| `QUEUE_LAYOUT` / `SCHED_POLICY` / `POOL_LAYOUT` | `single` / `fcfs` / `shared` |
| `TASK_SHAPE` | `4x1-4` (4 workers × 1 vCPU × 4 GB × 20 GB) |
| `chaos_enabled` | set per cell (`1` when the fail trace’s crash/pause flags must fire) |

Tfvars are gitignored. Create one file per cell under `terraform/` (examples below). Always include `prefix = "gc-samuel"`.

---

## 3a — Lease modes (duplicates / recovery)

**Goal:** Compare how leases affect duplicates and recovery. 3.6 wants a chart of duplicates + recovery vs lease mode — this cell (and its variants) feeds that.

**Basics:** one primary run with **heartbeat** (the Phase 3 fix). Optionally add fixed-12h later if you have session time.

### 3a — heartbeat (do this)

**Tfvars** `terraform/p3-lease-heartbeat.tfvars`:

```hcl
prefix         = "gc-samuel"
lease_mode     = "heartbeat"
commit_mode    = "blind"      # one change: lease only
chaos_enabled  = "1"
```

```powershell
cd terraform
terraform apply -var-file=p3-lease-heartbeat.tfvars
# wait until workers steady

cd ..
# FIRST TIME THIS SITTING (or after destroy/re-apply): stage datasets — see above
$BUCKET = (terraform -chdir=terraform output -raw bucket)
.venv\Scripts\python tools\stage_datasets.py --bucket $BUCKET
aws s3api head-object --bucket $BUCKET --key datasets/dc.geojson   # must not 404

.venv\Scripts\python tools\run.py p3 p3-lease-heartbeat-samuel-s11 traces\fail-s11.csv terraform\p3-lease-heartbeat.tfvars --drain-s 900

cd terraform
terraform destroy -var-file=p3-lease-heartbeat.tfvars
```

**Record:** jobs / succeeded / failed / duplicates / unfinished; note lease mode in the Phase 3 table.  
**Note:** The first 3a attempt (`p3-lease-heartbeat-samuel-s11`) was `INCOMPLETE` with all `DOWNLOAD_FAILED` — empty bucket. Re-run under a **new** run id after staging (e.g. `p3-lease-heartbeat-samuel-s11b`).

### 3a-optional — fixed-12h

Same as above with `lease_mode = "fixed-12h"`, run_id `p3-lease-fixed12h-samuel-s11`, tfvars `p3-lease-fixed12h.tfvars`.  
(You already have p1-base as the fixed-30s reference from Anton’s account — don’t re-run baseline unless you want same-account numbers.)

---

## 3b — Fenced commit (idempotency under chaos)

**Goal:** With heartbeat + fenced, stale attempts must not corrupt outputs (`verify` clean of `status_regression` / `mixed_attempt`).

**Tfvars** `terraform/p3-commit-fenced.tfvars`:

```hcl
prefix         = "gc-samuel"
lease_mode     = "heartbeat"
commit_mode    = "fenced"
chaos_enabled  = "1"
```

```powershell
cd terraform
terraform apply -var-file=p3-commit-fenced.tfvars

cd ..
.venv\Scripts\python tools\run.py p3 p3-commit-fenced-samuel-s11 traces\fail-s11.csv terraform\p3-commit-fenced.tfvars --drain-s 900

cd terraform
terraform destroy -var-file=p3-commit-fenced.tfvars
```

**Record:** `verify.json` failure count / incorrect outputs; compare mentally to p1-base’s many regressions.

---

## 3c — Poison / permanent errors / DLQ

**Goal:** Poison jobs leave the system (FAILED / DLQ) instead of retrying forever. **No Break-it files — use T-fail poison only; note that in REPORT.**

**Tfvars** `terraform/p3-dlq-classify.tfvars`:

```hcl
prefix            = "gc-samuel"
lease_mode        = "heartbeat"
commit_mode       = "fenced"
error_classify    = "gdal"
dlq_max_receives  = 3
chaos_enabled     = "1"
```

```powershell
cd terraform
terraform apply -var-file=p3-dlq-classify.tfvars

cd ..
.venv\Scripts\python tools\run.py p3 p3-dlq-classify-samuel-s11 traces\p3-dlq-s11.csv terraform\p3-dlq-classify.tfvars --drain-s 900

cd terraform
terraform destroy -var-file=p3-dlq-classify.tfvars
```

**Record:** poison jobs’ final status (`FAILED` / `DEAD_LETTERED` vs stuck `RUNNING`); whether the run can finish; DLQ depth at end (preflight/logs).  
**Note in table:** Break-it absent.

---

## 3d — mem-budget / child vs whole task  ⭐ AC #2

**Goal:** Under memory pressure with `mem-budget`, answer: **does only the ogr2ogr child die, or the whole ECS task?** Evidence = **ECS stop reasons**.

**Tfvars** `terraform/p3-concurrency-membudget.tfvars`:

```hcl
prefix              = "gc-samuel"
lease_mode          = "heartbeat"
commit_mode         = "fenced"
worker_concurrency  = "mem-budget"
chaos_enabled       = "1"
# TASK_SHAPE stays default 4x1-4 unless you deliberately shrink memory
```

```powershell
cd terraform
terraform apply -var-file=p3-concurrency-membudget.tfvars

cd ..
.venv\Scripts\python tools\run.py p3 p3-concurrency-membudget-samuel-s11 traces\fail-s11.csv terraform\p3-concurrency-membudget.tfvars --drain-s 900
```

**While / after the run — collect stop reasons (do this before destroy):**

```powershell
$cluster = "gc-samuel-cluster"   # or: terraform -chdir=terraform output -raw cluster_name

# Recently stopped worker tasks
aws ecs list-tasks --cluster $cluster --desired-status STOPPED --family gc-samuel-worker-task `
  --query "taskArns" --output text

# For each stopped task ARN (paste one):
aws ecs describe-tasks --cluster $cluster --tasks "<task-arn>" `
  --query "tasks[].{stoppedReason:stoppedReason,stopCode:stopCode,containers:containers[].{name:name,reason:reason,exitCode:exitCode}}"
```

Paste the interesting reasons into `REPORT.md` under 3d.

```powershell
cd terraform
terraform destroy -var-file=p3-concurrency-membudget.tfvars
```

**Write the answer explicitly**, e.g.:
- *Child only:* container stays RUNNING; job attempt fails/retries; no task `stoppedReason` for OOM.
- *Whole task:* task STOPPED with OOM / Essential container exited / similar; neighbors on that task die too.

---

## 3e — Graceful shutdown (`SHUTDOWN_MODE=drain`)

**Goal:** On SIGTERM / task stop, worker stops receiving, finishes what it can, releases the rest.

**Tfvars** `terraform/p3-shutdown-drain.tfvars`:

```hcl
prefix         = "gc-samuel"
lease_mode     = "heartbeat"
commit_mode    = "fenced"
shutdown_mode  = "drain"
stop_timeout_s = 120
chaos_enabled  = "1"
```

```powershell
cd terraform
terraform apply -var-file=p3-shutdown-drain.tfvars

cd ..
# Start the harness in one terminal:
.venv\Scripts\python tools\run.py p3 p3-shutdown-drain-samuel-s11 traces\fail-s11.csv terraform\p3-shutdown-drain.tfvars --drain-s 900
```

**Mid-run (after jobs are flowing, ~2–5 min in), stop one worker task** (Git Bash / WSL, or raw AWS):

```powershell
$cluster = "gc-samuel-cluster"
# Pick a RUNNING worker task ARN from:
aws ecs list-tasks --cluster $cluster --desired-status RUNNING --query "taskArns" --output text

# Record + stop (bash helper) — from Git Bash:
# scripts/chaos-kill.sh --cluster gc-samuel-cluster --task "$TASK_ARN" --events results/p3/p3-shutdown-drain-samuel-s11/events.csv

# Or PowerShell-native:
aws ecs stop-task --cluster $cluster --task "<task-arn>" --reason "p3e-drain-check"
# Append a kill row to events.csv yourself if you skip the script:
# timestamp,event,task_id
```

Let the harness finish, then destroy.

**Record:** whether in-flight jobs on the killed task completed or were redelivered; `events.csv` has the kill; no silent half-result (folder complete or clearly `INCOMPLETE`).

**Also check (PR #85 review, point 6):** search the worker logs for `scale-in protection on failed`. `ecs:UpdateTaskProtection` isn't listed for `LabRole` in decision 003; if it's denied, drain still works but protection is a no-op, and the 3.5 write-up should say so. The drain wiring is now: `stopTimeout` 120 only under `drain` (unset under `ignore`), and `STOP_TIMEOUT_S` is no longer in `terraform output knobs` (it's in the recorded task definition instead).

---

## After all cells — close 3.5

1. Add a **Phase 3** section to `REPORT.md` with a record table (one row per run you actually ran). Minimum columns like p1: Run | Jobs | Succeeded | Failed | Duplicates | notes (incorrect outputs, poison fate, 3d answer).
2. Paste the **3d ECS stop-reason answer**.
3. Note Break-it missing under 3c.
4. Open/update the PR for results + report when you’re ready (you said no pushes until you ask).

**Suggested order (fits one long lab session):** 3b → 3c → 3a → 3d → 3e  
(3b/3c use the “fixed” stack you’ll keep; 3d needs stop-reason capture; 3e needs a mid-run kill.)

**Rough time:** ~45–75 min per cell including apply/drain/destroy. Five cells ≈ one full afternoon; two Learner Lab sessions if credentials time out.

---

## Quick copy-paste: empty Phase 3 table for REPORT.md

```markdown
# Phase 3 runs (step 3.5-B)

Account: gc-samuel · seed 11 · trace fail-s11 · drain-s 900 · Break-it: not available

| Run | Knobs changed | Jobs | Succeeded | Failed | Duplicates | Incorrect outputs | Notes |
|-----|---------------|------|-----------|--------|------------|-------------------|-------|
| p3-lease-heartbeat-samuel-s11 | LEASE=heartbeat | | | | | | |
| p3-commit-fenced-samuel-s11 | LEASE=heartbeat COMMIT=fenced | | | | | | |
| p3-dlq-classify-samuel-s11 | + ERROR_CLASSIFY=gdal DLQ=3 | | | | | | no Break-it |
| p3-concurrency-membudget-samuel-s11 | + WORKER_CONCURRENCY=mem-budget | | | | | | see 3d |
| p3-shutdown-drain-samuel-s11 | + SHUTDOWN_MODE=drain | | | | | | mid-run stop-task |

### 3d — child vs whole task

ECS stop reasons:

Answer:
```
