"""Duplicates and restart delay per lease mode: the numbers and the chart for the Phase 3 summary (3.6).

    python tools/p3_lease_chart.py
    python tools/p3_lease_chart.py --heartbeat results/p3/p3-lease-heartbeat-r2-samuel-s11 --fixed-12h results/p4/<run>

Reads each run folder's jobs.csv, attempts.csv and tasks.csv, prints the figures REPORT.md quotes, and
saves results/figures/p3-lease-duplicates-recovery.png (figures live outside the run folders, which
are never edited after their run). A mode with no run (fixed-12h by default) is left out of the table and chart.

    duplicates     jobs converted more than once (finished_attempts > 1), the same count as analyze.py.
    lost attempt   an attempt with no outcome, on a worker task whose stopped_at is later than the attempt's
                   start: the task died while it ran the job (a crash, or a neighbour's crash).
    restart delay  for a lost attempt, the start of the job's next attempt minus the task's stopped_at: how long
                   the lease took to hand the job to a worker again, including the wait for a free slot.
    covered        the next attempt had already started when the task died. A copy of the job was running
                   elsewhere, so nothing waited. This is what duplicates buy; it is not a delay of 0.
    not restarted  a lost attempt with no later attempt: the job was still waiting when the run ended.

Attempts with no outcome on a task that never stopped (still running at the end of the run) are not lost.
"""
from __future__ import annotations

import argparse
import csv
import statistics
import sys
from pathlib import Path

from analyze import read_jobs
from sampling import parse_iso

REPO = Path(__file__).resolve().parents[1]
FIGURES = REPO / "results/figures"
OUT = FIGURES / "p3-lease-duplicates-recovery.png"

# p1-base is the fixed-30s reference (gc-anton, three seeds); 3a and 3b are the heartbeat runs on the
# same fail-s11 trace (gc-samuel). No chaos run of fixed-12h exists (the p4 runs have no chaos).
DEFAULT_RUNS = {
    "fixed-30s": ["results/p1/p1-base-anton-s11", "results/p1/p1-base-anton-s22", "results/p1/p1-base-anton-s33"],
    "heartbeat": ["results/p3/p3-lease-heartbeat-r2-samuel-s11", "results/p3/p3-commit-fenced-samuel-s11"],
    "fixed-12h": [],
}
COLORS = {"fixed-30s": "tab:red", "heartbeat": "tab:green", "fixed-12h": "tab:blue"}


def read_rows(path: Path) -> list[dict]:
    with path.open(newline="") as f:
        return list(csv.DictReader(f))


def duplicates(run_dir: Path) -> int:
    return sum(1 for j in read_jobs(run_dir) if int(j.get("finished_attempts") or 0) > 1)


def lost_attempts(run_dir: Path) -> dict:
    """delays (seconds), plus how many lost attempts were covered by a running copy or not restarted."""
    stopped = {t["task_id"]: t["stopped_at"] for t in read_rows(run_dir / "tasks.csv") if t["stopped_at"]}
    by_job: dict[str, list[dict]] = {}
    for a in read_rows(run_dir / "attempts.csv"):
        by_job.setdefault(a["job_id"], []).append(a)
    out = {"delays": [], "covered": 0, "not_restarted": 0}
    for attempts in by_job.values():
        attempts.sort(key=lambda a: int(a["epoch"]))
        for i, a in enumerate(attempts):
            if a["outcome"] or a["task_id"] not in stopped:
                continue
            died = parse_iso(stopped[a["task_id"]])
            if died < parse_iso(a["started_at"]):
                continue
            if i + 1 == len(attempts):
                out["not_restarted"] += 1
                continue
            delay = (parse_iso(attempts[i + 1]["started_at"]) - died).total_seconds()
            if delay < 0:
                out["covered"] += 1
            else:
                out["delays"].append(delay)
    return out


def summarize(runs: dict[str, list[Path]]) -> dict[str, dict]:
    """Per mode: each run's duplicates, and the lost attempts pooled over the mode's runs."""
    result = {}
    for mode, dirs in runs.items():
        pooled = {"delays": [], "covered": 0, "not_restarted": 0}
        for d in dirs:
            one = lost_attempts(d)
            pooled["delays"] += one["delays"]
            pooled["covered"] += one["covered"]
            pooled["not_restarted"] += one["not_restarted"]
        result[mode] = {"runs": [d.name for d in dirs], "duplicates": [duplicates(d) for d in dirs], **pooled}
    return result


