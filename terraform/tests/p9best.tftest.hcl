# p9-best (step 9.1-C): docs/p9-best.tfvars must plan on main. Offline, mocked providers
# (`terraform test`, no AWS credentials). The variables below are a copy of that file's
# values; change both together.

mock_provider "aws" {
  mock_data "aws_iam_role" {
    defaults = { arn = "arn:aws:iam::123456789012:role/LabRole" }
  }
}

override_data {
  target = module.network.data.aws_availability_zones.available
  values = { names = ["us-east-1a", "us-east-1b"] }
}

override_data {
  target = data.aws_caller_identity.current
  values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
}

variables {
  prefix              = "gc-anton"
  chaos_enabled       = "1"
  lease_mode          = "heartbeat"
  commit_mode         = "fenced"
  error_classify      = "gdal"
  dlq_max_receives    = 5
  shutdown_mode       = "drain"
  queue_layout        = "by-size"
  sched_policy        = "small-first"
  pool_layout         = "shared"
  worker_count        = 4
  worker_cpu          = 1024
  worker_memory       = 4096
  worker_ephemeral_gb = 20
  worker_concurrency  = "fixed-4"
  upload_mode         = "presigned"
  scaler              = "fixed"
  scaler_cooldown     = "none"
  admission           = "off"
  gdal_profile        = "defaults"
  shp_limit_mode      = "none"
  input_mode          = "download"
  split_k             = 1
  speculate           = "off"
  worker_image        = "gdal-full"
}

run "p9_best_plans" {
  command = plan

  assert {
    condition = (
      output.knobs["SHUTDOWN_MODE"] == "drain" &&
      output.knobs["QUEUE_LAYOUT"] == "by-size" &&
      output.knobs["SCHED_POLICY"] == "small-first" &&
      output.knobs["POOL_LAYOUT"] == "shared" &&
      output.knobs["LEASE_MODE"] == "heartbeat" &&
      output.knobs["COMMIT_MODE"] == "fenced" &&
      output.knobs["ERROR_CLASSIFY"] == "gdal" &&
      output.knobs["DLQ_MAX_RECEIVES"] == "5" &&
      output.knobs["WORKER_CONCURRENCY"] == "fixed-4" &&
      output.knobs["SCALER"] == "fixed"
    )
    error_message = "p9-best knobs: ${jsonencode(output.knobs)}"
  }

  # Same worker budget as p1-base: one shared pool of 4 x (1 vCPU, 4 GB, 20 GB).
  assert {
    condition     = output.knobs["TASK_SHAPE"] == "4x1-4-20gb" && length(output.worker_service_names) == 1 && module.worker["worker"].task_count == 4
    error_message = "p9-best workers: TASK_SHAPE ${output.knobs["TASK_SHAPE"]}, services ${jsonencode(keys(output.worker_service_names))}"
  }

  # stop_timeout_s is left unset, so drain gets 120 s (ECS stopTimeout and STOP_TIMEOUT_S).
  assert {
    condition     = module.worker["worker"].stop_timeout_s == 120 && module.worker["worker"].stop_timeout_env == "120"
    error_message = "p9-best worker sets stopTimeout ${jsonencode(module.worker["worker"].stop_timeout_s)}, STOP_TIMEOUT_S=${module.worker["worker"].stop_timeout_env}; want 120"
  }
}
