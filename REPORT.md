# Phase 1 baseline (step 1.2-C)

Fill the **Prediction** before the first `p1-base-*` run, then leave it alone. Fill the master table and **Compare** from `results/p1/p1-base-anton-s{11,22,33}/` (`analyze.py`). AWS numbers only (`gc-anton`).

Locked at: 11/29/26 5:35pm · git SHA: 5dcd518

## p1-base

T-fail (`traces/fail-s{11,22,33}.csv`): 20 minutes of arrivals at ρ 0.7, `estimates.json` v1, then up to 30 minutes of drain. The traces have 110, 94 and 122 jobs and 55, 38 and 54 GB of input. Poison is 2% (1–2 jobs per trace: P1, P2, P4, P6) and `crash_at 0.5` is 5% (4–6 jobs). Every knob is at its baseline: 4 × (1 vCPU, 4 GB, 20 GB) workers with 4 jobs each, `LEASE_MODE=fixed-30s`, `COMMIT_MODE=blind`, `DLQ_MAX_RECEIVES=0`, `QUEUE_LAYOUT=single` with FCFS. `CHAOS_ENABLED=1`.

The large-class cutoff is 150 s (`--large-threshold-s 150`), not the 300 s default. Under v1 the slowest catalog job (CA → shp) predicts 203 s, so nothing reaches 300 s. At 150 s the large class is full California. Only shp has a medium dataset (FL, 122 s), so gpkg and fgdb medium draws fall back to small.

**Prediction:**

1. **Duplicates.** Every job predicted over 30 s outlives the SQS visibility and is received again while it is still running. That is 20–30 jobs per trace (AZ, CA-3m, FL, CA), plus jobs that slow down past 30 s because four of them share one vCPU. Each FL job (≈120 s) should run 4–5 copies at once and each CA job (≈170–200 s) 6–8. I expect 40–60% of the over-30 s jobs to have more than one attempt that converted to the end. Small jobs (median ≈4 s) should almost never duplicate.
2. **Disk-full and OOM.** One CA → shp copy needs ≈7.4 GB of disk and one CA → gpkg copy ≈6.3 GB, against 20 GB shared by four slots. Once 3 CA copies (or 5 FL copies) land on one task, the task runs out of disk. I expect disk-full attempt errors on every run that has a CA job, and none on runs without one. Memory (≈0.5–1.0 GB per large copy, 4 GB per task) should hold unless 4 large copies share a task, so OOM kills should be rare.
3. **Head-of-line blocking.** Duplicates of a large job fill most of the 16 slots for minutes at a time. Small jobs queue behind them under FCFS. Small p95 turnaround should be far above the ≈23 s small-job work p95: around 2–5 minutes on runs with CA jobs and under 1 minute otherwise. Large p95 should be 2–3× the predicted work because of the CPU sharing.
4. **Poison jobs never leave.** With no DLQ, every poison job fails and comes back every 30 s until the drain ends, so each run should end incomplete with 1–2 jobs unfinished (status RUNNING, about 30–60 failed attempts each). P6 (invalid UTF-8) may convert instead of failing; P1, P2 (shp) and P4 should loop.
5. **Crashes.** Each `crash_at` job kills its whole task (exit 137), so up to 3 healthy jobs running beside it lose their attempt too and come back after 30 s. ECS replaces the task in about 1–2 minutes, so the run is down to 3 workers for that time. Every crashed job should still succeed on a later attempt.
6. **Incorrect outputs.** Under blind commit a duplicate copy can upload after the winner and overwrite the shared key, and a copy that hits disk-full after another copy succeeded leaves a success that is not the last attempt. I expect `verify` to fail on every run with CA jobs, with a handful of `status_regression` failures and `mixed_attempt` failures on FL/CA shapefiles.
7. **Healthy jobs failed.** None will end FAILED, since nothing is permanent at baseline. The cost shows up as extra attempts (disk-full, crash neighbours) and latency instead.

## Master table

| Run | Jobs | Succeeded | Failed | Duplicates | Small p95 (s) | Large p95 (s) | GB/h | $/GB | Incorrect outputs | Healthy jobs failed |
|-----|------|-----------|--------|------------|---------------|---------------|------|------|-------------------|---------------------|
| p1-base (before) | 110 (94–122) | 85 (79–87) | 0 | 21 (20–33) | 1277 (835–1335) | 1134 (915–1591)* | 50.6 (50.2–50.6) | 0.008 (0.008–0.010) | 25 (23–35) | 0 |
| p9-best (after) | 110 (94–122) | 106 (93–116) | 1 (1–2) | 0 | 549 (297–939) | 1398 (927–1402)† | 82.6 (74.9–84.0) | 0.005 (0.005–0.006) | 0 (0–1) | 0 |

Medians over seeds 11, 22 and 33, with the range in brackets (`tools/analyze.py`). Latency counts SUCCEEDED jobs only, so the 7–37 jobs per run that never finished are not in the p95s. \*Large p95 rests on 1–3 finished large jobs per run. †On 3–5 finished large jobs per run. The `p9-best` row is from `p9-best-r2-anton-s11`, `p9-best-r2-anton-s22` and `p9-best-anton-s33` (see the run notes under p9-best). Chart: [`results/figures/p9-headline.png`](results/figures/p9-headline.png) (`tools/p9_headline_chart.py`).

**Run notes.** The runs used `--drain-s 900` (15 minutes), not the 30 minutes in the methodology above, so all three fit one Learner Lab session; `p9-best` must use the same value. All three ended INCOMPLETE. At baseline the queue never empties, because poison and redelivered jobs keep coming back, so between seeds the job queue was purged and the worker service redeployed. Each run started from empty queues and fresh workers.

**Compare:**

1. **Duplicates: worse than predicted.** 20–33 jobs per run converted to the end more than once, against a predicted 8–18 (40–60% of the 20–30 jobs over 30 s). Jobs that are small on paper also ran past the 30 s visibility timeout, because four jobs shared one vCPU and the backlog kept every slot busy.
2. **Disk-full and OOM: not seen.** No task stopped for memory, the largest attempt peaked at 4.5 GB of disk and 0.7 GB of memory, and the only non-poison errors were 2 `PACKAGE_FAILED` in seed 33. The prediction assumed several California copies would run on one task. In practice the California jobs arrived late in the trace (549–1171 s), behind a backlog, and most were still QUEUED or RUNNING when the drain ended, so copies never piled up.
3. **Head-of-line blocking: far worse than predicted.** Small p95 was 835–1335 s against a predicted 2–5 minutes, and 1–27 jobs per run never started at all. This is overload, not just blocking. The traces offer 38–55 GB in 20 minutes (115–165 GB/h), but the system converted about 50 GB/h, partly because duplicates spent capacity on work already done. ρ 0.7 was computed from `estimates.json`, which was profiled with one job per task and no duplicates, so the real utilisation was well above 1.
4. **Poison jobs never left: as predicted, but with far fewer attempts.** Every P1, P2 and P4 job was still RUNNING at the end, with 2–6 attempts each, not the predicted 30–60: with every slot busy, a returned poison message waited for a free worker. P6 converted to GeoPackage (seed 11), as the prediction allowed.
5. **Crashes: as predicted.** Workers exited and ECS replaced them (2, 4 and 2 task restarts). Attempts with no recorded outcome (crashed, killed alongside a crash, or still running when the drain ended) were 24, 32 and 24.
6. **Incorrect outputs: as predicted, on every run.** verify flagged 23–35 jobs per run, mostly `status_regression` (a later attempt after a success), plus 4–8 `mixed_attempt` (a stale upload overwrote the committed object). They appeared on every seed, not only where California jobs ran.
7. **Healthy jobs failed: 0, as predicted.** Nothing is permanent at baseline, so the damage shows up as duplicates, latency and unfinished jobs instead.

# p9-best (step 9.2-C)

Fill the **Prediction** before the first `p9-best-*` run, then leave it alone. Fill the `p9-best (after)` row of the master table above and **Compare** from `results/p9/p9-best-anton-s{11,22,33}/` (`analyze.py`). AWS numbers only (`gc-anton`).

Locked at: 12/06/26 11:10pm · written against main `c6e39c2`; the runs record the commit that adds this section

## p9-best

The same traces, account, worker budget and `--drain-s 900` as `p1-base`: T-fail (`traces/fail-s{11,22,33}.csv`; 110, 94 and 122 jobs), 4 × (1 vCPU, 4 GB, 20 GB) workers with 4 jobs each, `CHAOS_ENABLED=1`, `estimates.json` v1. The knobs are `docs/p9-best.tfvars`: `LEASE_MODE=heartbeat`, `COMMIT_MODE=fenced`, `ERROR_CLASSIFY=gdal`, `DLQ_MAX_RECEIVES=5`, `SHUTDOWN_MODE=drain`, `QUEUE_LAYOUT=by-size`, `SCHED_POLICY=small-first`, `POOL_LAYOUT=shared`, `UPLOAD_MODE=presigned` (inert on this trace). `SCALER=fixed`: p9-best is a fixed-size run. The traces keep the system at its 4-worker cap, so an autoscaler capped at 4 could not improve any column here; autoscaling is measured on its own in Phase 7.

What the prediction rests on: the Phase 3 runs on `fail-s11` in `gc-samuel` (heartbeat and fenced, FCFS on one queue: 0 duplicates, small p95 500–940 s, 88–96 GB/h, 2–4 jobs unfinished), the Phase 4 result for small-first (small p95 −34% at ρ ≈ 0.7, without chaos), and the Dec 6 smoke in `gc-anton` (`p9-smoke-dlq5-anton-s11`: the second half of `fail-s11`, every DLQ at 0, no job with more than 3 attempts, two California jobs unfinished at the drain limit).

**Prediction:**

