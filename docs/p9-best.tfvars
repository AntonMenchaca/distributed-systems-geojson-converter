# p9-best (step 9.1-C): every knob at its best setting, for the T-fail headline pair.
# See docs/p9-best.md for why each value, its evidence, and its fallback.
#
# Use: copy to terraform/p9-best.tfvars (git ignores *.tfvars there), set prefix to the
# account that also ran p1-base, then
#   terraform -chdir=terraform apply -var-file=p9-best.tfvars
#   scripts/run.sh p9 p9-best-anton-s11 traces/fail-s11.csv terraform/p9-best.tfvars --drain-s 900
#
# Only name = value lines count (tools/run.py parse_tfvars). Commented lines are the pending
# knobs: uncomment one only once its PR is merged to main, or run.py refuses (exit 2) on a
# variable terraform/ does not declare, and terraform plan refuses a value not built yet.
# Merged-to-main state as of 2026-12-05 (origin/main e4dbd74).

prefix        = "gc-anton"
chaos_enabled = "1" # wiring, not a knob: T-fail's crash_at rows need it, as in p1-base

# --- Phase 3: correctness under failure (merged) ---
lease_mode       = "heartbeat" # 3.1  baseline fixed-30s
commit_mode      = "fenced"    # 3.2  baseline blind
error_classify   = "gdal"      # 3.3  baseline off
dlq_max_receives = 5           # 3.3  baseline 0; 5, not 3, because permanent errors are classified

# --- Phase 4: queues and pools (merged) ---
queue_layout       = "by-size" # 4.1  baseline single
pool_layout        = "split"   # 4.2  baseline shared
sched_policy       = "fcfs"    # split pools read one queue each, so fcfs is the only legal value
worker_count       = 4         # same total as p1-base: 4 x (1 vCPU, 4 GB, 20 GB)
worker_count_small = 2
worker_count_large = 2
worker_cpu          = 1024
worker_memory       = 4096
worker_ephemeral_gb = 20

# --- Phase 5: uploads (merged; T-fail submits catalog datasets, so this is inert here) ---
upload_mode = "presigned" # 5.1  baseline proxy-buffer

# --- Phase 6: memory (PR #82 open) ---
worker_concurrency = "fixed-4" # baseline; PENDING -> "mem-budget" once #82 is merged (see p9-best.md)

# --- Phase 3.4: shutdown (branch feat/3.4-graceful-shutdown-and-scale-in-protection, no PR) ---
shutdown_mode = "ignore" # baseline; PENDING -> "drain" once 3.4 is merged
# stop_timeout_s = 120   # PENDING: declared only on the 3.4 branch

# --- Phase 7: autoscaling (7.1 PR #83 open, 7.2 in progress) ---
scaler          = "fixed" # baseline; PENDING -> "backlog-work" once 7.2 is merged
scaler_cooldown = "none"  # baseline; PENDING -> "out=60,in=180,band=<from 7.3>" once 7.2 is merged
# Autoscaler bounds: PENDING, names come from 7.2. Whatever they are, the maximum must keep
# the worker total at or under 4 vCPU and 16 GB (4 tasks of 1 vCPU / 4 GB).

# --- Phase 5b: admission (5.2 not started) ---
admission = "off" # baseline; PENDING -> "validate" if 5.2 is merged

# --- Not built, or no evidence for a change: baseline ---
gdal_profile   = "defaults"  # tuned: not implemented (worker refuses it)
shp_limit_mode = "none"      # only none is implemented; p2-limits: the 2 GB cap never bound
input_mode     = "download"  # stream: not implemented (p2-stream refused)
split_k        = 1           # only 1 is implemented
speculate      = "off"       # only off is implemented
worker_image   = "gdal-full" # PROPOSED -> "gdal-slim" if the team agrees (see p9-best.md)
