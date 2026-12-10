output "alb_url" {
  description = "Send requests here; the load balancer forwards them to the API tasks"
  value       = "http://${module.alb.dns_name}"
}

output "prefix" {
  value = var.prefix
}

output "account_id" {
  value = data.aws_caller_identity.current.account_id
}

output "bucket" {
  value = module.s3.bucket
}

output "jobs_table" {
  value = module.dynamodb.table_name
}

output "queue_urls" {
  value = module.sqs.queue_urls
}

output "dlq_urls" {
  value = module.sqs.dlq_urls
}

output "cluster_name" {
  value = aws_ecs_cluster.this.name
}

output "api_service_name" {
  value = module.api.service_name
}

output "worker_service_name" {
  description = "The shared pool's service; null under POOL_LAYOUT=split (see worker_service_names)"
  value       = try(module.worker["worker"].service_name, null)
}

output "worker_service_names" {
  description = "Worker service by pool: worker (shared), or worker-small and worker-large (split)"
  value       = { for k, m in module.worker : k => m.service_name }
}

output "task_definitions" {
  description = "Recorded in each run's config.json as task_defs: api, one entry per worker pool, and autoscaler when it runs"
  value = merge({ api = module.api.task_definition_arn }, { for k, m in module.worker : k => m.task_definition_arn },
  { for m in module.autoscaler : "autoscaler" => m.task_definition_arn })
}

output "autoscaler_service_name" {
  description = "The autoscaler's service (SCALER = cpu, memory, backlog-msgs or backlog-work); null otherwise"
  value       = try(module.autoscaler[0].service_name, null)
}

output "scaler_pools" {
  description = "SCALER_POOLS the autoscaler reads: name:service:queue[+queue] per worker pool"
  value       = local.scaler_pools
}

output "knobs" {
  description = "Every knob's value for this deployment; run.sh copies it into config.json"
  value       = local.knobs
}
