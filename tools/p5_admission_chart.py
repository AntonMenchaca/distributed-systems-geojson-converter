"""Admission under overload: the numbers and the chart for the Phase 5 summary (5.4).

    python tools/p5_admission_chart.py

Reads each run folder's jobs.csv and queues.csv (results/p5/), prints the figures REPORT.md quotes,
and saves results/figures/p5-admission-s11.png: queued jobs and accepted-job p95 turnaround over
time, ADMISSION=off vs. backlog on s11, with validate on the same trace as a reference.

    accepted       every job that wasn't REJECTED (a 422 or a 429 is recorded as REJECTED).
    turnaround     turnaround_s of SUCCEEDED jobs: submitted (as accepted) to committed.
    queued jobs    visible messages on the jobs queue (queues.csv), the "queue depth".
    busy s         the sum of processing_s over succeeded jobs: how fast the workers were in that run.
    429 chains     the REJECTED rows for one job before it was accepted (Locust retries after Retry-After).
"""
from __future__ import annotations

import csv
import json
import sys
from pathlib import Path

from analyze import percentile, read_jobs
from sampling import parse_iso

REPO = Path(__file__).resolve().parents[1]
P5 = REPO / "results/p5"
OUT = REPO / "results/figures/p5-admission-s11.png"

# Valid runs only: p5-off-ikwo-s11 (catalog miss, HTTP 400) and p5-validate-ikwo-s22 (lost submission,
# HTTP 500) are kept as INCOMPLETE records and replaced by their -retry runs.
RUNS = {
    "off": ["p5-off-retry-ikwo-s11", "p5-off-ikwo-s22", "p5-off-ikwo-s33"],
    "validate": ["p5-validate-ikwo-s11", "p5-validate-retry-ikwo-s22", "p5-validate-ikwo-s33"],
    "backlog": ["p5-backlog-ikwo-s11"],
}
CHART = {"off": "p5-off-retry-ikwo-s11", "validate": "p5-validate-ikwo-s11", "backlog": "p5-backlog-ikwo-s11"}
# Categorical slots 1-3 of the dataviz reference palette (light), plus a line style each, so identity
# never rests on color alone.
STYLE = {"off": ("#257de0", "-"), "validate": ("#00b894", ":"), "backlog": ("#f47230", "--")}
BIN_S = 300


def is_p5(job: dict) -> bool:
    return job["input_key"].endswith("/p5.geojson")


def run_stats(name: str) -> dict:
    folder = P5 / name
    jobs = read_jobs(folder)
    done = [j for j in jobs if j["status"] == "SUCCEEDED" and j["turnaround_s"]]
    t = [float(j["turnaround_s"]) for j in done]
    small = [float(j["turnaround_s"]) for j in done if j["size_class"] == "small"]
    rejected = [j for j in jobs if j["status"] == "REJECTED"]
    queue = [r for r in csv.DictReader((folder / "queues.csv").open()) if r["queue"] == "jobs"]
    start = min(parse_iso(j["submitted_at"]) for j in jobs)
    end = max(parse_iso(j["committed_at"]) for j in done)
    p5 = [j for j in jobs if is_p5(j)]
    return {
        "run": name,
        "trace rows": sum(1 for _ in (REPO / json.loads((folder / "config.json").read_text())["trace_file"]).open()) - 1,
        "succeeded": len(done),
        "unfinished": sum(1 for j in jobs if j["status"] in ("QUEUED", "RUNNING")),
        "422": sum(1 for j in rejected if j["error_code"] == "OVER_LIMIT"),
        "429": sum(1 for j in rejected if j["error_code"] == "BACKLOG"),
        "p5": p5[0]["status"] if p5 else "-",
        "all p50": percentile(t, 50), "all p95": percentile(t, 95), "all max": max(t),
        "small p50": percentile(small, 50), "small p95": percentile(small, 95),
        "max queued": max(int(r["visible"]) for r in queue),
        "last commit (s)": (end - start).total_seconds(),
        "busy s": sum(float(j["processing_s"]) for j in done),
    }


