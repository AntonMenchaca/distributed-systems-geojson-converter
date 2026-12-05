# p9-best: the headline run (step 9.1-C)

Status: **draft for the Dec 7 cut-off** · Written: 2026-12-05 against `origin/main` `e4dbd74` · Owner: Anton

The headline result is one before/after pair on the same trace and the same account:

- **before:** `p1-base-anton-s{11,22,33}`, every knob at its baseline, already in `results/p1/` (run 2026-11-29/30 in `gc-anton`, git `8f41dac`).
- **after:** `p9-best-anton-s{11,22,33}`, every knob at its best setting, in `results/p9/`.

Both rows go in the master table in [`REPORT.md`](../REPORT.md) (the `p9-best (after)` row is already there, empty), plus one chart. Both report cost. The autoscaled run's maximum stays within the baseline's worker budget of 4 vCPU and 16 GB.

**Cut-off proposal:** p9-best uses what is merged to `main` by **Dec 7**, and runs **Dec 8–9**. The run config is [`p9-best.tfvars`](p9-best.tfvars): values for everything merged today, and commented placeholders for the rest.

## 1. Knob table

Status is as of Dec 5. "Merged" means on `origin/main`. "Fallback" is the value used if the PR is not merged by Dec 7.

| Knob | p1-base | p9-best (proposed) | Status (Dec 5) | Fallback if not merged by Dec 7 | Evidence | Choice rests on |
|------|---------|--------------------|----------------|------------------------|----------|-----------------|
| `LEASE_MODE` | `fixed-30s` | `heartbeat` | merged (3.1, PR #72) | — | p1-base: 20–33 jobs per run converted more than once, because work outran the 30 s visibility (REPORT.md, p1-base Compare 1). `results/local-heartbeat-test-{1,2}/` (local only). | **Data** for the problem (p1-base). The fix is local-checked only; no `p3-*` AWS run yet (3.5 not run). |
| `COMMIT_MODE` | `blind` | `fenced` | merged (3.2, PR #77) | — | p1-base: 23–35 incorrect outputs per run, `status_regression` and 4–8 `mixed_attempt` (Compare 6). `results/local-fenced-1/verify.json`. | **Data** for the problem; fix local-checked only. |
| `ERROR_CLASSIFY` | `off` | `gdal` | merged (3.3, PR #78) | — | p1-base: every P1/P2/P4 job still RUNNING at the end (Compare 4). `docs/decisions/006-permanent-errors.md` (GDAL messages per poison file; `results/local-p1-check/`: P1 → `FAILED` in one attempt). | **Data** (decision 006 measured each rule on the real files). |
| `DLQ_MAX_RECEIVES` | `0` | `5` | merged (3.3, PR #78) | — | knobs.md: "`3`, then `5` once permanent errors are handled". With `ERROR_CLASSIFY=gdal` the poison files end `FAILED` on their first attempt, so the DLQ only catches transient loops (crash neighbours, lost leases). | **Prediction.** Nothing on T-fail should reach 5 receives (`crash_at` fires on epoch 1 only), so the DLQ should stay empty. See risk R1: anything it does catch leaves the run INCOMPLETE. |
| `QUEUE_LAYOUT` | `single` | `by-size` | merged (4.1) | — | p1-base: small p95 835–1335 s behind large jobs and duplicates (Compare 3). `results/local-4-1/` (routing check). | Data for the problem; routing local-checked. Required by `split`. |
| `POOL_LAYOUT` | `shared` | `split`, 2 small + 2 large | merged (4.2) | — | Phase 4 runs (PR #81, draft, `origin/feat/4.3-phase4-runs`) have only `p4-shared-fcfs` so far (`-ikwo-s11`, `-r2-ikwo-s{11,22,33}`). **No split or small-first run yet.** Phase 4's own locked prediction says split pools hurt large jobs (large turnaround ~797 s vs ~357 s FCFS at ρ 0.7, large pool ρ ≈ 0.87) and small-first isolates small jobs about as well. | **Prediction, and the plan.** If `p4-split-r2` and `p4-shared-small-first-r2` land by Dec 7, pick the winner on small p95 *and* large p95: `small-first` would mean `queue_layout=by-size`, `pool_layout=shared`, `sched_policy=small-first`. Split stays the default because the autoscaler (7.2) can size each pool on its own backlog. |
| `SCHED_POLICY` | `fcfs` | `fcfs` | merged (4.2) | — | knobs.md: split pools read one queue each, so `fcfs` is the only legal value with `split` (terraform refuses others). | Rule, not a choice. `small-first` only if the shared-pool option above wins. |
| `UPLOAD_MODE` | `proxy-buffer` | `presigned` | merged (5.1, PR #76) | — | `results/local-5-1/uploads.txt` (local). No Phase 5a AWS run. | **Inert on T-fail:** Locust submits catalog `dataset_id`s and never uploads, so this cannot move any column. Set for completeness; `proxy-buffer` gives the same numbers. |
| `ADMISSION` | `off` | `validate` | not built (5.2 not started); terraform refuses anything but `off` | `off` | None. | **Prediction.** T-fail has no P5 (oversized) rows, so `validate` should reject nothing; `backlog` would `429` jobs during overload and change the jobs count, which breaks the like-for-like row, so it is not proposed without data. |
| `WORKER_CONCURRENCY` | `fixed-4` | `mem-budget` if PR #82 is merged, else `fixed-4` | open PR #82 (6.1) | `fixed-4` | `origin/feat/6.1-mem-budget:results/local-membudget-{1,2}/` (functional: the budget caps concurrency at 2 on a 420 MB task). p1-base saw **no** disk-full or OOM (largest attempt 4.5 GB disk, 0.7 GB RSS; Compare 2). p2: full CA needs 7.4 GB disk (shp), FL 4.4 GB. No 6.2 run. | **Prediction.** The case for it: with split pools every FL and CA job lands on the 2 large tasks, so 4 FL shp copies (≈17.7 GB) plus the image can fill a 20 GB task, which p1-base never hit because its large jobs were spread over 4 tasks. The case against: mem-budget has **no job-count cap**. On a 1-vCPU small-pool task it would start about 50 small jobs at once (3840 MB budget / ≈70 MB each), all sharing one vCPU. Throughput is CPU-bound either way, but this is untested. Decide on Dec 7; if unsure, `fixed-4` keeps the CPU sharing p1-base already had. |
| `SHUTDOWN_MODE` | `ignore` | `drain` (`stop_timeout_s = 120`) | not merged: branch `feat/3.4-graceful-shutdown-and-scale-in-protection`, no PR; terraform on main refuses `drain` | `ignore` | `docs/decisions/003-learner-lab-limits.md` check 3: task scale-in protection works with `LabRole`. No run. | **Prediction.** Only matters when the autoscaler scales in (or ECS stops a task). With `SCALER=fixed` it is inert. With `backlog-work` and `ignore`, a scale-in kills jobs mid-run and they come back after the heartbeat lease expires (60 s): extra attempts, no wrong outputs (fenced commit). |
| `GDAL_PROFILE` | `defaults` | `defaults` | `tuned` not implemented (worker and terraform refuse it) | `defaults` | REPORT.md Phase 2 summary: `estimates.json` v1 was fitted, but no `tuned` profile was built; `gt1` is ~8× slower on gpkg. | Nothing to choose: `tuned` doesn't exist. `defaults` is the best measured profile. |
| `SHP_LIMIT_MODE` | `none` | `none` | only `none` implemented | `none` | p2-limits: CA and FL shapefiles succeeded; out÷in ≈ 0.29 keeps `.shp`/`.dbf` far under 2 GB. | **Data:** the limit never binds on this catalog. |
| `SCALER` | `fixed` | `backlog-work` | 7.1 counter open (PR #83); 7.2 in progress; terraform on main refuses anything but `fixed` | `fixed` | None on AWS. 7.1 adds the per-pool queued-work counter that `backlog-work` reads. | **Prediction.** Untested on AWS (risk R3). Max bound: section 3. |
| `SCALER_COOLDOWN` | `none` | `out=60,in=180,band=<from 7.3>` | not built (7.2) | `none` | None (7.3 not run). | **Prediction.** If 7.3 has not measured `band`, use the knobs.md default with `band=0.2` and say so. |
| `WORKER_IMAGE` | `gdal-full` | `gdal-slim` (proposed; team to confirm) | merged (both images build) | `gdal-full` | `docs/decisions/002-gdal-image.md`: alpine-small starts in 14 s vs 48 s, 46 MiB vs 1201 MiB compressed (measured on AWS). The Compose worker already uses gdal-slim, so every local check (decision 006, local runs) ran on it. Phase 2 profiling ran on `gdal-full`. | **Data** for start-up; **no data** for convert speed on alpine on AWS. It helps T-fail directly: each `crash_at` kills a task and ECS starts a replacement, and with an autoscaler every scale-out pays the image pull. If the team wants zero unmeasured changes, keep `gdal-full`. |
| `TASK_SHAPE` | `4x1-4-20gb` | `4x1-4-20gb` (2 small + 2 large) | — | — | Constraint: same 4 vCPU / 16 GB budget as p1-base. | A variable, not a fix. Kept so the pair compares mechanisms, not hardware. |
| `INPUT_MODE` | `download` | `download` | `stream` not implemented | `download` | p2-stream refused at pre-flight. | Nothing to choose. |
| `SPLIT_K`, `SPECULATE` | `1`, `off` | `1`, `off` | not implemented | `1`, `off` | — | Nothing to choose. |

Not knobs, but part of the run: `CHAOS_ENABLED=1` (as in p1-base: T-fail's `crash_at` rows need it), and `config/estimates.json` **v1** (p1-base's `estimates_version`). If someone refits estimates before Dec 8, p9-best must still run with v1, or the size classes and the routing differ from the trace's.

### Summary: what p9-best is, depending on Dec 7

| | Merged today (Dec 5) | Added if merged by Dec 7 |
|---|---|---|
| Correctness | `heartbeat`, `fenced`, `gdal`, DLQ `5` | — |
| Queues | `by-size`, `split` 2+2, `fcfs` | (or `small-first` on a shared pool, if Phase 4 data says so) |
| Resources | `fixed-4`, 4 × (1 vCPU, 4 GB, 20 GB) | `mem-budget` (#82) |
| Elasticity | `fixed` | `backlog-work` + cooldown (7.1 #83 + 7.2), `drain` (3.4) |
| Inert / no change | `presigned`, `defaults`, `none`, `download`, `off` | `validate` (5.2) |

If 7.2 is not merged, p9-best is a **fixed-size** run: the "autoscaled" part of the headline is then missing and the report must say so; the rest of the comparison still stands.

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

- Workers: 4 tasks of 1 vCPU, 4 GB, 20 GB disk (`TASK_SHAPE=4x1-4-20gb`), split 2 small + 2 large. Same as p1-base. The API task (0.5 vCPU, 1 GB) is outside the budget in both runs.
- Autoscaler (if 7.2 is merged): the **maximum** total worker count across both pools is 4 tasks, so at most 4 vCPU and 16 GB at any time. A minimum of 1 per pool keeps each queue served. If 7.2 can only bound each pool separately, use small 1–2 and large 1–2: the autoscaler can then only scale in (and save cost), never move capacity between pools. A shared cap (small + large ≤ 4, each ≥ 1) is what makes split pools worth it; ask the 7.2 author which one it implements.
- `tools/run.py` pre-flight refuses the run unless every autoscaled service is at its minimum when the run starts, so each seed starts from the minimum, not from 4.

### Configuration

[`docs/p9-best.tfvars`](p9-best.tfvars) is the run config in the harness's format: `tools/run.py` reads `name = value` lines from the tfvars the stack was deployed with and refuses if any differs from `terraform output knobs`. Git ignores `*.tfvars` under `terraform/`, so the shared copy lives in `docs/`; copy it to `terraform/p9-best.tfvars` before applying. Pending knobs are commented out: `run.py` refuses a variable `terraform/` does not declare, and `terraform plan` refuses a value that isn't built yet, so uncomment each one only after its PR is merged.

p1-base's tfvars was not committed. Its `config.json` knobs are every baseline value with `chaos_enabled = "1"` and `prefix = "gc-anton"`; that is what to write if p1-base has to be rerun (risk R4).

### Pre-flight checklist

There is no `tools/preflight.py`; the pre-flight is built into `tools/run.py` (step 1 of its docstring) and refuses with exit 2 when any check fails. It checks: a new, well-formed run name; every trace dataset in `datasets/datasets.csv`; API healthy; every queue **and DLQ** empty; no jobs already under the run id; the caller is `assumed-role/voclabs/` (a Learner Lab session; it refuses personal credentials); the session outlasts trace + drain + 10 min; the tfvars matches what is deployed and declares nothing unknown; every service running = desired and any autoscaler at its minimum; this account's `costs.csv` rows plus the estimate stay under $17.

By hand, before the first seed:

- [ ] `git pull` on `main`, at the Dec 7 cut-off SHA. Record it in `REPORT.md`. `git status` clean (otherwise `config.json` records `-dirty`).
- [ ] `config/estimates.json` is still `"version": "v1"`.
- [ ] Every pending knob in `p9-best.tfvars` is either uncommented (merged) or left at its fallback, and `docs/p9-best.md` section 1 says which.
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

p9-best uses the same shape at most, so it costs **at most about the same: ≤ $0.30 per seed, ≤ $0.90 for three**. It may cost less: p1-base always ran to the 900 s drain limit because poison never left, while p9-best should end as soon as every job is terminal, and an autoscaler at its minimum bills fewer task-hours. `run.py` estimates each run before starting and refuses past $17 per account; `gc-anton` has spent $0.85 so far. If the pair has to move account, add ≈ $0.75 for rerunning p1-base there.

### Teardown

After the last seed, the same sitting:

```sh
terraform -chdir=terraform destroy -var-file=p9-best.tfvars
python tools/cost.py --open-stacks --prefix gc-anton      # must print: nothing running
```

Then post the teardown in `#runs`, commit `results/p9/p9-best-anton-s*/`, the three `results/costs.csv` rows and `results/figures/p9-best-*.png`, and fill REPORT.md. Results folders are never edited; a rerun gets a new name (e.g. `p9-best-r2-anton-s11`).

## 3. Go / no-go for Dec 7

Go if all of these hold on Dec 7:

- [ ] **Account.** Anton's Learner Lab is back on with a voclabs session, **or** the team has agreed to move the pair to a teammate's account and rerun p1-base there (R4).
- [ ] **Core set on main**, which is true already: 3.1, 3.2, 3.3, 4.1, 4.2. CI green on the cut-off SHA.
- [ ] **Local dry run** of the cut-off SHA's p9-best knobs on Compose passes (section 4 did this for today's merged set; redo it if #82, 3.4 or 7.2 merge).
- [ ] **Decision on each pending knob** recorded in section 1: in (merged and locally checked) or out (fallback). Nothing merged after Dec 7 goes in.
- [ ] **DEAD_LETTERED decided** (R1): either fixed on main, or accepted with DLQ 5 and the reasoning below.
- [ ] **Autoscaler** (if in): one short AWS smoke (a few minutes, seed 11 trace, not a recorded run) shows it scales out and back to its minimum within the 4-task cap, before the first recorded seed (R3).
- [ ] REPORT.md has a locked **p9-best prediction** with the cut-off SHA, written before the first run, as p1-base did.

No-go → run p9-best with the merged core set only and report the missing mechanisms as not measured, rather than slipping past Dec 9 (the report is due Dec 14).

### Open risks

**R1. Nothing sets `DEAD_LETTERED`.** When SQS moves a message to the DLQ, its job record stays `QUEUED` or `RUNNING`. `run.py` waits for every job to be terminal (`SUCCEEDED`, `FAILED`, `DEAD_LETTERED`, `REJECTED`), so one dead-lettered job means the run waits out `--drain-s 900`, ends **INCOMPLETE (exit 3)**, and `verify.json` has `complete: false` with the job under `unfinished` (and so `passed: false`). `analyze.py` counts `DEAD_LETTERED` as failed, but the job will show its stale status instead, so it lands in neither failed nor succeeded. The next seed's pre-flight also refuses while the DLQ is not empty. With `ERROR_CLASSIFY=gdal` the poison files never reach the DLQ (they end `FAILED` on the first attempt), crash chaos fires on epoch 1 only, and heartbeat renewals don't count as receives, so on T-fail a job reaching 5 receives needs four crashes or lost leases on its own attempts: unlikely, not impossible. Options, best first: (a) merge a small fix by Dec 7 (a DLQ reader, or the worker marking `DEAD_LETTERED` when `ApproximateReceiveCount` reaches the limit) and run it locally; (b) keep DLQ 5 and accept that a seed may end INCOMPLETE, explained in REPORT.md; (c) DLQ off (`0`), which costs nothing on T-fail since `gdal` already ends the poison jobs, but drops a mechanism from "best". p1-base itself ended INCOMPLETE on all three seeds, so an INCOMPLETE p9-best seed is still a comparable row, but a complete one is the headline.

**R2. 3.4 (`SHUTDOWN_MODE=drain`) is not merged and has no PR.** On main, terraform refuses `drain`. It only matters with an autoscaler that scales in. If 7.2 merges and 3.4 does not, scale-in kills running jobs: with heartbeat leases and fenced commits that costs extra attempts and latency, not wrong outputs. Either merge 3.4 by Dec 7 or keep the autoscaler's scale-in conservative (the `in=180` cooldown).

**R3. The autoscaler is untested on AWS.** 7.1 (#83) is open, 7.2 is in progress and 7.3 (its runs) hasn't started. The first AWS run of `backlog-work` would then be the headline. Mitigation: the short smoke in the go/no-go list, and the fixed-size fallback. Also confirm the scale-in-protection call from a running task (decision 003 left that to the first drain run).

**R4. Account availability.** Anton's Learner Lab is off, and his default AWS credentials are a personal account: **never run there**. `run.py` refuses any caller that is not `assumed-role/voclabs/`, and terraform's own check fails `plan`. A before/after pair must share an account (`analyze.py --compare` refuses otherwise; GB/h and $/GB depend on the account's Fargate placement). If Anton's lab isn't back by Dec 7:
- Run both halves in a teammate's account: `p1-base-<owner>-s{11,22,33}` (baseline tfvars: all defaults, `chaos_enabled = "1"`, same `--drain-s 900`, at the same git SHA as p9-best so only knobs differ) and `p9-best-<owner>-s{11,22,33}`. Six runs, about 6 hours with deploys, so two lab sessions, about $1.70 in total. The existing `p1-base-anton` rows stay in REPORT.md as the original baseline.
- Note: rerunning p1-base on the newer SHA is not a pure baseline either: its knobs are baseline, but the code paths around them have moved (e.g. claim fences now refuse `FAILED` jobs in every mode, decision 006). Say so in the report.

**R5. Split pools may lose on large jobs.** Phase 4's prediction (~797 s large turnaround split vs ~357 s FCFS at ρ 0.7) says split pools trade large-job latency for small-job latency, and T-fail runs hotter than ρ 0.7 in practice (p1-base Compare 3; Phase 4's revision found whole-job time 1.8× the v1 conversion prediction). Without an autoscaler that moves capacity, `split` 2+2 could make large p95 worse than p1-base. If Phase 4 has `p4-split-r2` and `p4-shared-small-first-r2` by Dec 7, choose on data.

**R6. T-fail is overloaded at 4 vCPU.** The traces offer 115–165 GB/h; p1-base converted ≈ 50 GB/h, partly because duplicates wasted capacity. Removing duplicates should raise GB/h a lot, but if the system still can't keep up, some jobs will still be queued when the 900 s drain ends, and p9-best ends INCOMPLETE for that reason too. That is a real result (same trace, same budget), but small and large p95 then only count finished jobs, as at baseline.

**R7. mem-budget has no CPU cap** (section 1). If #82 merges, check its behaviour on the local dry run (peak concurrent jobs per task) before choosing it.

**R8. The heartbeat lease slows crash recovery.** Found in the local dry run (section 4): jobs that lose an attempt to a crash come back after the 60 s lease, not 30 s, so their turnaround doubles. On T-fail (4–6 crashes, each taking up to 3 neighbours) this adds about 30 s to 15–25 jobs. It should be small next to the duplicates it removes, but it will show in the small-job tail. Expect it in the prediction.

**R9. P6 fails verify on seed 11.** verify has no expected feature count for P6, so any run with a P6 job reports `known_input` and exits 1. `p1-base-anton-s11` has it too (1 of its 25 incorrect outputs). Count it the same in both rows, or subtract it from both and say so.

## 4. Local dry run (rule: every run type once on Compose first)

`docs/decisions/001-local-emulator.md`: every run type runs once against Docker Compose before AWS. Done on Dec 5 for the knobs merged today: [`results/local-p9best-1/`](../results/local-p9best-1/notes.md) (`traces/local-fail-s11.csv`, 430 jobs, 25 crashes, against `results/local-fail-s11/` at baseline).

- **Complete:** every job terminal 71 s after the replay ended (baseline: INCOMPLETE, P1 looping for 19 attempts). P1 ended `FAILED` in one attempt. 429 SUCCEEDED, 0 duplicates, 0 healthy jobs failed.
- **verify:** only the two P6 `known_input` failures, the same as at baseline (R9).
- **Small p95 63 s vs 31 s at baseline:** the 60 s heartbeat lease doubled crash recovery (R8).
- Not covered locally: split pools and the DLQ (Terraform-only), and long jobs (all local datasets are small), so neither the lease nor fenced commit was tested against work that outlasts 30 s. Redo the dry run if #82, 3.4 or 7.2 merge before the cut-off.
