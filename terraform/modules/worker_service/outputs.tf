output "service_name" {
  value = module.service.service_name
}

output "task_definition_arn" {
  value = module.service.task_definition_arn
}

output "task_count" {
  value = var.task_count
}

output "cpu" {
  description = "CPU units per task (1024 = 1 vCPU)"
  value       = var.cpu
}

output "memory" {
  description = "MiB per task"
  value       = var.memory
}

output "ephemeral_storage_gb" {
  value = var.ephemeral_storage_gb
}

output "profile" {
  description = "PROFILE env value passed to the worker; 0 unless the profiling service is on"
  value       = lookup(var.environment, "PROFILE", "0")
}

output "stop_timeout_s" {
  description = "ECS stopTimeout set on the worker container; null when left at ECS's default (30 s)"
  value       = var.stop_timeout_s
}

output "stop_timeout_env" {
  description = "STOP_TIMEOUT_S env value passed to the worker; empty when unset"
  value       = lookup(var.environment, "STOP_TIMEOUT_S", "")
}

output "concurrency_env" {
  description = "WORKER_CONCURRENCY and the task size it budgets against (TASK_MEMORY_MB, TASK_DISK_MB)"
  value       = { for k in ["WORKER_CONCURRENCY", "TASK_MEMORY_MB", "TASK_DISK_MB"] : k => lookup(var.environment, k, "") }
}
