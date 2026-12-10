"""Build the experiments report PDF (step D.4).

    python docs/report/build.py

Fills the cost table in experiments-report.html from results/costs.csv (so the table cannot drift
from the rows the harness wrote), writes docs/report/build/experiments-report.html, and prints it to
docs/report/experiments-report.pdf with headless Chrome. Set CHROME to the browser binary if it is
not in the default macOS location or on PATH.
"""
from __future__ import annotations

import csv
import os
import shutil
import subprocess
import sys
from collections import defaultdict
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
COSTS = REPO / "results/costs.csv"
SOURCE = HERE / "experiments-report.html"
BUILD = HERE / "build"
PDF = HERE / "experiments-report.pdf"

PHASES = [
    ("h1", "Harness check"),
    ("p1", "Phase 1: baseline"),
    ("p2", "Phase 2: profiling"),
    ("p3", "Phase 3: failure handling"),
    ("p4", "Phase 4: scheduling"),
    ("p5", "Phase 5: admission"),
    ("p6", "Phase 6: task shape"),
    ("p7", "Phase 7: autoscaling"),
    ("p9", "p9-best and its smoke run"),
]


def cost_table() -> tuple[str, float]:
    rows = list(csv.DictReader(COSTS.open(newline="")))
    by = defaultdict(lambda: {"runs": 0, "vcpu": 0.0, "usd": 0.0, "owners": set()})
    for r in rows:
        phase = r["run_id"].split("-")[0]
        b = by[phase]
        b["runs"] += 1
        b["vcpu"] += float(r["vcpu_hours"])
        b["usd"] += float(r["usd"])
        b["owners"].add(r["owner"].capitalize())
    unknown = set(by) - {p for p, _ in PHASES}
    if unknown:
        sys.exit(f"costs.csv has phases the report does not list: {sorted(unknown)}")
    out = ['<table>', '<tr><th>Phase</th><th class="l">Account owner</th><th>Runs</th><th>vCPU-hours</th><th>Estimated cost</th></tr>']
    for phase, label in PHASES:
        b = by.get(phase)
        if not b:
            continue
        out.append(f'<tr><td>{label}</td><td class="l">{", ".join(sorted(b["owners"]))}</td><td>{b["runs"]}</td>'
                   f'<td>{b["vcpu"]:.1f}</td><td>${b["usd"]:.2f}</td></tr>')
    total_usd = sum(b["usd"] for b in by.values())
    total_vcpu = sum(b["vcpu"] for b in by.values())
    out.append(f'<tr><th>Total</th><th class="l"></th><th>{len(rows)}</th><th>{total_vcpu:.1f}</th><th>${total_usd:.2f}</th></tr>')
    out.append("</table>")
    return "\n".join(out), total_vcpu


def chrome() -> str:
    candidates = [os.environ.get("CHROME"), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
                  shutil.which("google-chrome"), shutil.which("chromium"), shutil.which("chromium-browser")]
    for c in candidates:
        if c and Path(c).exists():
            return c
    sys.exit("no Chrome found: set CHROME to the browser binary")


def main() -> int:
    table, total_vcpu = cost_table()
    html = SOURCE.read_text().replace("{{COST_TABLE}}", table).replace("{{TOTAL_VCPU_H}}", f"{total_vcpu:.0f}")
    # The built page sits one folder deeper than the source, so the figure paths gain one "../".
    html = html.replace('src="../../results/', 'src="../../../results/')
    BUILD.mkdir(exist_ok=True)
    built = BUILD / "experiments-report.html"
    built.write_text(html)
    subprocess.run([chrome(), "--headless=new", "--disable-gpu", "--no-pdf-header-footer",
                    f"--print-to-pdf={PDF}", built.as_uri()], check=True, capture_output=True)
    print(f"report: {PDF}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
