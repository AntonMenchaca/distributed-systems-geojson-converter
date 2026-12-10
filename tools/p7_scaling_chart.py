"""Running worker tasks and queued jobs over time, one panel per scaling policy: the chart and the
numbers for the Phase 7 summary (7.4).

    python tools/p7_scaling_chart.py

Reads each run folder's events.csv, scaling.csv (the autoscaler's decisions; absent for SCALER=fixed,
which holds its 4 tasks), queues.csv and jobs.csv, prints the figures REPORT.md quotes, and saves
results/figures/p7-scaling-tasks-queue.png. Figures live outside the run folders, which are never
edited after their run.

    time           seconds since the replay started.
    running tasks  the `running` column of scaling.csv (one row every 10 s).
    queued jobs    visible messages on the job queues (jobs, jobs-small, jobs-large), not the DLQs.
    worker time    running tasks integrated from the replay start to the run's end (time limit or
                   all jobs terminal), in task-minutes. costs.csv is not used for this: its window
                   also covers the deploy, staging and verify, which differ from run to run.
"""
from __future__ import annotations

import argparse
import csv
import sys
from collections import defaultdict
from pathlib import Path

from analyze import percentile, read_jobs, turnarounds
from sampling import parse_iso

REPO = Path(__file__).resolve().parents[1]
OUT = REPO / "results/figures/p7-scaling-tasks-queue.png"
FIXED_TASKS = 4

RUNS = [
    ("fixed (4 tasks)", "results/p7/p7-fixed-anton-s11"),
    ("cpu", "results/p7/p7-cpu-anton-s11"),
    ("backlog-msgs", "results/p7/p7-msgs-anton-s11"),
    ("backlog-work", "results/p7/p7-work-anton-s11"),
    ("backlog-work, no scale-in protection", "results/p7/p7-work-noprotect-anton-s11"),
]


def read(path: Path) -> list[dict]:
    if not path.exists():
        return []
    with path.open(newline="") as f:
        return list(csv.DictReader(f))


def load(run_dir: Path) -> dict:
    events = {r["event"]: parse_iso(r["timestamp"]) for r in read(run_dir / "events.csv")}
    t0 = events["replay_start"]
    end = events.get("time_limit") or events["all_terminal"]
    rel = lambda ts: (parse_iso(ts) - t0).total_seconds()
    end_s = (end - t0).total_seconds()

    scaling = read(run_dir / "scaling.csv")
    if scaling:
        tasks = [(rel(r["ts"]), int(r["running"])) for r in scaling]
        actions = [(rel(r["ts"]), r["action"], int(r["desired"])) for r in scaling if r["action"] in ("out", "in")]
    else:
        tasks, actions = [(0.0, FIXED_TASKS), (end_s, FIXED_TASKS)], []

    queued: dict[str, int] = defaultdict(int)
    for r in read(run_dir / "queues.csv"):
        if "dlq" not in r["queue"]:
            queued[r["ts"]] += int(r["visible"])
    queue = sorted((rel(ts), n) for ts, n in queued.items())

    area, prev = 0.0, None
    for t, n in tasks + [(end_s, tasks[-1][1])]:
        if prev is not None:
            a, b = max(prev[0], 0.0), min(t, end_s)
            if b > a:
                area += prev[1] * (b - a)
        prev = (t, n)

    jobs = read_jobs(run_dir)
    done_gb = sum(int(j["input_bytes"]) for j in jobs if j["status"] == "SUCCEEDED") / 1e9
    return {
        "tasks": tasks, "queue": queue, "actions": actions, "end_s": end_s,
        "limit": "time_limit" in events, "replay_end_s": (events["replay_end"] - t0).total_seconds(),
        "task_min": area / 60, "done_gb": done_gb, "jobs": len(jobs),
        "succeeded": sum(1 for j in jobs if j["status"] == "SUCCEEDED"),
        "small_p95": percentile(turnarounds(jobs, "small"), 95),
        "large_p95": percentile(turnarounds(jobs, "large"), 95),
        "peak_queue": max(n for _, n in queue),
    }


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--out", type=Path, default=OUT)
    args = ap.parse_args(argv)

    data = [(label, load(REPO / path)) for label, path in RUNS]
    for label, d in data:
        steps = ", ".join(f"{a} to {n} at {t:.0f} s" for t, a, n in d["actions"]) or "none"
        print(f"{label}: {d['succeeded']}/{d['jobs']} succeeded, {d['done_gb']:.1f} GB done, "
              f"window {d['end_s']:.0f} s{' (time limit)' if d['limit'] else ''}, "
              f"worker time {d['task_min']:.0f} task-min, {d['task_min'] / d['done_gb']:.2f} task-min/GB, "
              f"mean tasks {d['task_min'] * 60 / d['end_s']:.2f}, peak queue {d['peak_queue']}, "
              f"small p95 {d['small_p95']:.1f} s, large p95 {d['large_p95']:.1f} s; scaling: {steps}")

    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    x_max = max(d["end_s"] for _, d in data)
    q_max = max(d["peak_queue"] for _, d in data)
    fig, axes = plt.subplots(len(data), 1, figsize=(10, 2.1 * len(data)), sharex=True)
    for ax, (label, d) in zip(axes, data):
        right = ax.twinx()
        right.fill_between([t for t, _ in d["queue"]], [n for _, n in d["queue"]], step="post",
                           color="tab:orange", alpha=0.35, linewidth=0)
        right.set_ylim(0, q_max * 1.1)
        right.set_ylabel("queued jobs", fontsize=8, color="tab:orange")
        right.tick_params(axis="y", labelsize=8, colors="tab:orange")
        ax.step([t for t, _ in d["tasks"]], [n for _, n in d["tasks"]], where="post", color="tab:blue", linewidth=1.8)
        ax.set_ylim(0, 4.6)
        ax.set_yticks([0, 1, 2, 3, 4])
        ax.set_ylabel("running tasks", fontsize=8, color="tab:blue")
        ax.tick_params(axis="y", labelsize=8, colors="tab:blue")
        ax.axvline(d["replay_end_s"], color="gray", linestyle=":", linewidth=1)
        ax.axvline(d["end_s"], color="black", linestyle="--", linewidth=1)
        ax.set_xlim(0, x_max * 1.02)
        ax.set_zorder(right.get_zorder() + 1)
        ax.patch.set_visible(False)
        finish = "time limit" if d["limit"] else "all jobs done"
        ax.set_title(f"{label}: {d['succeeded']}/{d['jobs']} finished, small p95 {d['small_p95']:.0f} s "
                     f"(dashed line: {finish})", fontsize=9, loc="left")
    axes[-1].set_xlabel("seconds since the replay started (dotted line: last arrival)", fontsize=9)
    fig.suptitle("Phase 7: running worker tasks (line) and queued jobs (area) per scaling policy, burst-s11", fontsize=10)
    fig.tight_layout()
    args.out.parent.mkdir(parents=True, exist_ok=True)
    fig.savefig(args.out, dpi=120, bbox_inches="tight")
    print(f"chart: {args.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
