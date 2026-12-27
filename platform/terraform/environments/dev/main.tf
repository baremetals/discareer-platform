locals {
  name_prefix = "discareer-platform-${var.environment}"
  common_tags = {
    Project     = "discareer-platform"
    Environment = var.environment
    Layer       = "platform"
    ManagedBy   = "terraform"
  }
}

module "compartment" {
  source = "../../modules/compartment"

  parent_compartment_id = var.tenancy_ocid
  name                  = local.name_prefix
  description           = "Isolated ${var.environment} compartment for discareer-platform microservices"
  enable_delete         = true
  tags                  = local.common_tags
}

module "network" {
  source = "../../modules/network"

  compartment_id = module.compartment.compartment_id
  name_prefix    = local.name_prefix
  dns_label      = "discareerdev"
  tags           = local.common_tags
}

module "vault" {
  source = "../../modules/vault"

  compartment_id    = module.compartment.compartment_id
  name_prefix       = local.name_prefix
  existing_vault_id = var.existing_vault_id
  vault_type        = "DEFAULT"
  tags              = local.common_tags
}