# p9-best: the headline run (step 9.1-C)

Status: **run** (Dec 6–7; the plan below is kept as written before the runs) · Written: 2026-12-05 against `origin/main` `e4dbd74` · Updated: 2026-12-06 against `origin/main` `c6e39c2` (after #81–#88) · Owner: Anton

**After the runs (added 2026-12-08).** p9-best ran in `gc-anton` on Dec 6–7 with the knob set in this document, unchanged. The records are `p9-best-r2-anton-s11`, `p9-best-r2-anton-s22` and `p9-best-anton-s33`; the master-table row and the comparison with the prediction are in [`REPORT.md`](../REPORT.md) ("p9-best (step 9.2-C)"). Three things below were open when this was written and are settled now, without changing a knob:

- `ADMISSION`: 5.2 merged on Dec 7 (#90), after the p9-best runs. p9-best keeps `off`; the T-fail traces have no oversized rows, so `validate` would reject nothing.
- `SCALER` and `SCALER_COOLDOWN`: the Phase 7 runs (REPORT.md, "Phase summary (7.4)") found the fixed pool better than every autoscaler on a burst trace, which supports `fixed` and `none`.
- `TASK_SHAPE` and `WORKER_CONCURRENCY`: the Phase 6 runs (REPORT.md, "Phase summary (6.3)") favour 2 × (2 vCPU, 8 GB) under `mem-budget`, and confirm that `mem-budget` lets many jobs share one vCPU. p9-best stays at 4 × (1 vCPU, 4 GB) with `fixed-4` so that it matches p1-base.

The headline result is one before/after pair on the same trace and the same account:

- **before:** `p1-base-anton-s{11,22,33}`, every knob at its baseline, already in `results/p1/` (run 2026-11-29/30 in `gc-anton`, git `8f41dac`).
- **after:** `p9-best-anton-s{11,22,33}`, every knob at its best setting, in `results/p9/`.

Both rows go in the master table in [`REPORT.md`](../REPORT.md) (the `p9-best (after)` row is already there, empty), plus one chart. Both report cost. p9-best never uses more than the baseline's worker budget of 4 vCPU and 16 GB, autoscaled or not.

**Cut-off proposal:** p9-best uses what is merged to `main` by **Dec 7**, and runs **Dec 8–9**. The run config is [`p9-best.tfvars`](p9-best.tfvars). It plans on `main` today (`terraform/tests/p9best.tftest.hcl`); the only pending part is the autoscaler, as a commented block.

## 1. Knob table

Status is as of Dec 6. "Merged" means on `origin/main`. The Phase 3 and Phase 4 choices are the Outcome lines of REPORT.md's Phase summaries 3.6 and 4.4.

| Knob | p1-base | p9-best | Status (Dec 6) | Evidence | Choice rests on |
|------|---------|---------|----------------|----------|-----------------|
| `LEASE_MODE` | `fixed-30s` | `heartbeat` | merged (3.1, #72) | REPORT.md 3.6: `fixed-30s` had 20, 33 and 21 duplicates per run (p1-base); every `heartbeat` run (3a–3e) had 0 duplicates and 0 incorrect outputs, and all 42 lost attempts were restarted (median 40 s). | **Data**, one seed (`fail-s11`, `gc-samuel`). 3.6 Outcome: "strongly". |
| `COMMIT_MODE` | `blind` | `fenced` | merged (3.2, #77) | REPORT.md 3.6: 3a (blind) and 3b (fenced) both had 0 incorrect outputs; `fail-s11` has no `pause_s`/`slow` rows, so no stale worker ever wrote late. | **Design**, not data. 3b shows no cost. Safer if a lease ever expires on a live worker. |
| `ERROR_CLASSIFY` | `off` | `gdal` | merged (3.3, #78) | REPORT.md 3c: P1 and `b3` ended `FAILED` after 1 attempt each; with `off`, P1 retried 17–23 times (3a, 3b, 3d, 3e). `docs/decisions/006-permanent-errors.md`. | **Data** (3c, decision 006). |
| `DLQ_MAX_RECEIVES` | `0` | `5` | merged (3.3, #78) | REPORT.md 3c: `3` dead-lettered 2 healthy `ca-3m` jobs, each killed by chaos on 3 attempts in a row (`queues.csv`: `jobs-dlq` peaks at 2). | **Estimate.** 3.6 Outcome: "untested"; no run used `5`. Go/no-go item: one chaos-on smoke at `5`. Risk R1: a dead-lettered job stays `RUNNING`. |
| `QUEUE_LAYOUT` | `single` | `by-size` | merged (4.1) | REPORT.md 4.4 Outcome. | **Data** (Phase 4, `gc-ikwo`, 12 runs). Needed by `small-first`. |
| `SCHED_POLICY` | `fcfs` | `small-first` | merged (4.2) | REPORT.md Phase 4 record (`-r2`, pooled over 3 seeds): small p95 129 s vs 194 s FCFS (−34%), small mean 35.0 s vs 49.5 s; large mean 285 s vs 289 s. | **Data**, on T-mixed with `fixed-1`, `fixed-12h`, no chaos, ρ ≈ 0.7. Not measured on an overloaded trace (risk R5). |
| `POOL_LAYOUT` | `shared` | `shared` | merged (4.2) | REPORT.md 4.4: `split` 2+2 was worst for large jobs (mean 347 s, +20% vs FCFS; p95 494 s, +26%), and small p95 172 s, behind small-first's 129 s. | **Data.** Split loses on large jobs and is not better for small ones. Terraform only allows `small-first` with `shared`. |
| `UPLOAD_MODE` | `proxy-buffer` | `presigned` | merged (5.1, #76) | `results/local-5-1/uploads.txt` (local). No Phase 5a AWS run. | **Inert on T-fail:** Locust submits catalog `dataset_id`s and never uploads, so this cannot move any column. Set for completeness; `proxy-buffer` gives the same numbers. |
| `ADMISSION` | `off` | `off` | 5.2 merged Dec 7 (#90), after the p9-best runs | None. | Nothing to choose. T-fail has no P5 (oversized) rows, so `validate` would reject nothing anyway. |
| `WORKER_CONCURRENCY` | `fixed-4` | `fixed-4` | `mem-budget` merged (6.1, #82); not chosen | REPORT.md 3d (`p3-concurrency-membudget-samuel-s11`, shared pool, `fail-s11`): no memory pressure (largest attempt 1,030 MB RSS against a 3,840 MB budget). Its `attempts.csv` shows up to 10 finished attempts at once on one 1-vCPU task, against at most 4 under `fixed-4` (3b). It finished 106 jobs; 3b (`fixed-4`) finished 108. | **Data against it, one seed.** mem-budget has no job-count cap (R7), so on 1-vCPU tasks it stacks CPU-bound jobs; on this trace memory and disk never bind (p1-base max 4.5 GB disk, 0.7 GB RSS; 3e max 7.4 GB disk). The case for it in the Dec 5 draft was split pools (all FL/CA on 2 tasks); with a shared pool that case is gone. |
| `SHUTDOWN_MODE` | `ignore` | `drain` | merged (3.4, #85) | REPORT.md 3e: a stopped task's in-flight job finished 48 s after SIGTERM, container exit 0 within the 120 s `stopTimeout`, nothing redelivered. | **One run, one task**, no `ignore` comparison (3.6 Outcome). Inert while `SCALER=fixed`, except when ECS itself stops a task. `stop_timeout_s` is wiring, not a knob: left unset, it becomes 120 under `drain` (`terraform/main.tf`). |
| `GDAL_PROFILE` | `defaults` | `defaults` | `tuned` not implemented (worker and terraform refuse it) | REPORT.md Phase 2 summary: no `tuned` profile was built; `gt1` is ~8× slower on gpkg. | Nothing to choose. |
| `SHP_LIMIT_MODE` | `none` | `none` | only `none` implemented | p2-limits: CA and FL shapefiles succeeded; out÷in ≈ 0.29 keeps `.shp`/`.dbf` far under 2 GB. | **Data:** the limit never binds on this catalog. |
| `SCALER` | `fixed` | **`fixed`** (decided Dec 6) | 7.1 counter merged (#83); 7.2 on branch `feat/7.2-autoscaler`, not on main. | Smoke `p7-smoke-work-anton-s11` (Dec 6, `gc-anton`, 7.2 branch): `backlog-work` scaled 1 → 2 → 4 on a 20-job burst and back 4 → 3 → 2 → 1; no job lost an attempt. | **Decision, not data.** T-fail offers more work than 4 workers can do (R6), so an autoscaler capped at 4 would sit at 4 after a ramp of about 2 minutes: it cannot improve any column and adds its first full-length AWS run to the headline. Autoscaling is measured on its own in Phase 7 (7.3); the report says p9-best is fixed-size. |
| `SCALER_COOLDOWN` | `none` | `none` | not built on main (terraform refuses anything but `none`) | None (7.3 not run). | Nothing to choose: no autoscaler runs under `fixed`. |
| `WORKER_IMAGE` | `gdal-full` | `gdal-full` (proposed `gdal-slim`; team to confirm) | merged (both images build) | `docs/decisions/002-gdal-image.md`: alpine-small starts in 14 s vs 48 s, 46 MiB vs 1201 MiB compressed (measured on AWS). Every Phase 3 and Phase 4 AWS run used `gdal-full` (their `config.json`). | **No data** for convert speed on alpine on AWS. It would help T-fail (each `crash_at` restart pays the image pull), but every knob above was measured on `gdal-full`. Keep `gdal-full` unless the team accepts an unmeasured change. |
| `TASK_SHAPE` | `4x1-4-20gb` | `4x1-4-20gb` | — | Constraint: same 4 vCPU / 16 GB budget as p1-base. | A variable, not a fix. Kept so the pair compares mechanisms, not hardware. |
| `INPUT_MODE` | `download` | `download` | `stream` not implemented | p2-stream refused at pre-flight. | Nothing to choose. |
| `SPLIT_K`, `SPECULATE` | `1`, `off` | `1`, `off` | not implemented | — | Nothing to choose. |

Not knobs, but part of the run: `CHAOS_ENABLED=1` (as in p1-base: T-fail's `crash_at` rows need it), `stop_timeout_s` unset (120 under `drain`), and `config/estimates.json` **v1** (p1-base's `estimates_version`). If someone refits estimates before Dec 8, p9-best must still run with v1, or the size classes and the routing differ from the trace's.

### Summary: what p9-best is

| | p9-best (on main, Dec 6) | Left out |
|---|---|---|
| Correctness | `heartbeat`, `fenced`, `gdal`, DLQ `5`, `drain` | — |
| Queues | `by-size`, `small-first`, `shared` | — |
| Resources | `fixed-4`, 4 × (1 vCPU, 4 GB, 20 GB) | — |
| Elasticity | `fixed` | `backlog-work` (7.2): measured in Phase 7, not in the headline |
| Inert / no change | `presigned`, `defaults`, `none`, `download`, `off` | — |

p9-best is a **fixed-size** run (decided Dec 6, see the `SCALER` row): the "autoscaled" part of the headline is missing and the report must say so; the rest of the comparison stands.

## 2. The run

### Trace: T-fail

`traces/fail-s11.csv`, `fail-s22.csv`, `fail-s33.csv` (committed in `d9b74bd`), the same files p1-base used. 20 minutes of arrivals at ρ 0.7 (λ = 0.0946 jobs/s), 110 / 94 / 122 jobs, 55 / 38 / 54 GB of input, 2% poison (P1, P2, P4, P6), 5% `crash_at 0.5`. They come from:

```sh
python tools/gen_trace.py --kind fail --seed 11 --rho 0.7 --estimates config/estimates.json \
  --duration-s 1200 --large-threshold-s 150 --out traces/fail-s11.csv     # and --seed 22, 33
```

Checked on Dec 5: this command reproduces all three committed files byte for byte (estimates v1, `datasets/datasets.csv`). Use the committed files; don't regenerate.

### Names

Per [`results-layout.md`](results-layout.md) (`<phase>-<change>-<owner>-s<seed>`): `p9-best-anton-s11`, `p9-best-anton-s22`, `p9-best-anton-s33`, in `results/p9/`. If the pair moves to another account, both halves get that owner: `p1-base-<owner>-s*` and `p9-best-<owner>-s*`.

### Task shape and the 4 vCPU / 16 GB cap

- Workers: one shared pool of 4 tasks of 1 vCPU, 4 GB, 20 GB disk (`TASK_SHAPE=4x1-4-20gb`), 4 jobs each (`fixed-4`). Same as p1-base. The API task (0.5 vCPU, 1 GB) is outside the budget in both runs.
- Autoscaler (only if 7.2 is merged): one worker service, so one bound. `scaler_max = 4` keeps it at or under 4 vCPU and 16 GB at any time. `scaler_min`, `scaler_target` and `scaler_drain_s` come from 7.2 (and 7.3, if it has run); they are not decided here. Ask the 7.2 author whether `scaler_max` counts tasks (it should be 4 tasks of 1 vCPU).
- `tools/run.py` pre-flight refuses the run unless every autoscaled service is at its minimum when the run starts, so each seed starts from the minimum, not from 4.

### Configuration

[`docs/p9-best.tfvars`](p9-best.tfvars) is the run config in the harness's format: `tools/run.py` reads `name = value` lines from the tfvars the stack was deployed with and refuses if any differs from `terraform output knobs`. Git ignores `*.tfvars` under `terraform/`, so the shared copy lives in `docs/`; copy it to `terraform/p9-best.tfvars` before applying. `terraform/tests/p9best.tftest.hcl` plans the same values offline and checks the key knobs and the 120 s stop timeout; if you change the tfvars, change the test.

The autoscaler lines are commented out: on main, `terraform plan` refuses `scaler = "backlog-work"`, and `run.py` refuses a variable `terraform/` does not declare. Uncomment them only after 7.2 is merged, and fill in the values 7.2 asks for.

p1-base's tfvars was not committed. Its `config.json` knobs are every baseline value with `chaos_enabled = "1"` and `prefix = "gc-anton"`; that is what to write if p1-base has to be rerun (risk R4).

### Pre-flight checklist

The pre-flight is built into `tools/run.py` (step 1 of its docstring) and refuses with exit 2 when any check fails. It checks: a new, well-formed run name; every trace dataset in `datasets/datasets.csv`; API healthy; every queue **and DLQ** empty; no jobs already under the run id; the caller is `assumed-role/voclabs/` (a Learner Lab session; it refuses personal credentials); the session outlasts trace + drain + 10 min; the tfvars matches what is deployed and declares nothing unknown; every service running = desired and any autoscaler at its minimum; this account's `costs.csv` rows plus the estimate stay under $17.

By hand, before the first seed:

- [ ] `git pull` on `main`, at the Dec 7 cut-off SHA. Record it in `REPORT.md`. `git status` clean (otherwise `config.json` records `-dirty`).
- [ ] `config/estimates.json` is still `"version": "v1"`.
- [ ] The autoscaler block in `p9-best.tfvars` is uncommented (7.2 merged) or left commented (`fixed`), and `docs/p9-best.md` section 1 says which.
- [ ] `aws sts get-caller-identity` shows `assumed-role/voclabs/` in the **same account as p1-base** (`148831131433`, `gc-anton`). Never the default personal credentials.
- [ ] The lab session has at least 3.5 hours left for three seeds (p1-base took 23:07 → 02:08 for three).
- [ ] `terraform -chdir=terraform apply -var-file=p9-best.tfvars`. `terraform output knobs` matches the table above.
- [ ] Full catalog staged in the bucket, including `p1`, `p2`, `p4`, `p6` (`tools/stage_datasets.py`); `run.py` checks the catalog rows, not that the objects exist.
- [ ] Post the start in `#runs`.

Between seeds: queues and DLQs empty (pre-flight refuses otherwise; purge only if a seed ended INCOMPLETE and say so in REPORT.md, as p1-base did), autoscaler back at its minimum.

### Commands

The harness is `scripts/run.sh` = `tools/run.py`. p1-base ran with `--drain-s 900` (REPORT.md run notes: "`p9-best` must use the same value"):

```sh
cp docs/p9-best.tfvars terraform/p9-best.tfvars
terraform -chdir=terraform apply -var-file=p9-best.tfvars

scripts/run.sh p9 p9-best-anton-s11 traces/fail-s11.csv terraform/p9-best.tfvars --drain-s 900
scripts/run.sh p9 p9-best-anton-s22 traces/fail-s22.csv terraform/p9-best.tfvars --drain-s 900
scripts/run.sh p9 p9-best-anton-s33 traces/fail-s33.csv terraform/p9-best.tfvars --drain-s 900
# Windows without WSL: .venv\Scripts\python tools\run.py p9 p9-best-anton-s11 traces\fail-s11.csv terraform\p9-best.tfvars --drain-s 900
```

Each run ends with `tools/cost.py` appending its `results/costs.csv` row. Then the table rows, the CDFs and the pairwise check:

```sh
python tools/analyze.py results/p9/p9-best-anton-s11 results/p9/p9-best-anton-s22 results/p9/p9-best-anton-s33
python tools/analyze.py --compare results/p1/p1-base-anton-s11 results/p9/p9-best-anton-s11   # and s22, s33
```

`--compare` exits 2 if the two runs come from different accounts or seeds. Fill the `p9-best (after)` row in REPORT.md as medians with min–max, the same way as the `before` row.

**The chart** (one figure, seven panels or grouped bars, before vs after, median with min–max whiskers): small-job p95, large-job p95, duplicates, incorrect outputs, healthy jobs failed, GB/h, $/GB. `analyze.py` prints these columns but draws only per-run CDFs; the bar chart needs a small addition to `analyze.py` (or a notebook), not in this PR. Large p95 at baseline rests on 1–3 finished large jobs per run; say so on the chart.

### Cost

From `results/costs.csv`, p1-base cost $0.29, $0.23 and $0.23 (4.1–5.1 task-hours, 13–17 GB-hours each), $0.75 for the three; each row runs from the end of the previous row, so the first one includes the deploy.

p9-best uses the same shape at most, so it costs **at most about the same: ≤ $0.30 per seed, ≤ $0.90 for three**. It may cost less: p1-base always ran to the 900 s drain limit because poison never left, while p9-best can end as soon as every job is terminal (unless R1 or R6 hold it to the limit), and an autoscaler at its minimum bills fewer task-hours. `run.py` estimates each run before starting and refuses past $17 per account; `gc-anton` had spent $0.85 as of Dec 5. If the pair has to move account, add ≈ $0.75 for rerunning p1-base there.

### Teardown

After the last seed, the same sitting:

```sh
terraform -chdir=terraform destroy -var-file=p9-best.tfvars
python tools/cost.py --open-stacks --prefix gc-anton      # must print: nothing running
```

Then post the teardown in `#runs`, commit `results/p9/p9-best-anton-s*/`, the three `results/costs.csv` rows and `results/figures/p9-best-*.png`, and fill REPORT.md. Results folders are never edited; a rerun gets a new name (e.g. `p9-best-r2-anton-s11`).

## 3. Go / no-go for Dec 7

Go if all of these hold on Dec 7:

- [x] **Account.** (Dec 6: voclabs session in `148831131433`.) Anton's Learner Lab is back on with a voclabs session, **or** the team has agreed to move the pair to a teammate's account and rerun p1-base there (R4).
- [ ] **Core set on main**, which is true already: 3.1, 3.2, 3.3, 3.4 (#85), 4.1, 4.2. CI green on the cut-off SHA. `terraform test` passes, including `p9best.tftest.hcl`.
- [x] **DLQ 5 smoke.** (Passed Dec 6, see "Smoke results" below.) One short chaos-on run at `DLQ_MAX_RECEIVES=5` (seed 11 trace, a few minutes, not a recorded run) before the first recorded seed. Phase 3 says `5` is untested and `3` dead-lettered 2 healthy jobs (REPORT.md 3.6). Pass: `jobs-dlq` stays at 0. If it doesn't, decide R1 before going on.
- [x] **Scale-in protection under `LabRole`.** (Confirmed Dec 6, see "Smoke results" below.) Confirm `ecs:UpdateTaskProtection` succeeds from a running worker under `drain`: a worker log line or `aws ecs get-task-protection` on a busy task during the smoke above shows `protectionEnabled true`. Samuel's 3e run only showed no `scale-in protection on failed` line, which doesn't prove it worked; decision 003 check 3 tested it from the CLI only.
- [ ] **Local dry run** of the cut-off SHA's knobs on Compose. `results/local-p9best-1` predates #82, #83 and #85 (see section 4): it ran `SHUTDOWN_MODE=ignore`. Redo it with `drain` if time allows, and again if 7.2 merges.
- [x] **Scaler decided** in section 1 (`fixed`, Dec 6): `backlog-work` (7.2 merged and locally checked, `scaler_max = 4`) or `fixed`. Nothing merged after Dec 7 goes in.
- [ ] **DEAD_LETTERED decided** (R1): either fixed on main, or accepted with DLQ 5 and the reasoning below.
- [x] **Autoscaler** (not in p9-best; smoked anyway on Dec 6, see below). If it were in: one short AWS smoke shows it scales out and back to its minimum within the 4-task cap, before the first recorded seed (R3). It can be the same smoke as the DLQ one.
- [ ] REPORT.md has a locked **p9-best prediction** with the cut-off SHA, written before the first run, as p1-base did.

### Smoke results (Dec 6, `gc-anton`, not recorded runs)

- **DLQ 5** (`results/p9/p9-smoke-dlq5-anton-s11`, `traces/p9-smoke-s11.csv`: the rows of `fail-s11` from 600 s on, shifted to 0; 59 jobs, 6 `crash_at`, P1, P6; `--drain-s 600`). Every DLQ was 0 visible and 0 in flight in every `queues.csv` sample, across 6 chaos task stops. Attempts per job: 40 × 1, 17 × 2, 2 × 3. 0 duplicates. P1 ended `FAILED` after 1 attempt. The run ended INCOMPLETE: two full-California jobs were on attempt 2 when the drain ended (R6) and SUCCEEDED a few minutes later.
- **Scale-in protection.** One `aws ecs get-task-protection` reading during that run (02:41:48 UTC): the task running the two California jobs had `protectionEnabled true`, the three idle tasks `false`. The worker logs had no line containing "protection". In the autoscaler smoke, three scale-ins stopped only idle tasks and the task left was the busy one.
- **Autoscaler** (`results/p7/p7-smoke-work-anton-s11`, branch `feat/7.2-autoscaler` at `6f0300e`, `backlog-work`, min 1, max 4, `out=60,in=180,band=0.1`, drain 300 s). `ecs:UpdateService` works under `LabRole`. 4 workers, the API and the autoscaler (4.75 vCPU) ran with no capacity error. `cloudwatch:GetMetricData` (the `cpu` and `memory` signals) was not checked.

No-go → run p9-best with the merged core set only and report the missing mechanisms as not measured, rather than slipping past Dec 9 (the report is due Dec 14).

### Open risks

**R1. Nothing sets `DEAD_LETTERED`.** When SQS moves a message to the DLQ, its job record stays `QUEUED` or `RUNNING`. This has happened on AWS: in Phase 3 run 3c (`p3-dlq-classify-samuel-s11`, `DLQ_MAX_RECEIVES=3`), two healthy `ca-3m` jobs were killed by chaos on 3 attempts in a row and still show `RUNNING` (epoch 3) in `jobs.csv`, while `queues.csv` shows `jobs-dlq` at depth 2 from 20:05:38 UTC to the end (REPORT.md 3c note; the DLQ messages were not read). `run.py` waits for every job to be terminal (`SUCCEEDED`, `FAILED`, `DEAD_LETTERED`, `REJECTED`), so with DLQ 5 a dead-lettered job means the run waits out `--drain-s 900`, ends **INCOMPLETE (exit 3)**, and `verify.json` has `complete: false` with the job under `unfinished` (and so `passed: false`). The analyzer's "healthy jobs failed" only counts `FAILED` or `DEAD_LETTERED`, so it misses these jobs (it reported 0 for 3c). The next seed's pre-flight also refuses while the DLQ is not empty. At `5`, a job needs five lost receives; on T-fail a lost receive is a crash on its task (crash chaos fires on epoch 1 only, but neighbours lose their attempt on every crash), and the 3c jobs reached 3 on a trace with 6 crash jobs, so 5 is unlikely, not impossible. Options, best first: (a) merge a small fix by Dec 7 (a DLQ reader, or the worker marking `DEAD_LETTERED` when `ApproximateReceiveCount` reaches the limit) and run it locally; (b) keep DLQ 5, check `jobs-dlq` after each seed, and explain any INCOMPLETE seed in REPORT.md; (c) DLQ off (`0`), which costs nothing on T-fail since `gdal` already ends the poison jobs, but drops a mechanism from "best". p1-base itself ended INCOMPLETE on all three seeds, so an INCOMPLETE p9-best seed is still a comparable row, but a complete one is the headline.

**R2. Resolved: 3.4 (`SHUTDOWN_MODE=drain`) is merged (#85).** Terraform on main plans `drain` and sets `stopTimeout` to 120 s. 3e measured one drained task (REPORT.md 3e). What is left is the scale-in protection check in the go/no-go list.

**R3. The autoscaler is untested on AWS.** 7.1 (#83) is merged; 7.2 is on `feat/7.2-autoscaler`, not on main; 7.3 (its runs) hasn't started. If 7.2 merges, the first AWS run of `backlog-work` would be the headline. Mitigation: the short smoke in the go/no-go list, `scaler_max = 4`, and the fixed-size fallback.

**R4. Account availability.** Anton's Learner Lab is off, and his default AWS credentials are a personal account: **never run there**. `run.py` refuses any caller that is not `assumed-role/voclabs/`, and terraform's own check fails `plan`. A before/after pair must share an account (`analyze.py --compare` refuses otherwise; GB/h and $/GB depend on the account's Fargate placement). If Anton's lab isn't back by Dec 7:
- Run both halves in a teammate's account: `p1-base-<owner>-s{11,22,33}` (baseline tfvars: all defaults, `chaos_enabled = "1"`, same `--drain-s 900`, at the same git SHA as p9-best so only knobs differ) and `p9-best-<owner>-s{11,22,33}`. Six runs, about 6 hours with deploys, so two lab sessions, about $1.70 in total. The existing `p1-base-anton` rows stay in REPORT.md as the original baseline.
- Note: rerunning p1-base on the newer SHA is not a pure baseline either: its knobs are baseline, but the code paths around them have moved (e.g. claim fences now refuse `FAILED` jobs in every mode, decision 006). Say so in the report.

**R5. Settled for split pools; small-first under overload is unmeasured.** Phase 4 measured what this risk asked: `split` 2+2 was worst for large jobs (mean +20%, p95 +26% vs FCFS), so p9-best uses `shared` with `small-first` (REPORT.md 4.4). What Phase 4 did not test: it ran at ρ ≈ 0.7 with one job per task, no chaos and `fixed-12h`. T-fail runs above capacity at 4 vCPU (R6), and `small-first` reads `jobs-large` only when `jobs-small` came back empty (`worker/internal/loop/policy.go`). Under a standing small-job backlog, large jobs can wait until arrivals stop. Expect small p95 to improve and large p95 to rest on even fewer finished large jobs than at baseline; put that in the prediction.

**R6. T-fail is overloaded at 4 vCPU.** The traces offer 115–165 GB/h; p1-base converted ≈ 50 GB/h, partly because duplicates wasted capacity. Removing duplicates should raise GB/h a lot, but if the system still can't keep up, some jobs will still be queued when the 900 s drain ends, and p9-best ends INCOMPLETE for that reason too. Phase 3 points that way: all six Phase 3 runs on `fail-s11` ended INCOMPLETE with 2–4 jobs unfinished, even with 0 duplicates (REPORT.md Phase 3 record). That is a real result (same trace, same budget), but small and large p95 then only count finished jobs, as at baseline.

**R7. mem-budget has no CPU cap.** Measured now: in 3d it ran up to 10 finished attempts at once on one 1-vCPU task (`results/p3/p3-concurrency-membudget-samuel-s11/attempts.csv`). That is why p9-best keeps `fixed-4`. Revisit only if a trace makes memory or disk bind.

**R8. The heartbeat lease slows crash recovery.** Found in the local dry run (section 4): jobs that lose an attempt to a crash come back after the 60 s lease, not 30 s. On AWS, REPORT.md 3.6 measured a median restart delay of 40 s (14–180 s) for 42 lost attempts under `heartbeat`, against 61 s (8–498 s) for the 13 that `fixed-30s` restarted after a delay (the rest were covered by a duplicate or never restarted). It will show in the small-job tail. Expect it in the prediction.

**R9. P6 fails verify on seed 11.** verify has no expected feature count for P6, so any run with a P6 job reports `known_input` and exits 1. `p1-base-anton-s11` has it too (1 of its 25 incorrect outputs), and so does every Phase 3 run. Count it the same in both rows, or subtract it from both and say so.

## 4. Local dry run (rule: every run type once on Compose first)

`docs/decisions/001-local-emulator.md`: every run type runs once against Docker Compose before AWS. Done on Dec 5 at `e4dbd74`, before #82, #83 and #85 merged: [`results/local-p9best-1/`](../results/local-p9best-1/notes.md) (`traces/local-fail-s11.csv`, 430 jobs, 25 crashes, against `results/local-fail-s11/` at baseline).

What it ran, against today's p9-best: `heartbeat`, `fenced`, `gdal`, `by-size`, `small-first` on one shared worker, `fixed-4` (all the same as p9-best now); `SHUTDOWN_MODE=ignore` (p9-best: `drain`, not on main then); `UPLOAD_MODE=proxy-buffer` (inert); no DLQ (Terraform-only).

- **Complete:** every job terminal 71 s after the replay ended (baseline: INCOMPLETE, P1 looping for 19 attempts). P1 ended `FAILED` in one attempt. 429 SUCCEEDED, 0 duplicates, 0 healthy jobs failed.
- **verify:** only the two P6 `known_input` failures, the same as at baseline (R9).
- **Small p95 63 s vs 31 s at baseline:** the 60 s heartbeat lease doubled crash recovery (R8).
- Not covered locally: the DLQ (Terraform-only), `drain` and scale-in protection (ECS only), and long jobs (all local datasets are small, so every job went to `jobs-small` and neither the lease, fenced commit nor small-first's effect on large jobs was tested). Redo the dry run with `drain` if time allows, and if 7.2 merges.
