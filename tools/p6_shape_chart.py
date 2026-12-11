"""Throughput and small-job p95 per task shape: the chart for the Phase 6 summary (6.3).

    python tools/p6_shape_chart.py

Reads the three Phase 6 run folders through analyze.summarize (the same numbers as the master-table
rows), prints them, and saves results/figures/p6-shape-throughput-p95.png. Figures live outside the
run folders, which are never edited after their run.
"""
from __future__ import annotations

import argparse
import sys
from pathlib import Path

from analyze import COSTS, load_costs, summarize

REPO = Path(__file__).resolve().parents[1]
OUT = REPO / "results/figures/p6-shape-throughput-p95.png"

# Same budget in every shape: 4 vCPU and 16 GB in total.
RUNS = [
    ("8 × (0.5 vCPU, 2 GB)", "results/p6/p6-h8-anton-s11"),
    ("4 × (1 vCPU, 4 GB)", "results/p6/p6-m4-anton-s11"),
    ("2 × (2 vCPU, 8 GB)", "results/p6/p6-v2-anton-s11"),
]


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--out", type=Path, default=OUT)
    args = ap.parse_args(argv)

    costs = {r["run_id"]: r for r in load_costs(COSTS)}
    rows = [(label, summarize(REPO / path, costs)) for label, path in RUNS]
    for label, r in rows:
        print(f"{label}: {r['succeeded']}/{r['jobs']} succeeded, {r['GB/h']:.1f} GB/h, small p95 {r['small p95 (s)']:.1f} s")

    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    labels = [label for label, _ in rows]
    fig, (left, right) = plt.subplots(1, 2, figsize=(10, 4))
    for ax, key, title, color in (
        (left, "GB/h", "Throughput (GB/h, higher is better)", "tab:blue"),
        (right, "small p95 (s)", "Small-job p95 turnaround (s, lower is better)", "tab:orange"),
    ):
        values = [r[key] for _, r in rows]
        bars = ax.bar(labels, values, color=color, width=0.6)
        for bar, (_, r), v in zip(bars, rows, values):
            note = "" if r["succeeded"] == r["jobs"] else f"\n({r['succeeded']}/{r['jobs']} finished)"
            ax.text(bar.get_x() + bar.get_width() / 2, v, f"{v:.1f}{note}", ha="center", va="bottom", fontsize=9)
        ax.set_title(title, fontsize=10)
        ax.set_ylim(0, max(values) * 1.25)
        ax.tick_params(axis="x", labelsize=8)
        ax.spines[["top", "right"]].set_visible(False)
    fig.suptitle("Phase 6: task shape at a fixed budget of 4 vCPU and 16 GB (p4-mixed-r2-s11, 58 jobs)", fontsize=10)
    fig.tight_layout()
    args.out.parent.mkdir(parents=True, exist_ok=True)
    fig.savefig(args.out, dpi=120, bbox_inches="tight")
    print(f"chart: {args.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
