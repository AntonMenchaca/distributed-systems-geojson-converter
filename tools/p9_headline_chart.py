"""p1-base against p9-best on the seven master-table metrics: the headline chart (step 9.2).

    python tools/p9_headline_chart.py

Reads the three p1-base and the three p9-best record folders through analyze.summarize (the same
numbers as the master-table rows), prints the medians and ranges REPORT.md quotes, and saves
results/figures/p9-headline.png. Figures live outside the run folders, which are never edited.

The p9-best records are p9-best-r2 for seeds 11 and 22 and p9-best for seed 33; the first seed 11
and 22 folders are superseded (see REPORT.md) and kept as written.
"""
from __future__ import annotations

import argparse
import statistics
import sys
from pathlib import Path

from analyze import COSTS, load_costs, summarize

REPO = Path(__file__).resolve().parents[1]
OUT = REPO / "results/figures/p9-headline.png"

BEFORE = [f"results/p1/p1-base-anton-s{s}" for s in (11, 22, 33)]
AFTER = ["results/p9/p9-best-r2-anton-s11", "results/p9/p9-best-r2-anton-s22", "results/p9/p9-best-anton-s33"]

# (master-table column, panel title, which direction is better)
METRICS = [
    ("duplicates", "Duplicates (jobs)", "lower"),
    ("incorrect outputs", "Incorrect outputs (jobs)", "lower"),
    ("healthy jobs failed", "Healthy jobs failed", "lower"),
    ("small p95 (s)", "Small-job p95 (s)", "lower"),
    ("large p95 (s)", "Large-job p95 (s)", "lower"),
    ("GB/h", "Throughput (GB/h)", "higher"),
    ("$/GB", "Cost ($ per GB)", "lower"),
]
COLORS = {"p1-base": "tab:red", "p9-best": "tab:green"}


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--out", type=Path, default=OUT)
    args = ap.parse_args(argv)

    costs = {r["run_id"]: r for r in load_costs(COSTS)}
    groups = {"p1-base": [summarize(REPO / p, costs) for p in BEFORE],
              "p9-best": [summarize(REPO / p, costs) for p in AFTER]}
    for column in ["jobs", "succeeded", "failed"] + [m[0] for m in METRICS]:
        parts = []
        for name, rows in groups.items():
            v = [r[column] for r in rows]
            parts.append(f"{name} median {statistics.median(v):g} (range {min(v):g} to {max(v):g}; seeds 11/22/33: "
                         + ", ".join(f"{x:g}" for x in v) + ")")
        print(f"{column}: " + "; ".join(parts))

    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    fig, axes = plt.subplots(1, len(METRICS), figsize=(15, 3.6))
    for ax, (column, title, better) in zip(axes, METRICS):
        top = 0.0
        for i, (name, rows) in enumerate(groups.items()):
            v = [r[column] for r in rows]
            med = statistics.median(v)
            ax.bar(i, med, color=COLORS[name], width=0.6, alpha=0.75)
            ax.scatter([i - 0.15, i, i + 0.15], v, color="black", s=12, zorder=3)
            label = f"{med:.3f}" if column == "$/GB" else f"{med:.0f}"
            ax.annotate(label, (i, max(v)), xytext=(0, 7), textcoords="offset points", ha="center", fontsize=9)
            top = max(top, max(v))
        ax.set_xticks([0, 1], list(groups), fontsize=8)
        ax.set_ylim(0, top * 1.25 if top else 1)
        ax.set_title(f"{title}\n{better} is better", fontsize=9)
        ax.tick_params(axis="y", labelsize=8)
        ax.spines[["top", "right"]].set_visible(False)
    fig.suptitle("p1-base (before) against p9-best (after): bars are medians over seeds 11, 22 and 33, dots are the seeds",
                 fontsize=10)
    fig.tight_layout()
    args.out.parent.mkdir(parents=True, exist_ok=True)
    fig.savefig(args.out, dpi=120, bbox_inches="tight")
    print(f"chart: {args.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