def retry_chains(name: str) -> list[tuple[int, float]]:
    """(429s, seconds from the first 429 to acceptance) per job that got a 429."""
    pending: dict[tuple, list[dict]] = {}
    chains = []
    for j in sorted(read_jobs(P5 / name), key=lambda j: j["submitted_at"]):
        if is_p5(j):
            continue
        key = (j["input_key"], j["output_format"])
        if j["status"] == "REJECTED":
            pending.setdefault(key, []).append(j)
        elif pending.get(key):
            first = pending.pop(key)
            chains.append((len(first), (parse_iso(j["submitted_at"]) - parse_iso(first[0]["submitted_at"])).total_seconds()))
    return chains


def series(name: str):
    folder = P5 / name
    jobs = read_jobs(folder)
    start = min(parse_iso(j["submitted_at"]) for j in jobs)
    queue = [r for r in csv.DictReader((folder / "queues.csv").open()) if r["queue"] == "jobs"]
    qx = [(parse_iso(r["ts"]) - start).total_seconds() / 60 for r in queue]
    qy = [int(r["visible"]) for r in queue]
    bins: dict[int, list[float]] = {}
    for j in jobs:
        if j["status"] == "SUCCEEDED" and j["turnaround_s"]:
            b = int((parse_iso(j["submitted_at"]) - start).total_seconds() // BIN_S)
            bins.setdefault(b, []).append(float(j["turnaround_s"]))
    px = [(b + 0.5) * BIN_S / 60 for b in sorted(bins)]
    py = [percentile(bins[b], 95) for b in sorted(bins)]
    return qx, qy, px, py


def chart() -> None:
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    fig, (left, right) = plt.subplots(1, 2, figsize=(11, 4.2))
    for mode, name in CHART.items():
        color, ls = STYLE[mode]
        qx, qy, px, py = series(name)
        left.plot(qx, qy, color=color, linestyle=ls, linewidth=2, label=mode)
        right.plot(px, py, color=color, linestyle=ls, linewidth=2, marker="o", markersize=5, label=mode)
        right.annotate(mode, (px[-1], py[-1]), xytext=(6, 0), textcoords="offset points", va="center", fontsize=9)
    left.set_title("Queued jobs (visible messages), s11")
    left.set_xlabel("minutes since the trace started")
    left.set_ylabel("jobs waiting")
    right.set_title("Accepted-job turnaround p95, by 5-min submission window, s11")
    right.set_xlabel("minutes since the trace started (job submitted)")
    right.set_ylabel("p95 turnaround (s)")
    right.axhline(600, color="#9c9c9c", linewidth=1)
    right.text(1, 615, "backlog target: 600 s predicted wait", fontsize=8, color="#555555")
    for ax in (left, right):
        ax.grid(axis="y", color="#e5e5e5", linewidth=0.8)
        ax.spines[["top", "right"]].set_visible(False)
    left.legend(frameon=False)
    fig.text(0.01, -0.04, "Caveat: off ran on Dec 8's stack; validate and backlog on Dec 9's, where the same 95 jobs took "
             "1.24-1.31x the worker time. Off is not a like-for-like baseline here; validate vs. backlog is (same stack).",
             fontsize=8, color="#555555")
    fig.tight_layout()
    OUT.parent.mkdir(parents=True, exist_ok=True)
    fig.savefig(OUT, dpi=120, bbox_inches="tight")
    print(f"chart: {OUT.relative_to(REPO)}")


def main() -> int:
    cols = ["run", "trace rows", "succeeded", "unfinished", "422", "429", "p5", "all p50", "all p95", "all max",
            "small p50", "small p95", "max queued", "last commit (s)", "busy s"]
    print(" | ".join(cols))
    for names in RUNS.values():
        for name in names:
            s = run_stats(name)
            print(" | ".join(f"{s[c]:.1f}" if isinstance(s[c], float) else str(s[c]) for c in cols))
    chains = retry_chains("p5-backlog-ikwo-s11")
    if chains:
        waits = [w for _, w in chains]
        print(f"backlog s11: {sum(n for n, _ in chains)} 429s on {len(chains)} jobs; "
              f"delay before acceptance mean {sum(waits) / len(waits):.0f} s, max {max(waits):.0f} s")
    chart()
    return 0


if __name__ == "__main__":
    sys.exit(main())
