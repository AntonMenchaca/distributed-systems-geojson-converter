# local-queuedwork-1: the queued-work counter returns to 0 after a run drains (step 7.1-C)

A local check of acceptance 2 for 7.1, not an experiment. Compose (LocalStack SQS and S3,
DynamoDB Local), one local worker, branch `feat/7.1-queued-work-counter` at `f0a116d`, run on
2026-12-06 as a separate Compose project with no host ports.

Knobs: `QUEUE_LAYOUT=by-size`, `SCHED_POLICY=small-first`, `LEASE_MODE=heartbeat`,
`COMMIT_MODE=fenced`, `ERROR_CLASSIFY=gdal`, `CHAOS_ENABLED=1`. Trace: `traces/local-fail-s11.csv`
(430 jobs, with `crash_at` and `pause_s` chaos and the poison files), replayed with
`tools/replay.py --run-id local-queuedwork-1`.

Read from DynamoDB Local with consistent reads after the replay reported every job terminal:

| | value |
|---|---|
| jobs | 430: 429 `SUCCEEDED`, 1 `FAILED` (`p1.geojson`, permanent under `ERROR_CLASSIFY=gdal`) |
| jobs retried (epoch > 1) | 61, up to epoch 3; 493 attempt records in all |
| `est_work_s` added at enqueue (sum over the run's jobs) | 252.681 s, all on `jobs-small` |
| jobs with `work_released_at` set | 430 of 430 |
| `queued_work#jobs-small` after the run | **0.000000** |
| counter's `updated_at` | 2026-12-06T17:15:37.854Z, 2 ms after the last `committed_at` (17:15:37.852Z) |

So every job's work was added once and subtracted once, including the 61 retried jobs (crashed
or paused attempts whose stale commits the fence rejected) and the permanent failure. The
counter went back to exactly 0, not just 0 ± 1 s, when the last job committed.

Not covered here: `jobs-large`. Every local dataset is predicted under `small_threshold_s`, so
by-size routes all of them to `jobs-small`; the large pool's counter was never created. The
large path is the same code with a different pool name, and the jobstore tests cover both.
The run was done three times (the first two to fix the read-back script); all three ended at
0.000000 with the same 429 `SUCCEEDED` / 1 `FAILED` (the retry count above is from the third).