1. **Duplicates: 0 on every seed** (baseline 20, 33, 21). The heartbeat lease keeps a running job's message hidden, so nothing is received twice while it runs.
2. **Incorrect outputs: none from the system.** No `status_regression` or `mixed_attempt` on any seed (baseline 23–35 per run). `verify` will still fail seed 11 on one `known_input` (P6 converts and has no expected feature count), so the column should read 1, 0, 0.
3. **Poison jobs leave.** P1 (seeds 11 and 22) ends `FAILED` after 1 attempt, as in Phase 3 run 3c and the smoke. I expect P2 → shp and P4 → fgdb (seed 33) to end `FAILED` the same way, giving Failed = 1, 1, 2. If GDAL does not report one of them as a permanent error, it will retry until its fifth receive, go to the DLQ, and stay `RUNNING` in the job record. P6 converts.
4. **No healthy job is lost.** Every DLQ stays at 0 for healthy jobs and "healthy jobs failed" is 0. Jobs that share a task with a `crash_at` job lose that attempt and restart after the 60 s lease (median about 40–60 s after the task stops); about a third of jobs need a second attempt and none needs more than 4.
5. **The runs still end INCOMPLETE, on large jobs.** The traces offer 115–165 GB/h against a capacity I expect to be about 90 GB/h, and small-first serves `jobs-large` only when `jobs-small` is empty. I expect 2–6 full-California or Florida jobs per seed still queued or running when the 900 s drain ends, and nothing else unfinished. Succeeded: about 104–108 of 110, 89–93 of 94 and 113–119 of 122 (baseline 79, 87, 85).
6. **Small-job p95: 150–450 s** on each seed (baseline 835–1335 s; Phase 3 with FCFS 500–940 s). Small jobs no longer queue behind duplicates or behind large jobs, but four jobs still share one vCPU and the crash restarts add a tail.
7. **Large-job p95: 1,100–1,700 s, no better than baseline** (915–1,591 s), because large jobs wait for the small queue to empty. It rests on more finished large jobs than the baseline's 1–3 per run, so it is a more honest number, not a faster one.
8. **Throughput and cost: 85–100 GB/h** (baseline 50) and **$0.005–0.006 per GB** (baseline 0.008–0.010), because no capacity goes to duplicate conversions.

**What would prove this wrong:** any duplicate or `status_regression`; a healthy job in a DLQ or `FAILED`; small p95 not well below the baseline's; GB/h not well above 50.

**Run notes.** Same traces, account, worker budget and `--drain-s 900` as `p1-base`. The records are `p9-best-r2-anton-s11`, `p9-best-r2-anton-s22` and `p9-best-anton-s33`. Two first runs are superseded and their folders kept as written: in `p9-best-anton-s11` the laptop slept during `verify`, the clock inside the Docker VM fell behind and S3 rejected 88 reads, so its `verify.json` shows 88 failures that are not real (a re-verify found only the P6 `known_input`); in `p9-best-anton-s22` one submission failed on the client (HTTP 0), so the run replayed 93 of 94 jobs. `p9-best-r2-anton-s22` records `git_sha` `3dba89f-dirty`; the only uncommitted change was the previous run's `results/costs.csv` row. Seed 22 finished every job 682 s after the last arrival (exit 0, verified). Seeds 11 and 33 ended INCOMPLETE at the 900 s limit, as did all three `p1-base` runs. `analyze.py --compare` ran on each `p1-base` / `p9-best` pair with the same account and seed.

**Compare:**

1. **Duplicates: 0 on every seed, as predicted** (baseline 20, 33, 21).
2. **Incorrect outputs: 1, 0, 0, as predicted** (baseline 25, 35, 23). No `status_regression` and no `mixed_attempt` on any seed. The 1 on seed 11 is the P6 `known_input`.
3. **Poison jobs left, as predicted.** P1 (seeds 11 and 22), P2 → shp and P4 → fgdb (seed 33) each ended `FAILED` with `CONVERT_FAILED` after 1 attempt: Failed = 1, 1, 2. At baseline the same jobs were still retrying when the run ended.
4. **No healthy job was lost, as predicted; retries were rarer than predicted.** Every DLQ stayed at 0 and "healthy jobs failed" is 0. 10–15% of jobs needed a second attempt, against the predicted third, and the most attempts for one job were 4, 2 and 3. 6, 10 and 8 worker tasks stopped and were replaced during the runs.
5. **Unfinished jobs: right on seeds 11 and 33, wrong on seed 22.** Succeeded was 106, 93 and 116, inside each predicted range (baseline 79, 87, 85). Seed 33 ended with 4 large jobs running (1 California, 3 Florida), as predicted. Seed 22 finished everything, which the prediction did not expect; its trace is the lightest (38 GB). Seed 11 ended with 2 California jobs running, which committed 12–16 s after the limit, and with one thing the prediction did not cover: a small job left `QUEUED` and never started (see the finding below).
6. **Small-job p95: better than baseline on every seed, but above the predicted range on two.** 939 s, 297 s and 549 s against a predicted 150–450 s (baseline 1335, 835, 1277 s). The median small job took 76, 27 and 48 s, against 645, 323 and 559 s at baseline, so the typical small job is 8–12× faster; the tail is what the prediction missed. Seeds 11 and 33 offer 54–55 GB in 20 minutes (about 165 GB/h) against the 83 GB/h the system converted, so small jobs still queue behind each other, and each crash sends up to 3 neighbours back to wait for the 60 s lease.
7. **Large-job p95: about as predicted, no better than baseline.** 1398 s, 927 s and 1402 s against a predicted 1,100–1,700 s (baseline 1134, 915, 1591 s); seed 22 came in below the range. It rests on 3, 4 and 5 finished large jobs per seed, against 2, 1 and 3 at baseline.
8. **Throughput a little under the prediction, cost as predicted.** 84.0, 74.9 and 82.6 GB/h against a predicted 85–100 (baseline 50.2–50.6), and $0.005–0.006 per GB (baseline $0.008–0.010). Seed 22 is lowest because it ran out of work, not capacity: its trace has the least input.

Nothing on the "would prove this wrong" list happened: no duplicate or `status_regression`, no healthy job failed or dead-lettered, small p95 down 30–64% on each seed, and GB/h up 48–67%.

**Finding: a job can be accepted and never run.** In `p9-best-r2-anton-s11`, one `POST /jobs` returned HTTP 500 after the job record had been written as `QUEUED`: adding the job to the queued-work counter hit a DynamoDB `TransactionConflictException`, the API returned the error, and no message was sent. The job stayed `QUEUED` with 0 attempts until the stack was destroyed. The same happened once in the Phase 7 runs (`p7-work-anton-s11`), so 2 in about 1,500 submissions across the `p9`, Phase 6 and Phase 7 runs. The client sees a failure, so nothing is silently lost, but the record is wrong and a retry by the client would create a second job. A retry inside the API on that exception, or writing the record and the counter in one transaction, would close it. It is not fixed in the code these runs used.

# Phase 2 predictions (step 2.2-B)

Locked at: 11/23/26 11:46am · git SHA: f602c4c

## p2-size

Real building footprints, `GDAL_PROFILE=defaults`, downloaded in full. Size varies (California ladder, 1k through all features). This is the log-log chart: wall time and peak RSS against features, one line per format.

**Prediction:**

For about 1 GB of input, using the preexisting estimates.json:

| Format | Wall time (s) | Peak RSS (MiB) | Peak disk (MiB) | Output ÷ input | What runs out first |
| ------ | ------------- | -------------- | --------------- | -------------- | ------------------- |
| shp    | 81            | 4000           | 2400            | 0.5            | NA                  |
| gpkg   | 101           | 4000           | 2400            | 0.6            | NA                  |
| fgdb   | 121           | 4000           | 2400            | 0.4            | NA                  |

**Compare (2.4).** Chart: [`results/figures/p2-size-wall-rss.png`](results/figures/p2-size-wall-rss.png) (from `p2-size-retry-samuel-s11`).

Slope actually seen, per format: On log–log wall time vs features (rungs ≥ 100k), slope ≈ 1.00 for all three (shp 0.998, gpkg 1.000, fgdb 0.994). Peak RSS vs features slopes ≈ 0.52–0.58 (sub-linear). Below ~100k features, wall time is near a second and RSS often rounds to 0 MiB, so those points sit flat relative to the large-file line.

1 GB actually needed, per format: Closest rung is `ca-3m` (~920 MB in). Measured:

| Format | Wall (s) | Peak RSS (MiB) | Peak disk (MiB) | Output ÷ input |
| ------ | -------- | -------------- | --------------- | -------------- |
| shp    | 53.1     | 264            | 1898            | 0.289          |
| gpkg   | 49.2     | 323            | 1627            | 0.854          |
| fgdb   | 43.1     | 309            | 1360            | 0.185          |

v1 `estimates.json` at exactly 1000 MiB input: shp 59 s / 270 MiB / 2148 MiB disk / 0.287; gpkg 57 s / 355 / 1847 / 0.866; fgdb 49 s / 339 / 1544 / 0.185.

What limited each format: Nothing ran out on the ladder. Disk was the largest consumer (input + output; Shapefile also zips). Full California peaked at 7.4 GB disk (shp), 6.3 GB (gpkg), 5.3 GB (fgdb), with peak RSS about 0.8–1.1 GB. Shapefile’s 2 GB `.shp`/`.dbf` cap did not bind: zip outputs stayed ~0.29× input.

Gap from the prediction: Wall times were roughly half the v0 guess, and peak RSS was ~10× lower (~300 MiB near 1 GB in, not 4 GB). Output ratios were lower for shp/fgdb (0.29 / 0.19 vs 0.5 / 0.4) and higher for gpkg (0.85 vs 0.6). Disk was in the right ballpark.

## p2-shape

About 300 MB each, same three formats. S1 is the control (many small polygons). The others isolate one cost.

**Prediction.** Relative to S1:

- S2 (most features per byte, points, no attributes): Slower, more features per byte.
- S3 (few polygons, ~10,000 vertices each): Slower per feature, not much longer than S1 because the overall size is smaller.
- S4 (fifty numeric fields): Similar to S1 but slower due to extra fields.
- S5 (extra coordinate digits, fewer features): Coordinate digits do not add extra work, and fewer features mean this should be faster than S1. 
- S6 (strings longer than 254 characters): Shapefile will fail here, other formats will be faster because it has fewer features..

