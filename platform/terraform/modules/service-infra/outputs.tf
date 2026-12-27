output "service_nsg_id" {
  value = oci_core_network_security_group.service.id
}

output "artifacts_bucket_name" {
  value = oci_objectstorage_bucket.artifacts.name
}

output "container_repository_id" {
  value = var.enable_ocir ? oci_artifacts_container_repository.service[0].id : ""
}

output "container_repository_name" {
  value = var.enable_ocir ? oci_artifacts_container_repository.service[0].display_name : ""
}