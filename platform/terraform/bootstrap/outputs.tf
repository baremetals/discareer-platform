output "object_storage_namespace" {
  value = data.oci_objectstorage_namespace.this.namespace
}

output "state_bucket_name" {
  value = oci_objectstorage_bucket.tf_state.name
}

output "s3_compat_endpoint" {
  value = "https://${data.oci_objectstorage_namespace.this.namespace}.compat.objectstorage.${var.region}.oraclecloud.com"
}