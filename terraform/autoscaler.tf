# SCALER (step 7.2, knobs.md). fixed: nothing here, every pool keeps its worker_count.
# cpu, memory, backlog-msgs, backlog-work: one 0.25 vCPU autoscaler task (autoscaler/) sets
# each pool's desired count every 10 s and copies its decisions to s3://<bucket>/scaling/.
# native: ECS target tracking on each pool's average CPU, through Application Auto Scaling's
# service-linked role, so no IAM resources (docs/decisions/003-learner-lab-limits.md, check 2).
#
# Every pool starts at its worker_count, and `terraform apply` resets it there; the autoscaler
# corrects it on its next tick. Scale-in protection and drain on SIGTERM are the worker's job.
#
# Scale-in assumes SHUTDOWN_MODE=drain. Lowering the desired count (here or by native target
# tracking) lets ECS stop any unprotected task. Under drain a task holds scale-in protection
# while a job runs, so ECS stops only idle tasks and a protected task leaves once its jobs end;
# stopTimeout (120 s) then only bounds a task stopped some other way. Under ignore, ECS may stop
# a busy task: its job is killed after ECS's 30 s and retried once its lease runs out. That is
# still correct, so it is not refused (it is the comparison that shows what drain buys), but the
# lost work counts against the scaler. scaler_drain_s is backlog-work's sizing horizon, not a
# shutdown time.
#
# The vCPU the pools can reach at scaler_max is capped by fargate_vcpu_cap (variables.tf).

locals {
  autoscaled = contains(["cpu", "memory", "backlog-msgs", "backlog-work"], var.scaler)

  # The queues each pool reads, as the worker's workerQueues picks them. Queue names are also
  # the jobstore queued-work counters the API adds each job's est_work_s to (step 7.1).
  pool_queues = {
    "worker"       = var.queue_layout == "by-size" ? "jobs-small+jobs-large" : "jobs"
    "worker-small" = "jobs-small"
    "worker-large" = "jobs-large"
  }
  # SCALER_POOLS (wiring): name:service:queue[+queue], one entry per pool.
  scaler_pools = join(",", [for k, m in module.worker : "${k}:${m.service_name}:${local.pool_queues[k]}"])

  # SCALER_COOLDOWN's out and in, in seconds; none is 0 (no cooldown). Only native reads
  # these: the autoscaler parses the knob itself.
  scaler_cooldown_out = var.scaler_cooldown == "none" ? 0 : tonumber(regex("out=([0-9]+)", var.scaler_cooldown)[0])
  scaler_cooldown_in  = var.scaler_cooldown == "none" ? 0 : tonumber(regex("in=([0-9]+)", var.scaler_cooldown)[0])
}

module "autoscaler_logs" {
  count             = local.autoscaled ? 1 : 0
  source            = "./modules/logging"
  service_name      = "${local.prefix}-autoscaler"
  retention_in_days = var.log_retention_days
}

module "autoscaler" {
  count              = local.autoscaled ? 1 : 0
  source             = "./modules/ecs"
  service_name       = "${local.prefix}-autoscaler"
  cluster_id         = aws_ecs_cluster.this.id
  image              = "${module.autoscaler_ecr[0].repository_url}@${data.aws_ecr_image.autoscaler[0].image_digest}"
  subnet_ids         = module.network.public_subnet_ids
  security_group_ids = [module.network.worker_security_group_id]
  execution_role_arn = data.aws_iam_role.lab_role.arn
  task_role_arn      = data.aws_iam_role.lab_role.arn
  log_group_name     = module.autoscaler_logs[0].log_group_name
  region             = var.aws_region
  ecs_count          = 1
  cpu                = "256" # 0.25 vCPU
  memory             = "512"

  environment = merge(local.wiring, {
    SCALER            = var.scaler
    SCALER_COOLDOWN   = var.scaler_cooldown
    SCALER_MIN        = tostring(var.scaler_min)
    SCALER_MAX        = tostring(var.scaler_max)
    SCALER_TARGET     = tostring(local.scaler_target)
    SCALER_DRAIN_S    = tostring(var.scaler_drain_s)
    SCALER_INTERVAL_S = "10"
    SCALER_POOLS      = local.scaler_pools
    ECS_CLUSTER       = aws_ecs_cluster.this.name
    ECS_MODE          = "aws"
  })
}

resource "aws_appautoscaling_target" "worker" {
  for_each           = var.scaler == "native" ? local.pools : {}
  service_namespace  = "ecs"
  resource_id        = "service/${aws_ecs_cluster.this.name}/${module.worker[each.key].service_name}"
  scalable_dimension = "ecs:service:DesiredCount"
  min_capacity       = var.scaler_min
  max_capacity       = var.scaler_max
}

resource "aws_appautoscaling_policy" "worker_cpu" {
  for_each           = aws_appautoscaling_target.worker
  name               = "${local.prefix}-${each.key}-cpu"
  policy_type        = "TargetTrackingScaling"
  service_namespace  = each.value.service_namespace
  resource_id        = each.value.resource_id
  scalable_dimension = each.value.scalable_dimension

  target_tracking_scaling_policy_configuration {
    target_value       = local.scaler_target
    scale_out_cooldown = local.scaler_cooldown_out
    scale_in_cooldown  = local.scaler_cooldown_in
    predefined_metric_specification {
      predefined_metric_type = "ECSServiceAverageCPUUtilization"
    }
  }
}