**Compare (2.4).** Order actually seen: Wall time relative to S1 (all SUCCEEDED). Fastest → slowest:

- shp: S6 (0.59×) < S3 (0.63×) < S5 (0.77×) < S1 < S4 (1.34×) < S2 (1.58×)
- gpkg: S6 (0.54×) < S3 (0.58×) < S5 (0.76×) < S1 < S4 (1.19×) < S2 (1.84×)
- fgdb: S6 (0.62×) < S5 (0.78×) < S3 (0.82×) < S1 < S2 (1.16×) < S4 (1.60×)

Feature count dominated (S2 slowest on shp/gpkg). Wide attributes (S4) hurt FileGDB most. Dense vertices (S3) finished faster than S1 overall because it has only 1,269 features.

Failure actually seen: None. S6 Shapefile SUCCEEDED (`verify.json` passed on feature counts).

Gap from the prediction: S2/S4/S5 matched directionally. S3 was faster than S1, not “not much longer.” S6 Shapefile did not fail; GDAL wrote the layer (strings are likely truncated to the DBF 254-char limit; verify does not check attribute values).

## p2-gdal-gpkg

Same GeoPackage files as the `defaults` column of `p2-size`, with `GDAL_PROFILE=gt1` (one transaction per feature). `tuned` is step 2.3.

**Prediction.** Wall time versus `defaults`: Time will be increased compared to the defaults. There is less ability to batch the work, so more effort and time on behalf of the file system. 

Peak RSS versus `defaults`: I think this will stay relatively the same because its the same amount of data per file. 

**Compare (2.4).** Wall-time ratio (gt1 ÷ defaults) on the files that ran: ca-1k 2.5×; ca-10k 6.1×; ca-100k 7.7×; ca-1m 8.0×; ca-3m 8.0×; ca 7.7×. Above ~100k features, gt1 is about 8× slower.

Peak RSS: Same as defaults wherever both are non-zero (e.g. ca-1m 152 vs 153; ca-3m 323 vs 323; ca 1053 vs 1053).

Gap from the prediction: Direction correct; the slowdown is large and stable (~8×), not a mild increase. RSS prediction matched.

## p2-limits

`SHP_LIMIT_MODE=none`. The 2 GB cap is on the Shapefile output, not the GeoJSON. Florida is ~2.0 GiB in. California is ~3.6 GB in.

**Prediction.** Florida Shapefile: Based on v0 estimates, this should be successful.

California Shapefile: This will be close to being over the limit, and may fail. 

GeoPackage and FileGDB on those same files: Both pass.

**Compare (2.4).** Florida: All three SUCCEEDED. shp 127 s / 549 MiB RSS / 4492 MiB disk / out÷in 0.289; gpkg 120 s / 687 / 3844 / 0.863; fgdb 104 s / 638 / 3196 / 0.187.

California: All three SUCCEEDED (including Shapefile). shp 204 s / 767 / 7359 / 0.285; gpkg 194 s / 1053 / 6332 / 0.845; fgdb 168 s / 1028 / 5291 / 0.183. Same ballpark as the `p2-size-retry` full-CA rows.

Gap from the prediction: Florida matched. California Shapefile did not fail: with out÷in ≈ 0.29 the zipped output is ~1.0 GB, so the 2 GB `.shp`/`.dbf` components stay under the limit. GeoPackage and FileGDB matched.

## p2-stream

`ca-1m-seq` and `ca-all-seq` against the matching download rungs in `p2-size`. Streaming reads the input from S3 instead of writing `in.geojson` first. `INPUT_MODE=stream` is not implemented yet.

**Prediction.** Peak disk versus the download: Disk would be significantly lower because we no longer need to download an entire fil e. Because INPUT_MODE=stream does not exist as a valid option, these runs will fail. 

Wall time versus the download: Probably longer given the need for context switching, if implemented.

**Compare (2.4).** What ran: Nothing converted. Preflight refused (`INCOMPLETE`): `INPUT_MODE=stream` not implemented (tfvars stream, deployed download). Both cells recorded that error in `profile.csv`.

Peak disk and wall time versus the download: No measurements.

Gap from the prediction: Matched — the run failed before any job because streaming is not implemented. Disk/wall comparison deferred until `INPUT_MODE=stream` exists.

## Phase summary (2.4)

Methodology: Profiling ran as `TASK_SHAPE=1x2-8-20gb` (1 × 2 vCPU, 8 GB, 20 GB), not the plan's 1 × 4 vCPU, 16 GB, 100 GB — AWS Learner Lab credentials blocked the larger shape. That was enough: across the successful cells, `cpu_s` tracked wall time (ogr2ogr stays near single-threaded), peak RSS stayed under 1.1 GB, and peak disk stayed under 7.4 GB, so the smaller shape did not bind. `p2-size-samuel-s11` failed at collection (`INCOMPLETE`); use `p2-size-retry-samuel-s11` for the size ladder. `p2-stream` refused at preflight (`INPUT_MODE=stream` not implemented). One rep per cell (`seed=11`). Numbers from `results/p2/*/profile.csv` in `gc-samuel` only. Chart: [`results/figures/p2-size-wall-rss.png`](results/figures/p2-size-wall-rss.png).

Observations: Wall time scales linearly with features (log–log slope ≈ 1) once past ~100k features; the three formats stay close, with FileGDB usually fastest and Shapefile usually slowest on real footprints. Peak RSS grows slower than features (~0.55 slope) and stays near 1 GB even on full California. Disk is input+output (plus zip for shp/fgdb) and is the resource that grows toward the task’s ephemeral disk. Feature count and wide attributes dominate shape cost more than vertex density. `GDAL_PROFILE=gt1` multiplies GeoPackage wall time by ~8× with no RSS change. The Shapefile 2 GB component limit and the S6 DBF string limit did not produce failures on these files (S6 shp “succeeded” under count-only verify).

Outcome: Phase 2 produced a usable cost model: `config/estimates.json` is v1, fitted from `p2-size-retry` (`fit_r2` ≈ 1.0 on `work_s`). Near 1 GB of input, expect roughly 45–60 s of convert time, ~270–350 MiB RSS, ~1.4–2.1 GB peak disk, and out÷in ≈ 0.29 (shp) / 0.85 (gpkg) / 0.19 (fgdb). What limits each format on this workload: shp is bounded by the 2 GB `.shp`/`.dbf` rule and DBF field width (neither hit here because outputs are ~0.29× input and verify ignores truncation); gpkg and fgdb show no hard format failure on CA/FL — they are limited by disk and wall time as input grows. Streaming remains unimplemented, so peak-disk savings from `INPUT_MODE=stream` are unmeasured.

Prediction versus result, one gap per run:

- **p2-size:** v0 overstated wall (~2×) and especially RSS (~10×); measured out ratios differ (shp/fgdb lower, gpkg higher).
- **p2-shape:** S6 Shapefile did not fail; S3 was faster than S1, not merely “not much longer.”
- **p2-gdal-gpkg:** Slowdown is ~8×, larger than a mild increase; RSS unchanged as predicted.
- **p2-limits:** California Shapefile succeeded; the 2 GB cap did not bind at out÷in ≈ 0.29.
- **p2-stream:** Matched — refused at preflight; no disk/wall comparison possible.
Prediction versus result, one gap per run: 

# Phase 4 predictions (step 4.3-A)

Filled before the first `p4-` run and left alone after that; **Compare** is filled at step 4.4 from `results/p4/<run>/jobs.csv`. AWS numbers only (`gc-ikwo`). Locked at: Nov 30, 2026 (this commit).

