"""Build the project-management write-up PDF (step D.3).

    python docs/project-management/build.py

Prints project-management.html to project-management.pdf with headless Chrome. Set CHROME to the
browser binary if it is not in the default macOS location or on PATH.
"""
from __future__ import annotations

import os
import shutil
import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
SOURCE = HERE / "project-management.html"
PDF = HERE / "project-management.pdf"


def chrome() -> str:
    candidates = [os.environ.get("CHROME"), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
                  shutil.which("google-chrome"), shutil.which("chromium"), shutil.which("chromium-browser")]
    for c in candidates:
        if c and Path(c).exists():
            return c
    sys.exit("no Chrome found: set CHROME to the browser binary")


def main() -> int:
    subprocess.run([chrome(), "--headless=new", "--disable-gpu", "--no-pdf-header-footer",
                    f"--print-to-pdf={PDF}", SOURCE.as_uri()], check=True, capture_output=True)
    print(f"write-up: {PDF}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
