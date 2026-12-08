# local-p9best-1: p9-best's merged-today knobs on Compose (step 9.1-C)

Date: 2026-12-05 · git `e4dbd74` (origin/main) · run by `tools/run.py` (local), so every file here is the harness's own output.

The local-first check for `p9-best` (decision 001), with the knobs merged to `main` on Dec 5. Compare with `results/local-fail-s11/`, the same trace with every knob at baseline (2026-11-29).

## Setup

- Trace: `traces/local-fail-s11.csv` (430 jobs over 5 min at 1.5/s, 25 `crash_at 0.5` jobs, poison P1 ×1 and P6 ×2; the local catalog has no P2/P4). `--drain-s 300`, as `local-fail-s11`.
- Knobs (`config.json`): `LEASE_MODE=heartbeat`, `COMMIT_MODE=fenced`, `ERROR_CLASSIFY=gdal`, `QUEUE_LAYOUT=by-size`, `SCHED_POLICY=small-first`, `WORKER_CONCURRENCY=fixed-4`, rest at baseline. `CHAOS_ENABLED=1`.
- What differs from the AWS p9-best, because Compose can't do it:
  - **`POOL_LAYOUT=split` is Terraform-only.** Compose has one worker service, so `small-first` on a shared worker stands in for it (knobs.md: `by-size` with one worker needs `small-first` or `weighted-3:1`). Every local dataset is small at the v1 threshold, so all jobs went to `jobs-small` anyway; this checks the by-size path, not pool isolation.
  - **`DLQ_MAX_RECEIVES` is Terraform-only**; the local queues have no DLQ.
  - `UPLOAD_MODE` stayed `proxy-buffer` (inert: the trace never uploads). `mem-budget`, `drain`, `backlog-work` are not on main.
- Stack: a separate Compose project (`gcp9`) on ports 18080/14566/18000, so the long-running stack from the main checkout was left alone. `tools/run.py` was called through a 30-line wrapper that only changes those three local endpoints; nothing in the repo was changed for the run. Only `dynamodb`, `localstack`, `api` and `worker` were started (no Prometheus/Grafana).

## Result

| | `local-fail-s11` (baseline) | `local-p9best-1` |
|---|---|---|
| Ended | INCOMPLETE: P1 still RUNNING after the 300 s drain (19 attempts) | **complete**: every job terminal 71 s after the replay ended |
| SUCCEEDED / FAILED | 429 / 0 (+1 RUNNING) | 429 / 1 (P1 → shp, `CONVERT_FAILED`, **1 attempt**) |
| Duplicates (finished_attempts > 1) | 0 | 0 |
| Small p95 / p99 turnaround (s) | 31.2 / 61.0 | 63.4 / 123.8 |
| Jobs with more than one attempt | 40 | 68 |
| Retried jobs' median turnaround (s) | 31.1 | 62.6 |
| Single-attempt jobs' p95 turnaround (s) | 1.8 | 3.9 |
| Worker restarts (crash_at) | 25 | 25 |
| verify | `known_input` ×2 (P6) | `known_input` ×2 (P6), otherwise clean |
| Healthy jobs failed | 0 | 0 |

`run.py` ended with "VERIFY FAILED" (exit status 1), only because of the two P6 jobs.

## What it shows

1. **Permanent errors end the run.** P1 failed once and was done; with baseline it looped until the drain limit. This is what lets p9-best end before `--drain-s` on AWS.
2. **The heartbeat lease doubles crash recovery.** Every `crash_at` kills the worker container and every job running beside it. Under `fixed-30s` those jobs came back after 30 s; under `heartbeat` the lease is 60 s, so they came back after about 60 s (retried median 31 s → 63 s). On this trace (25 crashes in 5 minutes, all jobs tiny) that doubles small p95 and p99. On AWS T-fail there are 4–6 crashes in 20 minutes and the baseline's 30 s lease cost far more through duplicates, so this should be small there, but it will show in the tail. It is the cost of the lease, not a bug: a dead worker's lease has to run out before anyone can safely take the job.
3. **More jobs needed a second attempt (68 vs 40)** with the same 25 crashes. Not explained by this run. A guess, not checked: with heartbeat leases each crash takes down 3 neighbours more often because the worker keeps all 4 slots busy; worth a look in `attempts.csv` if it matters.
4. **P6 fails verify in both runs (`known_input`).** P6 converts (decision 006), and verify has no expected feature count for it. AWS seed 11 has one P6 job, so `p9-best-*-s11` will report verify failed (exit 1) for this reason alone, exactly as `p1-base-anton-s11` did (its `known_input` ×1). Count it the same way in both rows.
5. No duplicates and no `status_regression` / `mixed_attempt` here, but the baseline had none locally either (one fast worker, 30 s is enough for every local job), so this run does not test fenced commit or the lease against long jobs. That needs AWS.
