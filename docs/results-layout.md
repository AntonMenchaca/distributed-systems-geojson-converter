# Results layout

Every run writes one folder, `results/<phase>/<run>/`. A results folder is **never edited after its run**; a rerun gets a new run name.

- `<phase>`: `local`, `p1`, `p2`, ... `p9` (local Compose runs go under `results/local-*`).
- `<run>`: the run name. It is the `run_id` on every job record and part of every output's S3 key and file name, so it uses only lowercase letters, digits and dashes, at most 63 characters (the API rejects anything else). Format: `<phase>-<change>-<owner>-s<seed>`:
  - `<phase>`: the folder above (`p1` … `p9`).
  - `<change>`: `base` when every knob is at its **Baseline** in [`knobs.md`](../knobs.md); otherwise the one knob changed and its value, shortened, e.g. `lease-fixed12h`, `commit-fenced`, `concurrency-mem-budget`.
  - `<owner>`: whose account ran it: `anton`, `ikwo` or `samuel` (the Terraform `prefix` without `gc-`).
  - `<seed>`: the trace seed.

  Examples: `p1-base-anton-s11`, `p3-lease-fixed12h-ikwo-s22`. Local Compose runs only need the character rule, e.g. `local-sample-1`.

## Outputs in S3

Every SUCCEEDED job has exactly one output object, named so the file alone says which run, dataset and job produced it:

```
outputs/<run>/<job_id>/<run>_<dataset>_<first 8 characters of job_id>.gpkg | .shp.zip | .gdb.zip
```

- With `COMMIT_MODE=fenced` the object sits one level deeper, `outputs/<run>/<job_id>/attempt-<epoch>/<same file name>`, and a stale attempt deletes its own object when its commit is rejected. `blind` uses the shared key above.
- `<dataset>` is the input file's name (`datasets/dc.geojson` → `dc`). The layer inside the file is the dataset too, with any character FileGDB does not allow replaced by `_` (`polys-10k` → `polys_10k`).
- Shapefile and FileGDB outputs are zipped; GDAL opens `.shp.zip` and `.gdb.zip` without unzipping. Zipping is timed as `package_ms`, apart from `convert_ms`.
- Each object's S3 user metadata repeats `run-id`, `job-id`, `dataset-id` and `output-format`.
- Outputs live only in the account's bucket and are deleted by `terraform destroy`; a run's lasting record is its results folder (`verify.json` checks every output).

A profiling run (`PROFILE=1` on the worker) also writes one object per job:

```
profiles/<run>/<job_id>.csv
```

Each object is one header and one row. A later attempt of the same job replaces that object. `tools/collect.py` downloads every object under the prefix and writes `profile.csv` in the results folder, with the header once. Those objects are deleted with the stack, same as the outputs. A run that did not profile has no objects there, and no `profile.csv`.

## Files in every AWS run folder

| File | Written by | Contents |
|------|------------|----------|
| `config.json` | `scripts/run.sh` | `run_id, phase, owner, account_prefix, git_sha, gdal_version, trace_file, seed, knobs{...}, task_defs{...}, started_at`, plus the `estimates.json` `version` |
| `jobs.csv` | `tools/collect.py` | one row per job record (DynamoDB export by the `run_id` index), plus `attempt_count`, `finished_attempts` (attempts that converted to the end; more than one is a duplicate), `last_outcome` and the latency metrics `queue_wait_s`, `processing_s`, `turnaround_s`, `slowdown` (definitions in `collect.py`) |
| `attempts.csv` | `tools/collect.py` | one row per attempt of each job: `run_id, job_id, epoch, task_id, started_at, ended_at, outcome, error_code, peak_rss_mb, cpu_s, peak_disk_mb`. The job record's attempts list, kept because the table is destroyed with the stack |
| `queues.csv` | sampler | SQS visible / in-flight per queue over time |
| `tasks.csv` | sampler | ECS task start and stop times per service |
| `events.csv` | `run.sh`, chaos tools | timestamped run events (start, kill, drain, end) |
| `resources.csv` | sampler | Container Insights CPU and memory per task |
| `scaling.csv` | autoscaler, joined by `tools/collect.py`, and only when `SCALER` is `cpu`, `memory`, `backlog-msgs` or `backlog-work` | one row per worker pool per 10 s tick: `ts, pool, service, signal, value, target, current, running, desired_raw, desired_clamped, desired, action, reason`. `value` is the signal per running task; `current` is the service's desired count before the tick; `desired_raw` = ceil(max(running, 1) × value / target), `desired_clamped` is that within `SCALER_MIN`..`SCALER_MAX`, and `desired` is what the service was set to after the `SCALER_COOLDOWN` band and cooldowns. `action` is `out`, `in`, `none` (already at the count), `hold` (a rule held a change, or the signal was unavailable; `reason` says which) or `error` (ECS refused). Empty cells were not computed. The autoscaler copies its rows to `scaling/<started>-<host>.csv` in the bucket, one object per process start; `collect.py` keeps the rows between the run's start and end. Absent for `fixed` and `native` |
| `locust_*.csv` | Locust | submit-side stats only; latency never comes from here |
| `verify.json` | `tools/verify.py` | per-job output checks; the run fails on any failure |
| `profile.csv` | `tools/collect.py`, and only when `profiles/<run>/` has objects | one row per profiled job, joined from `profiles/<run>/<job_id>.csv`: `run_id, job_id, dataset_id, output_format, gdal_profile, input_bytes, output_bytes, max_shp_component_bytes, output_features, wall_ms, package_ms, cpu_s, peak_rss_mb, peak_disk_mb, ogrinfo_ms, error`. `peak_rss_mb` is the larger of the /proc sample peak and rusage, rounded up to whole MiB. `peak_disk_mb` is the whole job directory, same rounding (1 s ticker plus a final sample). `max_shp_component_bytes` is the larger of `.shp`/`.dbf` before zip, empty for other formats. `error` is empty on success. A cell is empty when that stage did not run. Absent when the run did not profile |

`profile.csv` and `scaling.csv` are the exceptions to the table above: a run with profiling off, or with no autoscaler, does not get the file. Local Compose runs use the same collector, so the file lands in `results/<run>/` there too.

A run that could not finish has an `INCOMPLETE` file in its folder explaining why.

## Shared files

- `results/costs.csv`: `run_id,owner,account_prefix,started_at,ended_at,task_hours,vcpu_hours,gb_hours,usd`, one row per run. `tools/cost.py` writes AWS rows: Fargate vCPU- and GB-hours plus load-balancer hours, from the end of the account's previous row (or its stack's first task) to the run's end. Work outside the stack (e.g. an EC2 instance) is added by hand.
- `results/figures/<run>.png`: the run's turnaround CDF, from `tools/analyze.py` (kept outside the run folder, which is never edited).

## Statistics

- Headline comparisons: seeds `11`, `22`, `33`; report the median with min–max.
- Exploratory runs: seed `11` only.
- p99 only for classes with 100 or more jobs.
- Latency always comes from job-record timestamps.
