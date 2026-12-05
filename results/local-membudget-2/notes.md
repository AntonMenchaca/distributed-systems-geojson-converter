# local-membudget-1 / -2: WORKER_CONCURRENCY=mem-budget on Compose (step 6.1-C)

One local worker, `WORKER_CONCURRENCY=mem-budget TASK_MEMORY_MB=420` (default `TASK_DISK_MB=20480`).
After the 256 / 2048 MiB reserves the budget is 164 MB / 18432 MB (`starting worker` log line).
Local datasets predict 55-75 MB per job (`est_mem_mb`), so the budget fits two jobs at a time;
a tight task on purpose, since the default 4096 MB would never bind on these inputs.

| run | trace | jobs | verify | peak concurrent jobs (started_at .. committed_at) |
|-----|-------|------|--------|---------------------------------------------------|
| local-membudget-1 | `traces/sample.csv` (30 jobs, pts-1k / polys-10k / dc, all formats) | 30 SUCCEEDED | passed | 2 |
| local-membudget-2 | `trace.csv` here (12 jobs mixing dc with pts-1k / polys-10k, all within 0.6 s) | 12 SUCCEEDED | passed | 2 |

No `waiting for budget` lines: with two jobs running, less than the smallest job (55 MB) is
left, so the loop stops receiving (`Budget.Free` = 0) instead of taking a message it would
have to hold. Verify for run 1 is in `results/local-membudget-1/verify.json`.
