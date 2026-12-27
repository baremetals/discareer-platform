output "object_storage_namespace" {
  value = data.oci_objectstorage_namespace.this.namespace
}

output "state_bucket_name" {
  value = oci_objectstorage_bucket.tf_state.name
}

output "s3_compat_endpoint" {
  value = "https://${data.oci_objectstorage_namespace.this.namespace}.compat.objectstorage.${var.region}.oraclecloud.com"
}

output "idcs_domain_url" {
  value = length(data.oci_identity_domains.default) > 0 ? data.oci_identity_domains.default[0].domains[0].url : ""
}

output "github_oidc_trust_id" {
  value = length(oci_identity_domains_identity_propagation_trust.github_actions) > 0 ? oci_identity_domains_identity_propagation_trust.github_actions[0].id : ""
}