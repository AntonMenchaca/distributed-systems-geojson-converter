# 007: "Break it" files (step H.7)

**Status:** accepted · **Owner:** Ikwo · **Consumers:** Samuel (3.5 Phase 3 runs)

## Context

H.7 planned a call for classmates' worst files. The team decided instead that Ikwo sources them from credible public sources: it avoids waiting on submissions, and every file comes with a known license and a fixed address.

Two project rules shape how they are added:

- **Stateless staging** (decision 004): every sitting starts from an empty bucket, and `tools/stage_datasets.py` re-stages each file and checks its SHA-256 against `datasets/datasets.csv`. So a "Break it" file must come from a URL that always serves the same bytes.
- **Nothing large in git:** `api/Dockerfile` copies `datasets/` into the API image, so data files are never committed; only their catalog rows are.

## Decision

Three real-world files from [Natural Earth](https://www.naturalearthdata.com/) (public domain), pinned to the `v5.1.2` release of [`nvkelso/natural-earth-vector`](https://github.com/nvkelso/natural-earth-vector), listed in `BREAK_IT` in `tools/stage_datasets.py`:

| ID | File | What it stresses |
| --- | --- | --- |
| `b1` | `ne_10m_admin_0_countries.geojson` (~13 MB) | Very complex multipolygons (Canada, Russia), shapes crossing the antimeridian (Fiji), country names in many scripts (Shapefile text encoding) |
| `b2` | `ne_10m_admin_1_states_provinces.geojson` (~41 MB) | Thousands of states and provinces with many attribute fields (Shapefile's 10-character field names) and multilingual names |
| `b3` | `ne_10m_land.geojson` (~10 MB) | A few very large single polygons (whole continents with very many vertices) |

- **IDs `b<n>`:** `tools/gen_trace.py` leaves `^[spb]\d` out of the T-mixed size mix, so these files are only used when a trace asks for them by name, the same as the `s` and `p` files.
- **Measured once** on a laptop (`--measure --dry-run --only b1,b2,b3`); their rows carry bytes, SHA-256, counts and the source URL. `measure_whole()` handles third-party files that are not one feature per line.
- **Staged every sitting** like the states: `--only b1,b2,b3` (or no `--only`) downloads them and stops with `ShaMismatch` if a byte differs.

## Not chosen

- **OpenStreetMap exports** (Overpass): real mixed geometry and `addr:street`-style tag names, but an export changes every time it runs, so it cannot have a fixed SHA-256. `p2` already covers mixed geometry.
- **A real single feature over 200 MB:** no credible public GeoJSON is known; `p4` (synthetic, ~260 MB, one feature) covers GDAL's 200 MB per-object limit.

## Consequences

- Each full staging downloads ~64 MB more (a few seconds on EC2).
- If GitHub ever stops serving a pinned file, staging stops with `MovedError` rather than staging something different.
- Credit: "Made with Natural Earth. Free vector and raster map data @ naturalearthdata.com."
