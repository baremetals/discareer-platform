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

module "k3s_node" {
  count  = var.enable_k3s_node ? 1 : 0
  source = "../../modules/k3s-node"

  compartment_id            = module.compartment.compartment_id
  vcn_id                    = module.network.vcn_id
  subnet_id                 = module.network.public_ingress_subnet_id
  ingress_nsg_id            = module.network.ingress_nsg_id
  name_prefix               = local.name_prefix
  ssh_public_key            = var.k3s_ssh_public_key
  admin_cidr                = var.k3s_admin_cidr
  availability_domain_index = var.k3s_ad_index
  ocpus                     = 2
  memory_in_gbs             = 12
  boot_volume_size_in_gbs   = 50
  tags                      = local.common_tags
}