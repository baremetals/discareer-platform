output "service_nsg_id" {
  value = module.service_infra.service_nsg_id
}

output "artifacts_bucket_name" {
  value = module.service_infra.artifacts_bucket_name
}

output "container_repository_id" {
  value = module.service_infra.container_repository_id
}