**Setup for every run:** T-mixed (`traces/p4-mixed-s11.csv`, `-s22`, `-s33`: 30 minutes, ρ ≈ 0.7, λ = 0.0652 jobs/s; 113, 98 and 124 jobs), `config/estimates.json` v1 (`small_threshold_s` = 122.2 s), 4 workers, `WORKER_CONCURRENCY=fixed-1` (one job per 1-vCPU task, so the 4 tasks act as 4 servers; the same for all four configurations), `LEASE_MODE=fixed-12h`, no chaos (3.2 isn't merged).

**What the mix looks like with v1:** only `fl` and `ca` jobs are large. They're 15% of jobs (mean 177 s) but 62% of the work; small jobs are 85% (mean 19 s). Overall E[S] = 42.9 s and E[S²] = 5,775 s² (Cs² = 2.1), so FCFS waits are driven by the few large jobs.

## Prediction

Mean queue wait (time from submitted to started), from M/G/4 (Allen–Cunneen) for the shared pool, the non-preemptive priority formula for small-first, and M/G/2 for each split pool:

| Run | Small-job wait | Large-job wait | Small-job turnaround |
| --- | --- | --- | --- |
| `p4-shared-fcfs` (baseline) | ~24 s | ~24 s | ~43 s |
| `p4-shared-small-first` | ~10 s | ~33 s | ~29 s |
| `p4-shared-weighted` | between FCFS and small-first | between FCFS and small-first | between |
| `p4-split` (2 + 2 workers) | ~11 s | ~273 s | ~31 s |

**What I expect to see:** small-first gives small jobs the best turnaround at a small cost to large ones. Split pools isolate small jobs just as well, but the large pool runs at about 87% load, so large jobs wait several minutes: splitting by job *count* rather than by *work* loses the benefit of one shared pool.

**What would prove this wrong:** small-first not beating FCFS for small jobs, or split pools not hurting large jobs.

**Stats:** about 85–105 small jobs per run (seed 22 is the smallest trace), so small-job p99 is reported per run only where a run has at least 100 small jobs, and otherwise from the three seeds pooled. About 15–19 large jobs per run, so large jobs get medians only. The small-job turnaround CDF pools all three seeds.

## Phase 4 record

Turnaround, pooled over seeds 11, 22 and 33 of the `-r2` runs (161 small and 25 large jobs per configuration; `results/p4/p4-<config>-r2-ikwo-s<seed>/jobs.csv`). All four configurations ran on the code at `e4dbd74`. Charts: `results/figures/p4-<config>-r2-…png`.

| Run | Small mean / p50 / p95 / p99 (s) | Large mean / p50 (s) | Notes |
| --- | --- | --- | --- |
| `p4-shared-fcfs-r2` | 49.5 / 22.6 / 194.2 / 236.2 | 289.0 / 281.6 | Baseline. The first run, `p4-shared-fcfs-ikwo-s11`, overloaded and is excluded (see the revision below) |
| `p4-shared-small-first-r2` | 35.0 / 17.9 / 128.9 / 184.8 | 285.1 / 311.9 | s22 from `p4-shared-small-first-r2-retry-ikwo-s22`; the first s22 run lost one submission (`HTTP 0`) and is kept as `INCOMPLETE` |
| `p4-shared-weighted-r2` | 51.5 / 23.9 / 190.6 / 309.7 | 277.2 / 296.8 | |
| `p4-split-r2` | 39.9 / 19.3 / 171.8 / 252.8 | 346.5 / 317.1 | 2 + 2 workers |

## Phase summary (4.4)

Methodology: 12 runs in `gc-ikwo`: 4 configurations × seeds 11 / 22 / 33, replaying the same three traces (`traces/p4-mixed-r2-s*.csv`: 58, 51 and 77 jobs over 30 minutes, λ = 0.0367 jobs/s, ρ ≈ 0.7 on whole-job time). All runs used `config/estimates.json` v1 (`small_threshold_s` = 122.2 s, so only `fl` and `ca` jobs are large: 15% of jobs but 62% of the work), 4 workers with `WORKER_CONCURRENCY=fixed-1`, `LEASE_MODE=fixed-12h`, no chaos, and the code at `e4dbd74`. Excluded: `p4-shared-fcfs-ikwo-s11` (overloaded at the first, conversion-only rate; see the revision below) and the first `p4-shared-small-first-r2-ikwo-s22` (lost one submission; replaced by the `-retry` run). Pooled per configuration: 161 small and 25 large jobs, so large jobs get mean and median only. Chart: [`results/figures/p4-small-cdf.png`](results/figures/p4-small-cdf.png), small-job turnaround, one line per run. In the chart, lines group by seed more than by configuration: on the light seeds (s11, s22) the four policies barely differ, while on the busy s33 small-first's line is clearly furthest left, then split, then FCFS and weighted. Scheduling policy only matters once jobs actually wait.

Observations: Under FCFS, the small-job median was 22.6 s but the p95 was 194 s: most small jobs finish quickly, and the slow tail is small jobs waiting behind a `ca` or `fl` job. That's the E[S²] effect: with Cs² ≈ 2.1, the few large jobs set everyone's wait. Small-first removes most of that tail (p95 129 s, −34%) with no clear cost to large jobs. Split pools isolate small jobs partly (p95 172 s), but large jobs do worst of all four (mean 347 s, +20% vs. FCFS; p95 494 s, +26%): the two small-pool workers sit idle while large jobs queue, which is the idle-capacity cost of splitting. Weighted 3:1 behaved like FCFS for small jobs. Spread between seeds is large because each trace's real load differs: s11 and s22 (58 and 51 jobs, ρ ≈ 0.6) were light, and s33 (77 jobs, ρ ≈ 0.8) was busy, with FCFS small-job means of about 30 s vs. 78.5 s.

Outcome: **For 9.1, use `QUEUE_LAYOUT=by-size`, `SCHED_POLICY=small-first`, `POOL_LAYOUT=shared`.** It gives the best small-job turnaround on every measure and doesn't measurably slow large jobs on this workload. Two lessons for later phases: plan capacity on whole-job time (download + convert + package + upload was ~1.8× the v1 `work_s` on 1-vCPU workers), and set a weighted policy's small weight above the arrival ratio (85:15 ≈ 5.7:1), or it favors large jobs.

Prediction versus result, one line per configuration:

- **p4-shared-fcfs-r2:** predicted small ~77 s / large ~357 s (means); measured 49.5 s / 289 s. Right range, about a third high, because the light seeds pulled the pooled load below ρ = 0.7 and the processing model, fitted on the overloaded s11 run, runs a little high. The busy s33 (small mean 78.5 s) matches the prediction.
- **p4-shared-small-first-r2:** predicted a ~32% cut in small-job mean; measured −29% (35.0 s). Predicted a small cost to large jobs (+4%); measured mean −1%, median +11%: within noise at 25 jobs.
- **p4-shared-weighted-r2:** predicted between FCFS and small-first; measured the same as FCFS for small jobs (mean 51.5 s, p95 191 s), with the worst p99 (310 s, though that's about 2 jobs). Wrong prediction: 3:1 gives large jobs 25% of turns for 15% of arrivals, so it serves large jobs ahead of waiting small ones.
- **p4-split-r2:** predicted small ~54 s / large ~797 s; measured 39.9 s / 347 s. Right direction (worst for large jobs), but the harm was overpredicted about 2.3×: at the predicted 87% large-pool load, M/G/2 waits are very sensitive to the service-time estimate.

## Revision before the remaining runs (Dec 3, 2026)

**Why:** the first run, `results/p4/p4-shared-fcfs-ikwo-s11/` (`INCOMPLETE`), overloaded. When the trace ended, 35 jobs were still queued, and 17 of 113 weren't finished 600 s later. Measured from its 96 finished jobs (`jobs.csv`): conversion took 1.20× the v1 prediction (1-vCPU workers vs. the 2-vCPU profiling task), and a whole job (download + convert + package + upload) took **1.80×**. `config/estimates.json` v1 predicts conversion time, so the rate above put the real load at **ρ ≈ 1.24**, not 0.7. Finding: routing by predicted conversion is fine, but capacity has to be planned on whole-job time.

**What changes:** the remaining runs use λ = 0.0367 jobs/s, from processing times fitted on that run (shp 0.69 + 0.1078 × MiB; fgdb 0.11 + 0.0897 × MiB; gpkg 0.13 + 0.0976 × MiB), so ρ ≈ 0.7. New traces: `traces/p4-mixed-r2-s11.csv`, `-s22`, `-s33` (30 minutes; 58, 51 and 77 jobs). New run names: `p4-<config>-r2-ikwo-s<seed>`. Everything else is unchanged (v1 routing, 4 workers, `fixed-1`, `fixed-12h`, no chaos). The s11 run stays in the record as the overload case.

**Revised prediction** (same models, with whole-job processing time: small E[S] = 34 s, large E[S] = 314 s; large jobs are still 62% of the work):

| Run | Small-job turnaround | Large-job turnaround |
| --- | --- | --- |
| `p4-shared-fcfs-r2` | ~77 s | ~357 s |
| `p4-shared-small-first-r2` | ~52 s | ~372 s |
| `p4-shared-weighted-r2` | between FCFS and small-first | between |
| `p4-split-r2` (2 + 2) | ~54 s | ~797 s (large pool ρ ≈ 0.87) |

**Stats:** about 43–65 small jobs per run (about 160 across the three seeds), so small-job p99 comes from the seeds pooled; large jobs (about 8–12 per run) get medians.


# Phase 3 runs (step 3.5-B)

## 3c trace differs from 3a/3b

3c (`p3-dlq-classify-samuel-s11`) replays `traces/p3-dlq-s11.csv`, not `traces/fail-s11.csv`. It is `fail-s11` plus four Break-it rows (`b1` shp at 30 s, `b2` gpkg at 180 s, `b3` fgdb at 420 s, `b1` gpkg at 900 s), so 114 jobs against 110. The extra jobs change the arrival mix and load, so 3c is not strictly comparable to 3a/3b, which used `fail-s11`.

## Phase 3 record

Account `gc-samuel`, seed 11, trace `fail-s11` (3c: `p3-dlq-s11`), `--drain-s 900`, `CHAOS_ENABLED=1` (except the 3d memory probe, which has chaos off). Every knob not listed is at its baseline. Folders: `results/p3/<run>/`. All six runs ended `INCOMPLETE` (time limit), as at baseline: a poison job or a large job was still running when the drain ended.

| Run | Knobs changed | Jobs | Succeeded | Failed | Duplicates | Incorrect outputs | Notes |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `p3-lease-heartbeat-r2-samuel-s11` (3a) | `LEASE_MODE=heartbeat` | 110 | 107 | 0 | 0 | 0 | 3 unfinished: P1 (23 attempts, `CONVERT_FAILED`) and 2 California jobs. Replaces the first 3a run, which hit an empty bucket (`DOWNLOAD_FAILED`) |
| `p3-commit-fenced-samuel-s11` (3b) | + `COMMIT_MODE=fenced` | 110 | 108 | 0 | 0 | 0 | 2 unfinished: P1 (17 attempts) and 1 California job |
| `p3-dlq-classify-samuel-s11` (3c) | + `ERROR_CLASSIFY=gdal`, `DLQ_MAX_RECEIVES=3` | 114 | 110 | 2 | 0 | 0 | P1 and `b3` ended `FAILED` after 1 attempt each, instead of retrying; `b1` and `b2` converted. 2 healthy `ca-3m` jobs lost 3 attempts in a row and were most likely dead-lettered (see the 3c note and the 3.6 summary). Different trace, see above |
| `p3-concurrency-membudget-samuel-s11` (3d) | + `WORKER_CONCURRENCY=mem-budget` | 110 | 106 | 0 | 0 | 0 | 4 unfinished: P1 (21 attempts), 2 FL, 1 California. See 3d |
| `p3-oom-samuel-s11` (3d probe) | heartbeat + fenced, `WORKER_CONCURRENCY=fixed-4`, `TASK_SHAPE=4x0.5-1-20gb`, chaos off | 110 | 68 | 0 | 0 | 0 | 42 unfinished (25 `QUEUED` that never started, 17 `RUNNING`): 0.5 vCPU workers could not keep up with the trace. 3 FL → GeoPackage attempts killed by `signal: killed`; no task stopped. See 3d |
| `p3-shutdown-drain-samuel-s11` (3e) | + `SHUTDOWN_MODE=drain` | 110 | 106 | 0 | 0 | 0 | 4 unfinished: P1 (19 attempts), 2 FL, 1 California. One worker task stopped mid-run. See 3e |

**Incorrect outputs.** `verify.json` has no `status_regression`, `mixed_attempt` or `feature_count` failure in any run. Each run has one `known_input` failure: the P6 job converted, but `verify` has no expected feature count for `datasets/p6.geojson`, so that output is unchecked, not wrong. For comparison, `p1-base` (median of three seeds, `gc-anton`) had 21 duplicates and 25 incorrect outputs. These runs are seed 11 only, and 3a already shows 0 duplicates with `COMMIT_MODE=blind`, so heartbeat leases alone removed the duplicates here; fenced commit (3b) had nothing left to fix on this seed.

**Poison jobs.** P1 stays `RUNNING` with 17–23 attempts in 3a, 3b, 3d and 3e: `ERROR_CLASSIFY=off` and `DLQ_MAX_RECEIVES=0` keep it retrying until the drain ends. Only 3c (`ERROR_CLASSIFY=gdal`, `DLQ_MAX_RECEIVES=3`) ended it. In 3a, 3b, 3d and 3e the unfinished California and FL jobs had a heartbeat within 20 s of the time limit: they were on a second or third attempt after a restart and ran out of time. In 3c the two unfinished `ca-3m` jobs (3 attempts each) last heartbeated at 20:04:28, about 11 minutes before the time limit, so no worker was running them at the end. Their three attempts each ran on a task that chaos killed (task stops at 19:57:42, 20:01:26 and 20:05:03 UTC), and `jobs-dlq` in `queues.csv` first shows messages at 20:05:38 UTC (35 s after the last stop) and peaks at 2. The likely cause is `DLQ_MAX_RECEIVES=3`: three lost receives sent each job to the DLQ, and their job records stayed `RUNNING`. This is an inference from the three attempts, the three task stops and the DLQ depth; the DLQ messages were not read. The analyzer's "healthy jobs failed" count only looks for `FAILED` or `DEAD_LETTERED` status, so it reports 0 for this run and misses these two.

### 3d: child vs whole task

ECS stop reasons from the run's `tasks.csv`: five worker tasks stopped, all with stop code `EssentialContainerExited` and reason "Essential container in task exited", at 20:48:31, 20:51:36, 20:54:31, 20:58:16 and 20:58:32 UTC. ECS no longer returns these tasks, so their container exit codes and container-level reasons were not kept.

The `p3-concurrency-membudget-samuel-s11` run could not answer it. Whole tasks did stop, but nothing points to memory. `fail-s11` has six `crash_at 0.5` jobs, and a chaos crash exits the worker process with 137 (`worker/internal/chaos/chaos.go`), which stops the whole task the same way an OOM kill would. The five stops fall in the window where those jobs ran. Against OOM: the worker logs have no `killed` or `memory` messages, the largest attempt peaked at 1,030 MB of RSS against the 3,840 MB budget (4 GB task), and no job failed with an OOM-type error. `mem-budget` never faced memory pressure on that trace.

So the question was rerun as `p3-oom-samuel-s11`: the same trace with chaos off (any task stop is then not a chaos crash), `WORKER_CONCURRENCY=fixed-4` so `mem-budget` does not hold jobs back, and workers shrunk to 0.5 vCPU and 1,024 MiB (`terraform/p3-oom-child-or-task.tfvars`).

Answer: **only the child dies; the task survives.** Evidence:

- Three attempts, all of `datasets/fl.geojson` to GeoPackage (jobs `d9e40621`, `465bc98c`, `3e9fb274`, one on each of three different worker tasks), failed with `gdal: ogr2ogr gpkg: signal: killed` and code `CONVERT_FAILED`, `permanent: false`, so they stay retryable. The worker process kept running and logged the failure. Times: `…88954b` at 23:29:53, `…6130a5` at 23:34:07, `…1ed895` at 23:37:27 UTC (`child-kills.log`).
- No ECS stop reason exists for these kills, because no worker task stopped. `tasks.csv` shows all four workers `RUNNING` from before the run until it ended, with no `stopped_at`. The task poller (`scripts/poll-stopped-tasks.ps1`, which wrote `ecs-stopped-tasks.json` during the run) recorded no stopped task either.
- The memory pattern fits the kernel OOM killer. Container Insights (`resources.csv`, one sample a minute) shows each killed task climbing toward the 1,024 MiB limit and dropping right after the kill: `…88954b` 928, 995, 1023, 1023 then 542 MB; `…6130a5` 935, 960, 987 then 672, 151 MB; `…1ed895` 866, 897, 939 then 771, 531 MB. Samples are a minute apart, so the true peaks may be higher than shown.

Limits of this evidence: `signal: killed` is a SIGKILL, and the kernel's OOM message is not in the container logs, so memory is inferred from the memory samples and from the absence of any other source of a kill (chaos off, no task stop, no deployment). The runs differ in more than memory: `p3-oom-samuel-s11` also has no chaos and 0.5 vCPU, so 42 of its 110 jobs did not finish and its other numbers are not comparable with the other Phase 3 runs. With one job per task or a different dataset the kernel could pick the worker process instead; this run only shows what happens when `ogr2ogr` is the largest process.

### 3e: graceful shutdown

Killed worker task `…08557c` with `scripts/chaos-kill.sh` at 22:03:46 UTC, 3 min 21 s after the replay started. It had run 3 jobs, all `SUCCEEDED` and none redelivered. Two ended before the kill. The third, `bcb2801f`, was in flight, and finished 48 s after the kill, under `SHUTDOWN_MODE=drain`. ECS recorded stop code `UserInitiated`, reason `chaos-kill`, container exit 0, at 22:05:12 UTC (86 s after the kill, inside the 120 s `stopTimeout`). The kill row is in `events.csv`. No job has more than one finished attempt. The worker logs have no `scale-in protection on failed` line in the run window, so the protection call did not log a failure; this does not show that it succeeded.

## Phase summary (3.6)

Methodology: Phase 3 turned on one failure-handling knob at a time (3a–3e above) against the `fail-s11` trace, all in `gc-samuel` with seed 11, chaos on (6 `crash_at` jobs) and every other knob at baseline. The lease comparison puts two `LEASE_MODE` values side by side. `fixed-30s` is the three `p1-base` runs (`gc-anton`, seeds 11 / 22 / 33, `COMMIT_MODE=blind`; traces `fail-s11/22/33`). `heartbeat` (60 s lease renewed every 20 s) is 3a (`p3-lease-heartbeat-r2-samuel-s11`) and 3b (`p3-commit-fenced-samuel-s11`, which also sets `COMMIT_MODE=fenced`; that does not change when a lease expires). `fixed-12h` is not in the table or the chart because no run of it had chaos on (the Phase 4 runs that use it have none), so there are no crash recoveries or duplicates to compare. A duplicate is a job with more than one finished attempt. Recovery time is measured per lost attempt: an attempt with no outcome on a task whose `stopped_at` (from `tasks.csv`) is after the attempt started. It is the time from that `stopped_at` to the job's next attempt starting. If the next attempt had already started, a copy was running and nothing waited, so the attempt counts as "covered". If there is no later attempt, it counts as "not restarted". Computed by `tools/p3_lease_chart.py` from each run's `jobs.csv`, `attempts.csv` and `tasks.csv`. Chart: [`results/figures/p3-lease-duplicates-recovery.png`](results/figures/p3-lease-duplicates-recovery.png), duplicates per run on the left and restart delay per lost attempt on the right.

| Lease mode | Runs | Duplicates per run | Lost attempts | Covered by a running copy | Restarted after a delay | Delay min / median / max (s) | Not restarted |
|---|---|---|---|---|---|---|---|
| fixed-30s | 3 | 20, 33, 21 | 32 | 11 | 13 | 8 / 61 / 498 | 8 |
| heartbeat | 2 | 0, 0 | 42 | 0 | 42 | 14 / 40 / 180 | 0 |
Observations:

- **Lease.** `fixed-30s` converted 20, 33 and 21 jobs more than once. All five `heartbeat` runs (3a–3e) and the 3d probe had 0 duplicates, and 0 incorrect outputs against a median of 25 at baseline. On the one trace both modes share (`fail-s11`), that is 20 duplicates against 0.
- **Recovery.** With `heartbeat`, all 42 lost attempts were restarted, after a median of 40 s (14–180 s), and none was covered by a running copy. With `fixed-30s`, 13 of 32 lost attempts were restarted after a median of 61 s (8–498 s). 11 more were already covered by a duplicate that was running, and 8 had not restarted when the run ended. So `fixed-30s` recovers faster only where it duplicates work, and the duplicates are what cost it the incorrect outputs; `heartbeat` restarts every lost job after a delay and keeps one copy running.
- **Commit mode.** 3a (blind) and 3b (fenced) both had 0 duplicates and 0 incorrect outputs. `fail-s11` has crashes only (no `pause_s` or `slow` rows), so a stale worker never kept writing after a retry took over, and these runs cannot show what fenced commit protects against.
- **Poison jobs and the DLQ.** `ERROR_CLASSIFY=gdal` ended P1 and `b3` (permanent `CONVERT_FAILED`) as `FAILED` after 1 attempt each, where `ERROR_CLASSIFY=off` kept P1 retrying for 17–23 attempts in 3a, 3b, 3d and 3e. But 3c also lost 2 healthy `ca-3m` jobs: with `DLQ_MAX_RECEIVES=3`, three crash-killed attempts in a row were enough to dead-letter them (see the 3c note under the Phase 3 record). A chaos-killed task is not a bad job, and a receive count of 3 cannot tell the two apart.
- **Shutdown.** In 3e one worker task was stopped mid-run. Its in-flight job finished 48 s after the kill with `SHUTDOWN_MODE=drain`, the container exited 0 within the 120 s `stopTimeout`, and no job was redelivered or duplicated. There was no `ignore` run to compare. With `ignore` the task would get ECS's default 30 s stop timeout, shorter than the 48 s this job needed, so I expect it would have been killed mid-conversion and redelivered; that was not measured.
- **Memory (3d).** Not one of the four knobs below. When memory ran out, only the `ogr2ogr` child was killed (`signal: killed`) and the job retried; no task stopped.

Outcome: **For 9.1, use `LEASE_MODE=heartbeat`, `COMMIT_MODE=fenced`, `DLQ_MAX_RECEIVES=5` and `SHUTDOWN_MODE=drain`, with `ERROR_CLASSIFY=gdal`.** How well each is supported:

- `LEASE_MODE=heartbeat`: strongly. It removed every duplicate and incorrect output, and it restarted every lost job.
- `COMMIT_MODE=fenced`: by design, not by these runs. 3b shows no cost, but no run here puts a stale worker in a position where blind and fenced differ. It is the safer choice if a lease ever does expire on a live worker.
- `DLQ_MAX_RECEIVES=5`: **untested**. `3` dead-lettered two healthy jobs in 3c, so the value has to go up, but no run used `5`. It is an estimate: with `ERROR_CLASSIFY=gdal` handling permanent errors, the DLQ only has to catch jobs that crash their task, and the 3c jobs were killed three times in a row on a trace with 6 crash jobs. Check it with one run with chaos on before relying on it.
- `SHUTDOWN_MODE=drain`: one run, one task, no `ignore` comparison. The in-flight job completed and nothing was redelivered, which is the result `drain` is for.

Prediction versus result: none. Phase 3 was run without written predictions, so there is nothing to compare against, and the Outcome above is read off the measurements rather than tested against an earlier claim.

Limits: The lease comparison is partly confounded: `fixed-30s` comes from `gc-anton` with three seeds and `heartbeat` from `gc-samuel` with one, and only seed 11 is on the same trace. The number of lost attempts depends on how many healthy jobs shared a task with a crash job, so the lost-attempt counts differ for that reason alone. Recovery time is measured from ECS's `stopped_at`, which can come after the crash itself, so the delays may understate the time since the crash, and a retry also waits for a free worker slot. With 2 `heartbeat` runs on one seed the median and range are indicative only. The DLQ reading of 3c comes from the attempt count, the task stops and the DLQ depth; the DLQ messages were not read. All six Phase 3 runs ended `INCOMPLETE` at the time limit, so unfinished jobs are not counted as lost attempts unless they were on a stopped task.

# Phase 5 predictions (step 5.3-A)

Filled before the first `p5-` run and left alone after that. AWS numbers only (`gc-ikwo`). Locked at: Dec 8, 2026 (this commit).

**Setup for every run:** Phase 4's baseline (`QUEUE_LAYOUT=single`, `SCHED_POLICY=fcfs`, 4 workers, `WORKER_CONCURRENCY=fixed-1`, `LEASE_MODE=fixed-12h`), changing only `ADMISSION` (5b) or `UPLOAD_MODE` (5a). `p5`: California's features repeated to 14 GiB (`datasets/datasets.csv`), predicted over 20 GB of disk in every format.

## 5b: admission under overload

T-overload: `traces/p5-overload-s11.csv`, `-s22`, `-s33` (1.5× the Phase 4 rate, λ = 0.0551 jobs/s, 30 minutes: 96, 84 and 108 jobs; `p5` jobs: 1, 0 and 1). With Phase 4's whole-job E[S] = 76 s, ρ ≈ 1.05: a queue builds slowly in every run.

| Run | Prediction |
| --- | --- |
| `p5-off` | Every `p5` job is accepted, downloads 14 GiB and fails when the 20 GB disk fills, holding one worker for an estimated 10–15 minutes (8–12% of the run's capacity). Small-job turnaround is worse than in Phase 4 (ρ > 1), and worst in the runs with a `p5` job |
| `p5-validate` | Every `p5` job gets 422 at once and uses no worker, so on s11 and s33 small-job turnaround is better than `off`. On s22 (no `p5`), `validate` and `off` match: the control |
| `p5-backlog` | The same as `validate`. The predicted wait passes 600 s only with about 30 jobs queued (queued work × 1.8 ÷ 4), and at ρ ≈ 1.05 the queue should stay around 5–15, so few or no 429s |

**What would prove this wrong:** `validate` not beating `off` on s11 or s33; `off` and `validate` differing on s22; or `backlog` sending many 429s (the backlog grew faster than predicted).

## 5a: upload path

T-mixed (`traces/p4-mixed-r2-s11.csv`) replayed from the laptop, while a t3.medium inside AWS uploads 1, 20, 100 and 500 MB files three times each (`traces/p5-uploads-only.csv`, `--upload-mb 1,20,100,500`).

| Run | Prediction |
| --- | --- |
| `p5-upload-buffer` | The API holds each upload in memory. A 500 MB upload takes the API task (1 GB) to about 0.5–0.7 GB, and may run it out of memory, failing that upload and any job submissions it was serving at the time |
| `p5-upload-stream` | The API's memory stays about flat (one 8 MiB part at a time); upload times similar to `buffer` |
| `p5-upload-presigned` | The bytes go straight to S3: the API's memory and job-submission latency are unaffected by upload size |

**What would prove this wrong:** `proxy-buffer`'s API memory not rising with upload size, or `presigned` uploads slowing job submissions.

# Phase 5 runs (step 5.3-A)

All AWS runs are in `gc-ikwo` with the setup in the predictions above (`single`, `fcfs`, 4 workers, `fixed-1`, `fixed-12h`, `4x1-4-20gb`), changing only `ADMISSION`. The code is the same in every run: the commits between `b89d4f8` (the prediction lock) and the last run change only `results/`.

**Excluded, kept as `INCOMPLETE` records:**

- `p5-off-ikwo-s11`: the API was deployed before the `p5` catalog row existed, so it answered `p5` with HTTP 400 (95 of 96 rows submitted). Replaced by `p5-off-retry-ikwo-s11` after a redeploy.
- `p5-validate-ikwo-s22`: one submission got HTTP 500 and its record stayed `QUEUED` with no message. The API log (`api-error.txt` in that folder) shows `RECORD_FAILED`: `add queued work jobs … TransactionConflictException`, a race on the queued-work counter (see Limits). Replaced by `p5-validate-retry-ikwo-s22`.

**Operator steps between runs:** under `off`, the `p5` job never finished, so after each `off` run with a `p5` job (s11 on Dec 8, s33 on Dec 9) the workers were restarted (`--force-new-deployment`) and the jobs queue purged, so the next run started with 4 free workers and an empty queue. Before `backlog`, the queued-work counter was set back to 0: it held 819.29 s, exactly the gpkg estimate for the killed 14 GiB `p5` job (0.057149 s/MiB × 14,336 MiB), which was added at enqueue and never subtracted.

**Not run:** `backlog` on s22 and s33, and 5a on AWS. The Learner Lab credit ran out (every team account is at its limit, and no extra credit is available). 5a ran locally instead (below), so the EC2 upload host was never launched.

**Two stacks:** `p5-off-retry-ikwo-s11` ran on Dec 8's deployment, every other run on Dec 9's. On s11's 95 identical jobs, Dec 9's workers took 1.24–1.31× the worker time (sum of `processing_s`: 6,580 s vs. 8,180–8,642 s), mostly in conversion. The cause isn't known (most likely different Fargate hosts). Same-stack comparisons: `off` vs. `validate` on s22 and s33, and `validate` vs. `backlog` on s11.

## Phase 5 record

**5b, admission under overload** (`results/p5/<run>/jobs.csv`, `queues.csv`; `python tools/p5_admission_chart.py` prints these). Turnaround is for accepted jobs that succeeded. ρ ≈ worker busy time ÷ (4 workers × 1,800 s of trace).

| Run | Rows | Succeeded / unfinished | 422 / 429 | `p5` | All p50 / p95 / max (s) | Small p50 / p95 (s) | Max queued | ρ | Notes |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `p5-off-retry-ikwo-s11` | 96 | 95 / 1 | 0 / 0 | `RUNNING` | 111.6 / 357.1 / 502.5 | 58.4 / 258.4 | 14 | 0.91 | Dec 8 stack. `p5` started at +22 min and held a worker for the remaining 42 min without finishing |
| `p5-off-ikwo-s22` | 84 | 84 / 0 | 0 / 0 | none | 39.7 / 343.2 / 493.8 | 34.1 / 207.9 | 5 | 0.83 | Control: no `p5` in the trace |
| `p5-off-ikwo-s33` | 108 | 107 / 1 | 0 / 0 | `RUNNING` | 371.5 / 1175.1 / 1435.0 | 286.9 / 1136.5 | 30 | 1.24 | `p5` queued 11 min, then held a worker for the last 26 min without finishing |
| `p5-validate-ikwo-s11` | 96 | 95 / 0 | 1 / 0 | `REJECTED` | 251.3 / 821.1 / 1066.2 | 153.8 / 776.5 | 25 | 1.20 | |
| `p5-validate-retry-ikwo-s22` | 84 | 84 / 0 | 0 / 0 | none | 33.0 / 334.1 / 466.7 | 27.6 / 200.7 | 5 | 0.80 | Control |
| `p5-validate-ikwo-s33` | 108 | 107 / 0 | 1 / 0 | `REJECTED` | 314.6 / 991.7 / 1196.6 | 248.3 / 950.3 | 27 | 1.22 | |
| `p5-backlog-ikwo-s11` | 96 | 95 / 0 | 1 / 20 | `REJECTED` | 206.0 / 510.8 / 599.8 | 150.7 / 396.1 | 14 | 1.14 | The 20 429s fell on 6 jobs, which waited 37 s on average (max 84 s) before being accepted |
| `p5-backlog-ikwo-s22`, `-s33` | | | | | | | | | Not run: credit exhausted |

**5a, upload path, local Docker Compose** (`results/local-p5-upload-<mode>-<n>/`). The job trace `traces/local-p5-mixed-s11.csv` (39 jobs over 15 minutes, `dc`, `polys-10k`, `pts-1k`) ran through `scripts/run.sh local` while a second Locust process uploaded 1, 20, 100 and 500 MB files three times each (`traces/p5-uploads-only.csv`). API memory was sampled every 1–3 s (`api-mem-1s.csv`, from `tools/resources.py --interval 1`). The API container has no memory limit locally.

| Mode | Run | API memory min → max (MB) | Upload avg: 1 / 20 / 100 / 500 MB (ms) | `POST /jobs` p95 during the run (ms) | Uploads / jobs OK |
| --- | --- | --- | --- | --- | --- |
| `proxy-buffer` | `local-p5-upload-buffer-2` | 26 → **1,407** | 31 / 167 / 930 / 4,331 | 64 | 12/12, 39/39 |
| `proxy-stream` | `local-p5-upload-stream-1` | 17 → 58 | 20 / 136 / 556 / 2,764 | 72 | 12/12, 39/39 |
| `presigned` | `local-p5-upload-presigned-1` | 12 → 26 | 42 / 129 / 473 / 2,289 | 64 | 12/12, 39/39 |

`local-p5-upload-buffer-1` was discarded before commit: its uploads started after the job run had ended and the stack was down.

## Phase summary (5.4)

Methodology: 7 valid AWS runs in `gc-ikwo` (5b: `off` and `validate` on seeds 11, 22, 33; `backlog` on seed 11 only), on the T-overload traces `traces/p5-overload-s*.csv` (λ = 0.0551 jobs/s, 30 minutes; 96, 84 and 108 jobs; one 14 GiB `p5` job in s11 and s33, none in s22). 5a ran locally in three runs, one per `UPLOAD_MODE`. Chart: [`results/figures/p5-admission-s11.png`](results/figures/p5-admission-s11.png), queued jobs and accepted-job p95 turnaround over time on s11, `off` vs. `backlog`, with `validate` as a same-stack reference.

Observations:

- **`off` lets in a job that can't finish, and it ties up a worker for the rest of the run.** In both `off` runs with a `p5` job, it never reached a terminal state: it held a worker for 42 minutes (s11) and 26 minutes (s33) until the run's time limit, and the worker had to be restarted. On s33 that left 3 workers for the drain, and the last job finished 195 s later than under `validate`.
- **`validate` rejected every `p5` at the door (422), and turnaround improved where the comparison is fair.** On s33 (same stack, ρ 1.24 vs. 1.22), `validate` cut accepted-job p95 from 1,175 s to 992 s (−16%) and small-job p95 from 1,137 s to 950 s (−16%). On the s22 control, with no `p5` job, the two modes match within 3% (p95 343 s vs. 334 s), so the difference on s33 isn't run-to-run noise of that size. s11 isn't a fair `off`/`validate` comparison: `off` ran on Dec 8's faster workers (ρ 0.91 vs. 1.20).
- **`backlog` sent 429s when the predicted wait passed 600 s, and the accepted jobs' turnaround stayed near that target.** On s11 it sent 20 429s, which fell on 6 jobs (accepted after 37 s on average). Its slowest accepted job took 600 s, against 1,066 s under `validate` on the same stack; p95 was 511 s vs. 821 s, and the queue peaked at 14 jobs vs. 25. Part of that gap is load, though: the `backlog` run's workers needed 6% less time for the same jobs (ρ 1.14 vs. 1.20), and in overload, waits grow with how far ρ is above 1. One seed can't separate the two effects.
- **5a: carrying file bytes through the API costs memory in proportion to the upload.** Under `proxy-buffer`, the API went from 26 MB to 1,407 MB during the 500 MB uploads, about 2.8× the file. `proxy-stream` peaked at 58 MB and `presigned` at 26 MB (its idle level), and `presigned` was also the fastest (500 MB in 2.3 s vs. 2.8 s streamed and 4.3 s buffered). Job submissions weren't slowed in any mode locally (`POST /jobs` p95 64–72 ms), but the local API had no memory limit. On AWS the API task has 1 GB, so a 500 MB buffered upload would very likely run it out of memory and take its in-flight requests with it.

Outcome: **For 9.1, use `UPLOAD_MODE=presigned` and `ADMISSION=validate`.** `presigned` keeps file bytes out of the API entirely, so its memory doesn't depend on upload size, and it was the fastest mode. `validate` is the measured, repeatable win: it never accepts a job that can't succeed, it costs nothing when there's none (s22), and it improved s33's tail by 16%. `backlog` is promising (the slowest accepted job stayed at the 600 s target), but it rests on one seed with a load difference, and it depends on the queued-work counter, which has the race and the leak described in Limits. p9-best (#91, #96) ran before admission was merged and kept `ADMISSION=off`, and its T-fail trace never uploads, so neither knob could move its numbers. This outcome is the setting to carry forward, not a change to what p9-best measured.

Prediction versus result, one line per run type:

- **`p5-off`:** predicted that `p5` fails when the 20 GB disk fills, holding a worker 10–15 minutes. Wrong on both counts: it never failed or finished, and it held a worker for 26–42 minutes, until each run's time limit. With `LEASE_MODE=fixed-12h` and no heartbeat, the record doesn't show which stage it was in.
- **`p5-validate`:** predicted 422 for every `p5`, better small-job turnaround than `off` on s11 and s33, and a match on s22. Right on s33 (−16% small-job p95) and on s22 (within 3%). s11 can't be judged, because the `off` run used faster workers.
- **`p5-backlog`:** predicted few or no 429s, and the same as `validate`. Wrong: 20 429s on s11. The prediction assumed ρ ≈ 1.05 and a queue of 5–15 jobs, but Dec 9's slower workers put s11 at ρ ≈ 1.14–1.20, and the queue under `validate` reached 25, close to the roughly 30 jobs at which the predicted wait crosses 600 s. The counter also holds the running jobs' work, not just the queued jobs', so `backlog` crossed it sooner.
- **5a:** predicted `proxy-buffer` at 0.5–0.7 GB for a 500 MB upload, possibly out of memory on AWS; `proxy-stream` flat; `presigned` unaffected. Right in direction and wrong in size: buffer peaked at 1.4 GB, so on AWS's 1 GB API task an out-of-memory failure is likely, not just possible. Stream (58 MB) and presigned (26 MB) were as predicted.

Limits:

- `backlog` has one seed; s22 and s33 weren't run (credit). Its turnaround gain over `validate` is partly a load difference between the two runs.
- 5a ran on a laptop in Docker Compose, not on AWS: no ALB, no 1 GB memory limit, no t3.medium host, so the out-of-memory consequence on AWS is inferred, not measured. The acceptance item "the EC2 host is terminated" couldn't be met, because the host was never launched.
- The `off` s11 run is on a different stack from the other s11 runs (1.24–1.31× faster workers), so the chart's `off` line is not a like-for-like baseline.
- One run per configuration per seed; the s22 control (within 3%) is the only measure of run-to-run noise.

Findings for the counter (step 7.1) and admission (step 5.2):

- **Counter race:** `AddQueuedWork` (a plain `UpdateItem`) fails with `TransactionConflictException` when a worker's terminal transaction holds the same counter item. The API returns 500 and leaves the job's record `QUEUED` with no message (1 of about 870 submissions in these runs). Retrying on that error, or writing the record only after the counter update succeeds, would fix it.
- **Counter leak:** a job that never reaches a terminal state (here, the killed `p5` job) leaves its predicted work in the counter for good (819.29 s), which makes `backlog` predict longer waits from then on. Nothing corrects it; a lease or heartbeat-based correction would.
- **Fixed worker counts:** `ADMISSION=backlog` reads `WORKER_COUNT` from its environment, so with an autoscaler it would use the configured count, not the running one.

# Phase 6 runs (step 6.2-C)

Three runs in `gc-anton`, seed 11, on the Phase 4 trace `traces/p4-mixed-r2-s11.csv` (58 jobs, 42.2 GB of input, 30 minutes of arrivals, no chaos). Every run has the same total budget, 4 vCPU and 16 GB, cut into a different number of worker tasks. The other knobs are the `p9-best` set with `WORKER_CONCURRENCY=mem-budget` (a task starts a job only if the job's predicted memory and disk fit in what the task has left), `ADMISSION=off`, 20 GB of disk per task, `estimates.json` v1 and `--drain-s 900`.

## Phase 6 record

| Run | Shape | Exit | Succeeded | Small p95 (s) | Large p95 (s) | GB/h | $/GB | Most jobs at once on one task | Peak job memory (MB) | Peak job disk (GB) |
|---|---|---|---|---|---|---|---|---|---|---|
| `p6-h8-anton-s11` | 8 × (0.5 vCPU, 2 GB) | 3 (INCOMPLETE) | 56 of 58 | 422.4 | 695.7* | 59.7 | 0.008 | 4 | 1045 | 7.4 |
| `p6-m4-anton-s11` | 4 × (1 vCPU, 4 GB) | 0 (verified) | 58 of 58 | 321.2 | 1153.8 | 62.5 | 0.006 | 6 | 1054 | 7.4 |
| `p6-v2-anton-s11` | 2 × (2 vCPU, 8 GB) | 0 (verified) | 58 of 58 | 228.2 | 642.0 | 76.4 | 0.005 | 5 | 1054 | 7.4 |

No run had a failed job, a duplicate or an incorrect output, and every job ran exactly one attempt. \*The `p6-h8` large p95 covers 7 of its 9 large jobs. The other two (CA → fgdb and FL → shp) were still on their first attempt at the time limit, 24 and 16 minutes after they started, so the true figure is higher. Their final status was not captured before the stack was destroyed.

The plan's largest shape, 1 × (4 vCPU, 16 GB), could not run: the Learner Lab denies that task definition (`ecs:RegisterTaskDefinition`, explicit deny in a service control policy), the same block the Phase 2 profiling met. `p6-v2` is the fallback and the largest shape tested.

## Phase summary (6.3)

Methodology: one run per shape, same trace, account, seed and code path (`main` at `799e619` plus results commits). Latency counts SUCCEEDED jobs only. "Small" and "large" are the trace's size classes under `estimates.json` v1: 49 small jobs and 9 large ones (full California and Florida). Chart: [`results/figures/p6-shape-throughput-p95.png`](results/figures/p6-shape-throughput-p95.png) (`tools/p6_shape_chart.py`), GB/h on the left and small-job p95 on the right, one bar per shape.

Observations:

- **Fewer, larger tasks did better on every measure.** From 8 small tasks to 2 large ones, throughput rose from 59.7 to 76.4 GB/h (+28%), small-job p95 fell from 422 s to 228 s (−46%) and the cost per GB fell from $0.008 to $0.005. The 2-task run was also the quickest to finish: every job was terminal 228 s after the last arrival, against 669 s for 4 tasks and not at all inside 900 s for 8.
- **The reason is sharing, not memory.** Under `mem-budget` almost no job waited in the queue (median wait 0.1 s in every run); jobs waited on CPU inside a task instead. With 8 tasks the load spread unevenly: one task ran 4 jobs at once on half a vCPU while another never ran more than 1. Average worker CPU use was 32% with 8 tasks, 38% with 4 and 56% with 2, so the larger tasks put more of the same 4 vCPU to work. This is the pooling effect Phase 4 saw for split pools, at the level of a task.
- **Memory never bound.** The largest job peaked at about 1.05 GB of memory and 7.4 GB of disk in every shape, and no task was stopped for memory, even at 2 GB per task. For this catalog the memory budget is not the limiting resource; CPU is.
- **Largest job per format.** Full California (3.6 GB of GeoJSON) converted to all three formats in every shape:

| Shape | CA → gpkg (3.0 GB out) | CA → shp (1.0 GB out) | CA → fgdb (0.7 GB out) |
|---|---|---|---|
| 8 × (0.5 vCPU, 2 GB) | 545 s, 695 s | 601 s, 628 s | 472 s, 696 s; a third unfinished after 24 min |
| 4 × (1 vCPU, 4 GB) | 330 s, 1188 s | 471 s, 922 s | 279 s, 801 s, 1103 s |
| 2 × (2 vCPU, 8 GB) | 492 s, 539 s | 392 s, 643 s | 279 s, 321 s, 483 s |

  Times are processing time per job. The spread within one cell (279 s to 1103 s for the same conversion) is how many other jobs shared the task's CPU at the time, which is why the 4-task run has the worst large p95 of the three: one of its tasks ran 6 jobs at once.

Outcome: **`p9-best` stays at 4 × (1 vCPU, 4 GB), and the shape these runs favour is 2 × (2 vCPU, 8 GB).** `p9-best` has to match the `p1-base` budget and shape for the before-and-after comparison, and it was assembled and run before these Phase 6 runs. If the pool were re-cut for production, these runs say to use the fewest, largest tasks the account allows (here 2 vCPU and 8 GB), keep `mem-budget`, and cap the jobs per task by CPU as well as memory, since memory alone let 6 jobs share one vCPU.

Prediction versus result: none. No prediction was written before these runs, so the Outcome is read off the measurements.

Limits: one seed and one run per shape, so differences of a few percent (59.7 against 62.5 GB/h) are within noise; the ordering of small-job p95 and of the 2-task run's throughput is the part to rely on. The 8-task run is INCOMPLETE, which flatters its large p95. Fewer tasks also means a larger share of the pool is lost when one task dies; these runs had chaos off and do not measure that. The trace's offered load (about 85 GB/h over 30 minutes) is above what any shape converted, so all three ran with a backlog.

# Phase 7 runs (step 7.3-C)

Five runs in `gc-anton`, seed 11, on one burst trace, `traces/burst-s11.csv`: 145 jobs and 85.9 GB of input in three bursts of about 3 minutes each (starting 300, 780 and 1260 s into the replay, 44–54 jobs per burst), with nothing in the first 5 minutes and about 5 minutes between bursts. No chaos. The knobs are the `p9-best` set (4 jobs per task, 1 vCPU and 4 GB per task) with only `SCALER` changed. The scaler runs use `SCALER_MIN=1`, `SCALER_MAX=4` and `SCALER_COOLDOWN=out=60,in=180,band=0.1`, with each signal's default target (CPU 60%, 4 queued messages per task, 1.0 for backlog-work). At most 4 worker tasks ran (4 vCPU, under the lab's cap of 5 that Terraform enforces). The code is the autoscaler branch (`feat/7.2-autoscaler`).

## Phase 7 record

| Run | `SCALER` | Time limit after last arrival (s) | Exit | Succeeded | Small p95 (s) | Large p95 (s) | GB/h | Scale-out decided at (s) | 4 tasks running at (s) | Peak queued jobs | Worker time (task-min) |
|---|---|---|---|---|---|---|---|---|---|---|---|
| `p7-fixed-anton-s11` | `fixed` (4) | 1800 | 0 (verified) | 145 of 145 | 488.1 | 1575.2 | 152.7 | n/a | 0 | 19 | 156 |
| `p7-cpu-anton-s11` | `cpu` | 900 | 3 (INCOMPLETE) | 127 of 145 | 804.2 | 1567.7 | 86.4 | 446 | 576 | 52 | 128 |
| `p7-msgs-anton-s11` | `backlog-msgs` | 1800 | 3 (INCOMPLETE) | 143 of 145 | 1139.2 | 1996.9 | 109.5 | 338 | 468 | 52 | 169 |
| `p7-work-anton-s11` | `backlog-work` | 1800 | 3 (INCOMPLETE) | 142 of 145 | 903.4 | 2142.8 | 97.3 | 384 | 514 | 33 | 178 |
| `p7-work-noprotect-anton-s11` | `backlog-work`, `SHUTDOWN_MODE=ignore` | 1800 | 3 (INCOMPLETE) | 140 of 145 | 1121.1 | 1889.3 | 91.1 | 384 | 514 | 52 | 189 |

Times are seconds since the replay started; the first job arrives at 302 s. No run had a failed job, a duplicate or an incorrect output. Worker time is running tasks integrated from the replay start to the run's end (`tools/p7_scaling_chart.py`). `p7-fixed` finished every job 897 s after the last arrival; the other four stopped at their time limit with large jobs still running. In `p7-work`, one job was left `QUEUED` because `POST /jobs` returned HTTP 500 after the job record was written (a DynamoDB `TransactionConflictException` while adding queued work); the same happened once in the `p9-best` runs.

## Phase summary (7.4)

Methodology: one run per policy on the same trace, account and seed. Latency counts SUCCEEDED jobs only. `p7-cpu` ran with the 900 s limit and the others with 1800 s, so its counts are not comparable with theirs; its latency and scale-out timing are. Chart: [`results/figures/p7-scaling-tasks-queue.png`](results/figures/p7-scaling-tasks-queue.png) (`tools/p7_scaling_chart.py`), one panel per policy, running worker tasks as a line and queued jobs (visible messages on the job queues) as an area. Dollar cost is not compared between policies: each `costs.csv` row also covers that run's deploy, staging wait and verify, which differ from run to run, so worker time is used instead.

Observations:

- **The fixed pool won on every measure, including worker time.** It finished all 145 jobs with a small-job p95 of 488 s, using 156 task-minutes. Every scaler had a small-job p95 of 804–1139 s (1.6–2.3× worse), a peak queue of 33–52 jobs against 19, and had not finished 30 minutes after the last arrival. The three 1800 s scaler runs used 169–189 task-minutes, more than the fixed pool, for 8–18% less finished input.
- **Starting at one task is what cost them.** The scalers decided to scale out 36–144 s after the first job arrived and had 4 tasks running 166–274 s after it, about as fast as a 60 s scale-out cooldown and a roughly 70 s task start allow. But the first burst is 44 jobs in 3 minutes, so a backlog formed before the new tasks arrived, and it never cleared: the median small job of the first burst took 133–282 s, against 43 s on the fixed pool.
- **The scalers never used the gaps.** The queue did not empty between bursts, so no policy scaled in until after the last burst (the first scale-in was 2508 s in). In the chart every scaler is a fixed pool of 4 that started late and then ran longer. The saving an autoscaler is for, fewer tasks in quiet periods, was limited to the first 5 minutes.
- **The backlog hurt large jobs most.** With `SCHED_POLICY=small-first`, large jobs wait until the small queue is empty, so under a standing backlog they started late and ran several at once on a task. Their median processing time was 492 s on the fixed pool and 634–1242 s in the scaler runs. In the two backlog-work runs one task had 3 and 4 attempts fail within about 20 seconds while it ran four California and Florida jobs at once; every one retried and succeeded or was still running at the limit. I think the task's 20 GB disk filled (one California job alone peaks at 7.4 GB), but that was not confirmed.
- **The signals cannot be ranked from these runs.** `backlog-msgs` decided first (338 s), `backlog-work` next (384 s) and `cpu` last (446 s), which fits what each one measures. But the two backlog-work runs are the same policy until their first scale-in, more than 45 minutes in, and their small-job p95s are 903 s and 1121 s and their peak queues 33 and 52. That is the run-to-run spread, and it is as wide as the difference between the signals.
- **Scale-in protection did its job.** With protection (`p7-msgs`, `p7-work`), 5 scale-in steps stopped no running job. Without it, the single scale-in (4 → 3, 3104 s in) stopped a task that held 3 large jobs with up to 18 minutes of work done; all three restarted from zero, and the run ended with 5 jobs unfinished against 2–3. Fenced commits kept the outputs correct either way (0 duplicates, 0 incorrect outputs).

Outcome: **For 9.1, use `SCALER=fixed` with `SCALER_COOLDOWN=none`.** `p9-best` runs at its 4-task cap for the whole trace, so an autoscaler capped at 4 cannot help it, and on a bursty trace every autoscaler tested was slower and no cheaper than holding 4 tasks. If autoscaling is used, keep `SHUTDOWN_MODE=drain` with scale-in protection, use a backlog signal rather than CPU (it reacts 1–2 minutes sooner), and do not start from 1 task for bursts this size.

Prediction versus result: none. No prediction was written before these runs, so the Outcome is read off the measurements.

Limits: one seed and one run per policy, and the two backlog-work runs show how far two runs of one policy can differ. Only one cooldown setting and one minimum (1 task) were run, so the result is about this configuration: a higher minimum or a shorter scale-out cooldown was not tested. The trace offers about 215 GB/h during its 24 minutes of arrivals, above what 4 tasks convert (about 150 GB/h), so even the fixed pool ran with a backlog; a trace with longer quiet periods would favour the scalers more. `p7-cpu` has no scale-in data because its run ended first. Queued jobs in the chart are messages, not predicted work.
