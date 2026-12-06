# Offline plan tests with mocked providers: `terraform test` (no AWS credentials needed).

mock_provider "aws" {
  # Mocked strings are not ARNs; the ECS task definition validates role ARNs.
  mock_data "aws_iam_role" {
    defaults = { arn = "arn:aws:iam::123456789012:role/LabRole" }
  }
}

override_data {
  target = module.network.data.aws_availability_zones.available
  values = { names = ["us-east-1a", "us-east-1b"] }
}

variables {
  prefix = "gc-anton"
}

run "learner_lab_session_plans" {
  command = plan
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }
  assert {
    condition     = output.knobs["TASK_SHAPE"] == "4x1-4-20gb" && output.knobs["LEASE_MODE"] == "fixed-30s" && output.knobs["ERROR_CLASSIFY"] == "off"
    error_message = "baseline knobs changed: ${jsonencode(output.knobs)}"
  }
  assert {
    condition     = module.worker["worker"].task_count == 4 && module.worker["worker"].cpu == 1024 && module.worker["worker"].memory == 4096 && module.worker["worker"].ephemeral_storage_gb == 20 && module.worker["worker"].profile == "0"
    error_message = "baseline worker is not 4 x (1 vCPU, 4 GB, 20 GB) with PROFILE off"
  }
  # SHUTDOWN_MODE=ignore leaves stopTimeout at ECS's 30 s, as p1-base ran.
  assert {
    condition     = module.worker["worker"].stop_timeout_s == null && module.worker["worker"].stop_timeout_env == ""
    error_message = "baseline worker sets stopTimeout ${jsonencode(module.worker["worker"].stop_timeout_s)}, STOP_TIMEOUT_S=${module.worker["worker"].stop_timeout_env}; want both unset"
  }
}

# TASK_SHAPE reaches the worker as TASK_MEMORY_MB / TASK_DISK_MB, so mem-budget
# fills the task Fargate actually gives it.
run "mem_budget_gets_task_size" {
  command = plan

  variables {
    worker_concurrency  = "mem-budget"
    worker_count        = 2
    worker_cpu          = 2048
    worker_memory       = 8192
    worker_ephemeral_gb = 40
  }

  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }

  assert {
    condition     = module.worker["worker"].concurrency_env == { WORKER_CONCURRENCY = "mem-budget", TASK_MEMORY_MB = "8192", TASK_DISK_MB = "40960" }
    error_message = "worker env is ${jsonencode(module.worker["worker"].concurrency_env)}; want mem-budget on 8192 MiB / 40960 MiB"
  }
  assert {
    condition     = output.knobs["TASK_SHAPE"] == "2x2-8-40gb" && output.knobs["WORKER_CONCURRENCY"] == "mem-budget"
    error_message = "recorded knobs: ${jsonencode(output.knobs)}"
  }
}

run "profiling_service_is_one_large_task" {
  command = plan

  variables {
    prefix    = "gc-samuel"
    profiling = true
  }

  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }

  assert {
    condition     = module.worker["worker"].task_count == 1 && module.worker["worker"].cpu == 2048 && module.worker["worker"].memory == 8192 && module.worker["worker"].ephemeral_storage_gb == 20 && module.worker["worker"].profile == "1"
    error_message = "profiling service is ${module.worker["worker"].task_count} tasks, ${module.worker["worker"].cpu} CPU units, ${module.worker["worker"].memory} MiB, ${module.worker["worker"].ephemeral_storage_gb} GiB, PROFILE=${module.worker["worker"].profile}; want 1 x 2048, 8192, 20, PROFILE=1"
  }
  assert {
    condition     = output.knobs["TASK_SHAPE"] == "1x2-8-20gb"
    error_message = "recorded TASK_SHAPE is ${output.knobs["TASK_SHAPE"]}, want 1x2-8-20gb"
  }
}

run "non_learner_lab_caller_is_refused" {
  command = plan
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:iam::123456789012:user/someone" }
  }
  expect_failures = [data.aws_iam_role.lab_role]
}

run "drain_shutdown_plans" {
  command = plan
  variables {
    shutdown_mode = "drain"
  }
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }
  assert {
    condition     = output.knobs["SHUTDOWN_MODE"] == "drain"
    error_message = "SHUTDOWN_MODE=drain should plan after 3.4-B: ${jsonencode(output.knobs)}"
  }
  assert {
    condition     = module.worker["worker"].stop_timeout_s == 120 && module.worker["worker"].stop_timeout_env == "120"
    error_message = "drain worker sets stopTimeout ${jsonencode(module.worker["worker"].stop_timeout_s)}, STOP_TIMEOUT_S=${module.worker["worker"].stop_timeout_env}; want 120"
  }
}

run "explicit_stop_timeout_overrides_drain_default" {
  command = plan
  variables {
    shutdown_mode  = "drain"
    stop_timeout_s = 60
  }
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }
  assert {
    condition     = module.worker["worker"].stop_timeout_s == 60 && module.worker["worker"].stop_timeout_env == "60"
    error_message = "worker sets stopTimeout ${jsonencode(module.worker["worker"].stop_timeout_s)}, STOP_TIMEOUT_S=${module.worker["worker"].stop_timeout_env}; want 60"
  }
}

run "stop_timeout_out_of_range_is_refused" {
  command = plan
  variables {
    stop_timeout_s = 10
  }
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }
  expect_failures = [var.stop_timeout_s]
}

run "unbuilt_knob_value_is_refused" {
  command = plan
  variables {
    gdal_profile = "tuned"
  }
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }
  expect_failures = [var.gdal_profile]
}

run "fenced_commit_mode_plans" {
  command = plan
  variables {
    lease_mode  = "heartbeat"
    commit_mode = "fenced"
  }
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }
  assert {
    condition     = output.knobs["COMMIT_MODE"] == "fenced" && output.knobs["LEASE_MODE"] == "heartbeat"
    error_message = "LEASE_MODE=heartbeat COMMIT_MODE=fenced should plan after 3.2-B: ${jsonencode(output.knobs)}"
  }
}

run "heartbeat_lease_mode_plans" {
  command = plan
  variables {
    lease_mode = "heartbeat"
  }
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }
  assert {
    condition     = output.knobs["LEASE_MODE"] == "heartbeat"
    error_message = "LEASE_MODE=heartbeat should plan after 3.1-B"
  }
}

run "unknown_prefix_is_refused" {
  command = plan
  variables {
    prefix = "prod"
  }
  expect_failures = [var.prefix]
}

run "letter_prefix_is_refused" {
  command = plan
  variables {
    prefix = "gc-c"
  }
  expect_failures = [var.prefix]
}

# gc-samuel is the longest prefix, so it is the one that could push a name past an AWS limit
# (load balancer and target group names allow 32 characters).
run "longest_owner_prefix_plans" {
  command = plan
  variables {
    prefix = "gc-samuel"
  }
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:sts::123456789012:assumed-role/voclabs/user1234567=Student" }
  }
}

# -target plans only a resource and its dependencies, so the guard must be a dependency of
# every resource, not only of the ECS services.
run "targeted_plan_by_non_learner_lab_caller_is_refused" {
  command = plan
  plan_options {
    target = [module.s3, terraform_data.worker_image, module.sqs]
  }
  override_data {
    target = data.aws_caller_identity.current
    values = { account_id = "123456789012", arn = "arn:aws:iam::123456789012:user/someone" }
  }
  expect_failures = [data.aws_iam_role.lab_role]
}
