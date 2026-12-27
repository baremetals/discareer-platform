locals {
  use_existing = var.existing_vault_id != ""
}

data "oci_kms_vault" "existing" {
  count    = local.use_existing ? 1 : 0
  vault_id = var.existing_vault_id
}

resource "oci_kms_vault" "this" {
  count          = local.use_existing ? 0 : 1
  compartment_id = var.compartment_id
  display_name   = "${var.name_prefix}-vault"
  vault_type     = var.vault_type
  freeform_tags  = var.tags
}

resource "oci_kms_key" "master" {
  count               = local.use_existing ? 0 : 1
  compartment_id      = var.compartment_id
  display_name        = "${var.name_prefix}-master-key"
  management_endpoint = oci_kms_vault.this[0].management_endpoint
  protection_mode     = "SOFTWARE"
  freeform_tags       = var.tags

  key_shape {
    algorithm = "AES"
    length    = 32
  }
}