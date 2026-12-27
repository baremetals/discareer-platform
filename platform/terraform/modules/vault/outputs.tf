output "vault_id" {
  value = local.use_existing ? data.oci_kms_vault.existing[0].id : oci_kms_vault.this[0].id
}

output "vault_management_endpoint" {
  value = local.use_existing ? data.oci_kms_vault.existing[0].management_endpoint : oci_kms_vault.this[0].management_endpoint
}

output "master_key_id" {
  value = local.use_existing ? "" : oci_kms_key.master[0].id
}