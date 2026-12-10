# p9-best (step 9.1-C): every knob at its best setting, for the T-fail headline pair.
# See docs/p9-best.md for why each value, its evidence, and its fallback.
#
# Use: copy to terraform/p9-best.tfvars (git ignores *.tfvars there), set prefix to the
# account that also ran p1-base, then
#   terraform -chdir=terraform apply -var-file=p9-best.tfvars
#   scripts/run.sh p9 p9-best-anton-s11 traces/fail-s11.csv terraform/p9-best.tfvars --drain-s 900
#
# Only name = value lines count (tools/run.py parse_tfvars). This file plans on main as is;
# terraform/tests/p9best.tftest.hcl plans the same values, so change both together.
# The commented autoscaler block is for after 7.2 merges: on main, run.py refuses (exit 2)
# a variable terraform/ does not declare, and terraform plan refuses scaler = "backlog-work".
# Merged-to-main state as of 2026-12-06 (origin/main c6e39c2).

prefix        = "gc-anton"
chaos_enabled = "1" # wiring, not a knob: T-fail's crash_at rows need it, as in p1-base

# --- Phase 3: correctness under failure (REPORT.md 3.6 Outcome) ---
lease_mode       = "heartbeat" # 3.1  baseline fixed-30s
commit_mode      = "fenced"    # 3.2  baseline blind
error_classify   = "gdal"      # 3.3  baseline off
dlq_max_receives = 5           # 3.3  baseline 0; 3 dead-lettered 2 healthy jobs in 3c; 5 is untested
shutdown_mode    = "drain"     # 3.4  baseline ignore (#85)
# stop_timeout_s stays unset: terraform uses 120 under drain (wiring, not a knob)

# --- Phase 4: queues and pools (REPORT.md 4.4 Outcome) ---
queue_layout = "by-size"     # 4.1  baseline single
sched_policy = "small-first" # 4.2  baseline fcfs
pool_layout  = "shared"      # baseline; split was worst for large jobs (+20% mean)

# --- Task shape: same budget as p1-base, 4 x (1 vCPU, 4 GB, 20 GB) ---
worker_count        = 4
worker_cpu          = 1024
worker_memory       = 4096
worker_ephemeral_gb = 20

# --- Phase 6: memory ---
worker_concurrency = "fixed-4" # baseline; mem-budget (#82) ran up to 10 jobs on one 1-vCPU task in 3d

# --- Phase 5: uploads (T-fail submits catalog datasets, so this is inert here) ---
upload_mode = "presigned" # 5.1  baseline proxy-buffer

# --- Phase 7: autoscaling (7.1 merged #83; 7.2 not on main) ---
scaler          = "fixed" # baseline; decided Dec 6: p9-best is fixed-size (docs/p9-best.md, SCALER row)
scaler_cooldown = "none"  # baseline; terraform on main refuses anything else
# Not used by p9-best. For reference, an autoscaled variant after 7.2 merges would be:
# scaler          = "backlog-work"
# scaler_cooldown = "<what 7.2 builds; knobs.md default out=60,in=180,band=...>"
# scaler_min      = <from 7.2>
# scaler_max      = 4 # never more: 4 x 1 vCPU / 4 GB = p1-base's 4 vCPU / 16 GB
# scaler_target   = <from 7.2>
# scaler_drain_s  = <from 7.2>

# --- Not built, or no evidence for a change: baseline ---
admission      = "off"       # 5.2 merged Dec 7 (#90), after the p9-best runs; p9-best keeps off
gdal_profile   = "defaults"  # tuned: not implemented (terraform refuses it)
shp_limit_mode = "none"      # only none is implemented; p2-limits: the 2 GB cap never bound
input_mode     = "download"  # stream: not implemented (p2-stream refused)
split_k        = 1           # only 1 is implemented
speculate      = "off"       # only off is implemented
worker_image   = "gdal-full" # PROPOSED -> "gdal-slim" if the team agrees (see p9-best.md)
