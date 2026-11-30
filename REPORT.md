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
| p9-best (after) | | | | | | | | | | |

Medians over seeds 11, 22 and 33, with the range in brackets (`tools/analyze.py`). Latency counts SUCCEEDED jobs only, so the 7–37 jobs per run that never finished are not in the p95s. \*Large p95 rests on 1–3 finished large jobs per run.

**Run notes.** The runs used `--drain-s 900` (15 minutes), not the 30 minutes in the methodology above, so all three fit one Learner Lab session; `p9-best` must use the same value. All three ended INCOMPLETE. At baseline the queue never empties, because poison and redelivered jobs keep coming back, so between seeds the job queue was purged and the worker service redeployed. Each run started from empty queues and fresh workers.

**Compare:**

1. **Duplicates: worse than predicted.** 20–33 jobs per run converted to the end more than once, against a predicted 8–18 (40–60% of the 20–30 jobs over 30 s). Jobs that are small on paper also ran past the 30 s visibility timeout, because four jobs shared one vCPU and the backlog kept every slot busy.
2. **Disk-full and OOM: not seen.** No task stopped for memory, the largest attempt peaked at 4.5 GB of disk and 0.7 GB of memory, and the only non-poison errors were 2 `PACKAGE_FAILED` in seed 33. The prediction assumed several California copies would run on one task. In practice the California jobs arrived late in the trace (549–1171 s), behind a backlog, and most were still QUEUED or RUNNING when the drain ended, so copies never piled up.
3. **Head-of-line blocking: far worse than predicted.** Small p95 was 835–1335 s against a predicted 2–5 minutes, and 1–27 jobs per run never started at all. This is overload, not just blocking. The traces offer 38–55 GB in 20 minutes (115–165 GB/h), but the system converted about 50 GB/h, partly because duplicates spent capacity on work already done. ρ 0.7 was computed from `estimates.json`, which was profiled with one job per task and no duplicates, so the real utilisation was well above 1.
4. **Poison jobs never left: as predicted, but with far fewer attempts.** Every P1, P2 and P4 job was still RUNNING at the end, with 2–6 attempts each, not the predicted 30–60: with every slot busy, a returned poison message waited for a free worker. P6 converted to GeoPackage (seed 11), as the prediction allowed.
5. **Crashes: as predicted.** Workers exited and ECS replaced them (2, 4 and 2 task restarts). Attempts with no recorded outcome (crashed, killed alongside a crash, or still running when the drain ended) were 24, 32 and 24.
6. **Incorrect outputs: as predicted, on every run.** verify flagged 23–35 jobs per run, mostly `status_regression` (a later attempt after a success), plus 4–8 `mixed_attempt` (a stale upload overwrote the committed object). They appeared on every seed, not only where California jobs ran.
7. **Healthy jobs failed: 0, as predicted.** Nothing is permanent at baseline, so the damage shows up as duplicates, latency and unfinished jobs instead.

# Phase 2 predictions (step 2.2-B)

Fill every **Prediction** before the first `p2-`* run, then leave those paragraphs alone. Fill **Compare** at step 2.4 from `results/p2/<run>/profile.csv`. AWS numbers only (`gc-samuel`). One rep per cell. A full-size conversion over 20 minutes is not repeated.

Columns to compare: `wall_ms` (ogr2ogr only), `peak_rss_mb` (that process), `peak_disk_mb` (input + output, plus the zip for Shapefile and FileGDB), output bytes ÷ input bytes, `error`.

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

**Compare (2.4).** Chart: 

Slope actually seen, per format: 

1 GB actually needed, per format: 

What limited each format: 

Gap from the prediction: 

## p2-shape

About 300 MB each, same three formats. S1 is the control (many small polygons). The others isolate one cost.

**Prediction.** Relative to S1:

- S2 (most features per byte, points, no attributes): Slower, more features per byte.
- S3 (few polygons, ~10,000 vertices each): Slower per feature, not much longer than S1 because the overall size is smaller.
- S4 (fifty numeric fields): Similar to S1 but slower due to extra fields.
- S5 (extra coordinate digits, fewer features): Coordinate digits do not add extra work, and fewer features mean this should be faster than S1. 
- S6 (strings longer than 254 characters): Shapefile will fail here, other formats will be faster because it has fewer features..

**Compare (2.4).** Order actually seen: 

Failure actually seen: 

Gap from the prediction: 

## p2-gdal-gpkg

Same GeoPackage files as the `defaults` column of `p2-size`, with `GDAL_PROFILE=gt1` (one transaction per feature). `tuned` is step 2.3.

**Prediction.** Wall time versus `defaults`: Time will be increased compared to the defaults. There is less ability to batch the work, so more effort and time on behalf of the file system. 

Peak RSS versus `defaults`: I think this will stay relatively the same because its the same amount of data per file. 

**Compare (2.4).** Wall-time ratio (gt1 ÷ defaults) on the files that ran: 

Peak RSS: 

Gap from the prediction: 

## p2-limits

`SHP_LIMIT_MODE=none`. The 2 GB cap is on the Shapefile output, not the GeoJSON. Florida is ~2.0 GiB in. California is ~3.6 GB in.

**Prediction.** Florida Shapefile: Based on v0 estimates, this should be successful.

California Shapefile: This will be close to being over the limit, and may fail. 

GeoPackage and FileGDB on those same files: Both pass.

**Compare (2.4).** Florida: 

California: 

Gap from the prediction: 

## p2-stream

`ca-1m-seq` and `ca-all-seq` against the matching download rungs in `p2-size`. Streaming reads the input from S3 instead of writing `in.geojson` first. `INPUT_MODE=stream` is not implemented yet.

**Prediction.** Peak disk versus the download: Disk would be significantly lower because we no longer need to download an entire fil e. Because INPUT_MODE=stream does not exist as a valid option, these runs will fail. 

Wall time versus the download: Probably longer given the need for context switching, if implemented.

**Compare (2.4).** What ran: 

Peak disk and wall time versus the download: 

Gap from the prediction: 

## Phase summary (2.4)

Methodology: Profiling ran as `TASK_SHAPE=1x2-8-20gb` (1 × 2 vCPU, 8 GB, 20 GB), not the plan's 1 × 4 vCPU, 16 GB, 100 GB — AWS Learner Lab credentials blocked the larger shape. That was enough: across the successful cells, `cpu_s` tracked wall time (ogr2ogr stays near single-threaded), peak RSS stayed under 1.1 GB, and peak disk stayed under 7.4 GB, so the smaller shape did not bind. `p2-size-samuel-s11` failed at collection (`INCOMPLETE`); use `p2-size-retry-samuel-s11` for the size ladder. `p2-stream` refused at preflight (`INPUT_MODE=stream` not implemented).

Observations: 

Outcome: 

Prediction versus result, one gap per run: 
