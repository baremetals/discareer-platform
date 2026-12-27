output "compartment_id" {
  value = module.compartment.compartment_id
}

output "vcn_id" {
  value = module.network.vcn_id
}

output "public_ingress_subnet_id" {
  value = module.network.public_ingress_subnet_id
}

output "private_app_subnet_id" {
  value = module.network.private_app_subnet_id
}

output "isolated_data_subnet_id" {
  value = module.network.isolated_data_subnet_id
}

output "vault_id" {
  value = module.vault.vault_id
}

output "master_key_id" {
  value = module.vault.master_key_id
}