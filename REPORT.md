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

| Run | Seed | Small p50 / p95 / p99 turnaround (s) | Large p50 turnaround (s) | Notes |
| --- | --- | --- | --- | --- |
| `p4-shared-fcfs` | 11 / 22 / 33 | | | |
| `p4-shared-small-first` | 11 / 22 / 33 | | | |
| `p4-shared-weighted` | 11 / 22 / 33 | | | |
| `p4-split` | 11 / 22 / 33 | | | |

**Compare (4.4):**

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
