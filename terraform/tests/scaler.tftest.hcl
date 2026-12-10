# SCALER and SCALER_COOLDOWN (step 7.2): offline plan tests with mocked providers (`terraform test`).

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
  prefix = "gc-anton"
}

run "fixed_plans_no_autoscaler" {
  command = plan
  assert {
    condition     = length(module.autoscaler) == 0 && length(module.autoscaler_ecr) == 0 && length(aws_appautoscaling_target.worker) == 0 && output.autoscaler_service_name == null
    error_message = "SCALER=fixed must not deploy an autoscaler or scaling targets"
  }
  assert {
    condition     = !contains(keys(output.knobs), "SCALER_MIN") && !contains(keys(output.task_definitions), "autoscaler")
    error_message = "fixed records no scaler settings: ${jsonencode(output.knobs)}"
  }
}

run "backlog_work_plans_one_autoscaler" {
  command = plan
  variables {
    scaler          = "backlog-work"
    scaler_cooldown = "out=60,in=180,band=0.1"
  }
  assert {
    condition     = length(module.autoscaler) == 1 && length(aws_appautoscaling_target.worker) == 0 && local.scaler_pools == "worker:gc-anton-worker:jobs"
    error_message = "backlog-work: autoscaler ${length(module.autoscaler)}, pools ${local.scaler_pools}"
  }
  assert {
    condition     = output.knobs["SCALER"] == "backlog-work" && output.knobs["SCALER_TARGET"] == "1" && output.knobs["SCALER_MAX"] == "4" && output.knobs["SCALER_MIN"] == "1" && output.knobs["SCALER_DRAIN_S"] == "300"
    error_message = "recorded scaler settings: ${jsonencode(output.knobs)}"
  }
}

run "split_pools_are_scaled_on_their_own_queues" {
  command = plan
  variables {
    scaler       = "backlog-msgs"
    queue_layout = "by-size"
    pool_layout  = "split"
    scaler_max   = 2 # per pool: 2 x 2 x 1 vCPU + 0.75 fits the 5 vCPU cap
  }
  assert {
    condition     = local.scaler_pools == "worker-large:gc-anton-worker-large:jobs-large,worker-small:gc-anton-worker-small:jobs-small" && output.knobs["SCALER_TARGET"] == "4"
    error_message = "split SCALER_POOLS: ${local.scaler_pools}"
  }
}

run "shared_by_size_pool_reads_both_queues" {
  command = plan
  variables {
    scaler        = "cpu"
    scaler_target = 50
    queue_layout  = "by-size"
    sched_policy  = "small-first"
  }
  assert {
    condition     = local.scaler_pools == "worker:gc-anton-worker:jobs-small+jobs-large" && output.knobs["SCALER_TARGET"] == "50"
    error_message = "shared by-size SCALER_POOLS: ${local.scaler_pools}"
  }
}

run "native_plans_target_tracking_and_no_autoscaler" {
  command = plan
  variables {
    scaler          = "native"
    scaler_max      = 8
    worker_cpu      = 512 # 8 x 0.5 vCPU + the 0.5 vCPU API fits the 5 vCPU cap
    scaler_cooldown = "out=60,in=180,band=0.1"
  }
  assert {
    condition     = length(module.autoscaler) == 0 && length(aws_appautoscaling_target.worker) == 1 && aws_appautoscaling_target.worker["worker"].max_capacity == 8 && aws_appautoscaling_target.worker["worker"].min_capacity == 1
    error_message = "native: one scalable target per pool, min 1, max 8"
  }
  assert {
    condition     = aws_appautoscaling_policy.worker_cpu["worker"].target_tracking_scaling_policy_configuration[0].target_value == 60 && aws_appautoscaling_policy.worker_cpu["worker"].target_tracking_scaling_policy_configuration[0].scale_in_cooldown == 180
    error_message = "native: CPU 60 % target, scale-in cooldown 180 s"
  }
}

run "band_of_one_is_refused" {
  command = plan
  variables {
    scaler          = "backlog-work"
    scaler_cooldown = "out=60,in=180,band=1"
  }
  expect_failures = [var.scaler_cooldown]
}

run "max_below_min_is_refused" {
  command = plan
  variables {
    scaler     = "backlog-work"
    scaler_min = 3
    scaler_max = 2
  }
  expect_failures = [var.scaler_max]
}

# fargate_vcpu_cap (docs/decisions/003-learner-lab-limits.md): the workers at scaler_max, the
# API and the autoscaler must fit in it.
run "max_over_the_lab_cap_is_refused" {
  command = plan
  variables {
    scaler     = "backlog-work"
    scaler_max = 5 # 5 x 1 vCPU + 0.5 API + 0.25 autoscaler = 5.75
  }
  expect_failures = [var.scaler_max]
}

run "split_pools_count_twice_against_the_cap" {
  command = plan
  variables {
    scaler       = "backlog-msgs"
    queue_layout = "by-size"
    pool_layout  = "split"
    scaler_max   = 3 # 2 pools x 3 x 1 vCPU + 0.75 = 6.75
  }
  expect_failures = [var.scaler_max]
}

run "p9_best_cap_fits" {
  command = plan
  variables {
    scaler     = "backlog-work"
    scaler_max = 4 # 4 x 1 vCPU, the baseline's budget: 4.75 with the API and autoscaler
  }
  assert {
    condition     = output.knobs["SCALER_MAX"] == "4" && length(module.autoscaler) == 1
    error_message = "p9-best's 4 x 1 vCPU cap must plan"
  }
}

run "raised_cap_allows_more_tasks" {
  command = plan
  variables {
    scaler           = "backlog-work"
    scaler_max       = 12
    fargate_vcpu_cap = 13
  }
  assert {
    condition     = output.knobs["SCALER_MAX"] == "12"
    error_message = "a raised fargate_vcpu_cap must allow 12 x 1 vCPU"
  }
}

run "fixed_ignores_the_cap" {
  command = plan
  variables {
    scaler_max = 12
  }
  assert {
    condition     = length(module.autoscaler) == 0
    error_message = "SCALER=fixed does not scale, so scaler_max is not checked against the cap"
  }
}