def table(summary: dict[str, dict]) -> str:
    lines = ["| Lease mode | Runs | Duplicates per run | Lost attempts | Covered by a running copy | Restarted after a delay "
             "| Delay min / median / max (s) | Not restarted |",
             "|---|---|---|---|---|---|---|---|"]
    for mode, s in summary.items():
        d = sorted(s["delays"])
        lost = len(d) + s["covered"] + s["not_restarted"]
        spread = f"{d[0]:.0f} / {statistics.median(d):.0f} / {d[-1]:.0f}" if d else "—"
        dups = ", ".join(map(str, s["duplicates"]))
        lines.append(f"| {mode} | {len(s['runs'])} | {dups} | {lost} | {s['covered']} | {len(d)} | {spread} | {s['not_restarted']} |")
    return "\n".join(lines)


def figure(summary: dict[str, dict], out: Path) -> None:
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    fig, (left, right) = plt.subplots(1, 2, figsize=(11, 4.2), gridspec_kw={"width_ratios": [1.2, 1]})

    # Left: duplicates, one bar per run.
    x, labels = 0, []
    for mode, s in summary.items():
        for name, n in zip(s["runs"], s["duplicates"]):
            left.bar(x, n, color=COLORS[mode], label=mode if mode not in left.get_legend_handles_labels()[1] else None)
            left.text(x, n, str(n), ha="center", va="bottom", fontsize=8)
            labels.append(name)
            x += 1
    left.set_xticks(range(len(labels)), labels, rotation=30, ha="right", fontsize=7)
    left.set(ylabel="jobs converted more than once", title="Duplicates per run")
    left.legend(fontsize=8)
    left.grid(axis="y", alpha=0.3)

    # Right: restart delay of each lost attempt, one column per mode.
    for pos, (mode, s) in enumerate(summary.items()):
        d = sorted(s["delays"])
        if d:
            offsets = [(i - (len(d) - 1) / 2) * 0.02 for i in range(len(d))]
            right.scatter([pos + o for o in offsets], d, color=COLORS[mode], s=14, alpha=0.8)
            right.hlines(statistics.median(d), pos - 0.3, pos + 0.3, color="black", linewidth=1.5)
        note = f"{len(d)} restarted\n{s['covered']} covered\n{s['not_restarted']} not restarted"
        right.text(pos, -0.17, note, ha="center", va="top", fontsize=7,
                   transform=right.get_xaxis_transform())
    right.set_xticks(range(len(summary)), list(summary))
    right.set_xlim(-0.6, len(summary) - 0.4)
    right.set(ylabel="seconds from task death to retry", title="Restart delay (median marked)")
    right.grid(axis="y", alpha=0.3)

    fig.tight_layout()
    out.parent.mkdir(parents=True, exist_ok=True)
    fig.savefig(out, dpi=120, bbox_inches="tight")
    plt.close(fig)


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    for mode in DEFAULT_RUNS:
        ap.add_argument(f"--{mode}", nargs="*", type=Path, metavar="RUN",
                        default=[REPO / r for r in DEFAULT_RUNS[mode]], help=f"run folders for {mode}")
    ap.add_argument("--out", type=Path, default=OUT)
    ap.add_argument("--no-figure", action="store_true", help="print the table only")
    args = ap.parse_args(argv)

    runs = {mode: getattr(args, mode.replace("-", "_")) for mode in DEFAULT_RUNS}
    runs = {mode: dirs for mode, dirs in runs.items() if dirs}  # a mode with no run is not shown
    missing = [str(d) for dirs in runs.values() for d in dirs if not (d / "attempts.csv").exists()]
    if missing:
        print("p3_lease_chart: no attempts.csv in " + ", ".join(missing), file=sys.stderr)
        return 2
    summary = summarize(runs)
    print(table(summary))
    if not args.no_figure:
        figure(summary, args.out)
        print(f"\nsaved {args.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
